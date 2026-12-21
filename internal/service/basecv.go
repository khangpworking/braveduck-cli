package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/khangpworking/braveduck-cli/internal/core/cvfile"
	"github.com/khangpworking/braveduck-cli/internal/core/markdown"
)

// The base CV: the CV the user uploads once (PDF, .docx, Markdown or HTML).
// The file is kept in <data dir>/cv for applying when a job has no tailored
// CV, and its text goes into the profile's "About me" section, so rating and
// tailoring can start. braveduck reads it locally; nothing is sent anywhere
// by the upload itself.

// ErrAboutMeFilled means the profile's "About me" already has the user's
// writing; uploading again needs an explicit replace.
var ErrAboutMeFilled = errors.New(`your profile's "About me" already has text — replace it with this CV?`)

// maxCVTextChars caps the text copied into the profile (a CV is a few pages).
const maxCVTextChars = 50_000

// BaseCV describes the uploaded CV.
type BaseCV struct {
	Name          string `json:"name"` // the file's name as uploaded
	Kind          string `json:"kind"` // pdf, docx, md or html
	Size          int    `json:"size"`
	Path          string `json:"path"`
	UploadedAt    string `json:"uploaded_at"`
	ProfileFilled bool   `json:"profile_filled"` // rating can run
}

const baseCVKey = "base_cv"

// BaseCV returns the uploaded CV; ok is false when there is none.
func (s *Service) BaseCV(ctx context.Context) (cv BaseCV, ok bool, err error) {
	v, ok, err := s.st.Setting(ctx, baseCVKey)
	if err != nil || !ok {
		return BaseCV{}, false, err
	}
	if err := json.Unmarshal([]byte(v), &cv); err != nil {
		return BaseCV{}, false, err
	}
	cv.Path = s.resolveDataPath(cv.Path, "cv")
	if _, err := os.Stat(cv.Path); err != nil {
		return BaseCV{}, false, nil // the file was removed by hand
	}
	if p, err := s.Profile(ctx); err == nil {
		cv.ProfileFilled = p.Filled
	}
	return cv, true, nil
}

// UploadCV stores name/data as the base CV and writes its text into the
// profile's "About me" section. If that section already has the user's own
// text, it fails with ErrAboutMeFilled unless replace is set. Nothing is
// written when the file can't be read.
//
// The upload's states: staged (the new file under a temporary name, the
// upload journalled in the database) → profile written → recorded (the
// file under its name, the base CV setting, the journal cleared). A failure
// before the profile is written undoes the upload; a crash anywhere is
// finished or undone by RecoverUpload, by whether the profile was written,
// so the profile, the recorded CV and the files stay in step.
func (s *Service) UploadCV(ctx context.Context, name string, data []byte, replace bool) (BaseCV, error) {
	profileMu.Lock() // the profile's read-modify-write; SaveProfile takes it too
	defer profileMu.Unlock()
	s.recoverUpload(ctx)
	up, err := s.stageUpload(ctx, name, data, replace)
	if err != nil {
		return BaseCV{}, err
	}
	if err := writePrivate(s.profilePath, []byte(up.Profile)); err != nil {
		s.undoUpload(ctx, up)
		return BaseCV{}, err
	}
	if err := s.finishUpload(ctx, up); err != nil {
		return BaseCV{}, err // the journal stays: RecoverUpload finishes it
	}
	cv := up.CV
	cv.ProfileFilled = profileFilled(up.Profile)
	s.logEvent(ctx, "added", fmt.Sprintf("Uploaded your CV %q — its text is in your profile", cv.Name))
	return cv, nil
}

// pendingUploadKey is the setting journalling an upload in progress ("" or
// absent: none).
const pendingUploadKey = "base_cv_pending"

// pendingUpload is an upload between staged and recorded.
type pendingUpload struct {
	CV      BaseCV `json:"cv"`      // the record once done
	Staged  string `json:"staged"`  // the new file, until it moves to CV.Path
	Profile string `json:"profile"` // the profile with the new About me
	Prev    string `json:"prev"`    // the CV file recorded before ("": none)
}

// stageUpload checks and reads the CV, writes it under a temporary name and
// journals the upload. The caller holds profileMu.
func (s *Service) stageUpload(ctx context.Context, name string, data []byte, replace bool) (pendingUpload, error) {
	if s.profilePath == "" {
		return pendingUpload{}, errors.New("no data dir configured")
	}
	if len(data) > cvfile.MaxBytes {
		return pendingUpload{}, fmt.Errorf("%w: the CV is over %d MB", ErrInvalid, cvfile.MaxBytes>>20)
	}
	kind, err := cvfile.Detect(name, data)
	if err != nil {
		return pendingUpload{}, fmt.Errorf("%w: %w", ErrInvalid, err)
	}
	text, err := cvfile.Text(ctx, kind, data)
	if err != nil {
		return pendingUpload{}, fmt.Errorf("%w: %w", ErrInvalid, err)
	}
	if len([]rune(text)) > maxCVTextChars {
		return pendingUpload{}, fmt.Errorf("%w: the CV has over %d characters of text", ErrInvalid, maxCVTextChars)
	}
	p, err := s.Profile(ctx)
	if err != nil {
		return pendingUpload{}, err
	}
	updated, hadText := withAboutMe(p.Text, text)
	if hadText && !replace {
		return pendingUpload{}, ErrAboutMeFilled
	}

	dir := s.cvDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return pendingUpload{}, err
	}
	name = baseName(name)
	path := filepath.Join(dir, safeFileName(name, kind))
	up := pendingUpload{
		CV: BaseCV{Name: name, Kind: string(kind), Size: len(data), Path: path,
			UploadedAt: s.now().UTC().Format("2006-01-02T15:04:05Z")},
		Staged:  filepath.Join(dir, stagedPrefix+filepath.Base(path)),
		Profile: updated,
	}
	if prev, ok, _ := s.BaseCV(ctx); ok {
		up.Prev = prev.Path
	}
	if err := writePrivate(up.Staged, data); err != nil {
		return pendingUpload{}, err
	}
	b, _ := json.Marshal(up)
	if err := s.st.SetSetting(ctx, pendingUploadKey, string(b)); err != nil {
		_ = os.Remove(up.Staged)
		return pendingUpload{}, err
	}
	return up, nil
}

// reanchorPending confines a journalled upload's paths to this data
// directory's cv folder. The journal records absolute paths; after the
// data directory moves (or in hosted mode, where each tenant has its
// own), finishing or undoing must never rename or remove files in the
// old location — whatever sits there now is not this upload's to touch.
func (s *Service) reanchorPending(up pendingUpload) pendingUpload {
	if s.profilePath == "" {
		return up
	}
	up.CV.Path = s.resolveDataPath(up.CV.Path, "cv")
	if up.Staged != "" {
		up.Staged = filepath.Join(s.cvDir(), filepath.Base(up.Staged))
	}
	if up.Prev != "" {
		up.Prev = s.resolveDataPath(up.Prev, "cv")
	}
	return up
}

// finishUpload moves the staged file to its name and records the CV, then
// removes the old file (and the PDF printed from an old .md/.html CV).
func (s *Service) finishUpload(ctx context.Context, up pendingUpload) error {
	up = s.reanchorPending(up)
	if err := os.Rename(up.Staged, up.CV.Path); err != nil {
		if _, serr := os.Stat(up.CV.Path); !errors.Is(err, os.ErrNotExist) || serr != nil {
			return err // moved already (an earlier finish) is fine
		}
	}
	b, _ := json.Marshal(up.CV)
	if err := s.st.SetSetting(ctx, baseCVKey, string(b)); err != nil {
		return err
	}
	if err := s.st.SetSetting(ctx, pendingUploadKey, ""); err != nil {
		return err
	}
	if up.Prev != "" {
		for _, old := range []string{up.Prev, strings.TrimSuffix(up.Prev, filepath.Ext(up.Prev)) + ".pdf"} {
			if old != up.CV.Path {
				_ = os.Remove(old)
			}
		}
	}
	return nil
}

// undoUpload drops a staged upload whose profile wasn't written.
func (s *Service) undoUpload(ctx context.Context, up pendingUpload) {
	up = s.reanchorPending(up)
	_ = os.Remove(up.Staged)
	_ = s.st.SetSetting(ctx, pendingUploadKey, "")
}

// RecoverUpload finishes or undoes an upload a crash interrupted, and
// removes temporary files a crash left beside the profile and the CVs.
// The scheduler runs it at start.
func (s *Service) RecoverUpload(ctx context.Context) {
	profileMu.Lock()
	defer profileMu.Unlock()
	s.recoverUpload(ctx)
}

// strayAfter is how old a temporary file must be to be a crash's leftover,
// not another process's write in progress.
const strayAfter = time.Hour

const stagedPrefix = ".upload-"

func (s *Service) recoverUpload(ctx context.Context) {
	if s.profilePath == "" {
		return
	}
	if v, ok, err := s.st.Setting(ctx, pendingUploadKey); err == nil && ok && v != "" {
		var up pendingUpload
		if json.Unmarshal([]byte(v), &up) != nil {
			_ = s.st.SetSetting(ctx, pendingUploadKey, "")
		} else if cur, err := os.ReadFile(s.profilePath); err == nil && string(cur) == up.Profile {
			_ = s.finishUpload(ctx, up)
		} else {
			s.undoUpload(ctx, up)
		}
	}
	for _, dir := range []string{filepath.Dir(s.profilePath), s.cvDir()} {
		entries, _ := os.ReadDir(dir)
		for _, e := range entries {
			n := e.Name()
			if !strings.HasPrefix(n, ".tmp-") && !(dir == s.cvDir() && strings.HasPrefix(n, stagedPrefix)) {
				continue
			}
			if fi, err := e.Info(); err == nil && fi.Mode().IsRegular() && time.Since(fi.ModTime()) > strayAfter {
				_ = os.Remove(filepath.Join(dir, n))
			}
		}
	}
}

// cvDir holds the uploaded CV.
func (s *Service) cvDir() string { return filepath.Join(filepath.Dir(s.profilePath), "cv") }

// baseCVFile is the base CV as a file job sites take (PDF or .docx): PDF and
// .docx as uploaded, Markdown and HTML printed to PDF. "" when there's none.
func (s *Service) baseCVFile(ctx context.Context) (string, error) {
	cv, ok, err := s.BaseCV(ctx)
	if err != nil || !ok {
		return "", err
	}
	if cv.Kind == string(cvfile.PDF) || cv.Kind == string(cvfile.DOCX) {
		return cv.Path, nil
	}
	raw, err := os.ReadFile(cv.Path)
	if err != nil {
		return "", err
	}
	page := string(raw)
	if cv.Kind == string(cvfile.Markdown) {
		page = markdown.Page(strings.TrimSuffix(cv.Name, filepath.Ext(cv.Name)), markdown.ToHTML(page))
	}
	pdf, err := renderCVPDF(ctx, page)
	if err != nil {
		return "", fmt.Errorf("couldn't make a PDF of your CV: %w", err)
	}
	out := strings.TrimSuffix(cv.Path, filepath.Ext(cv.Path)) + ".pdf"
	return out, writePrivate(out, pdf)
}

var (
	aboutMeRE  = regexp.MustCompile(`(?i)^#\s+about me\s*$`)
	h1RE       = regexp.MustCompile(`^#\s`)
	mdHeadRE   = regexp.MustCompile(`(?m)^(#{1,4})(\s)`)
	unsafeName = regexp.MustCompile(`[^\p{L}\p{N}._ ()\[\]-]+`)
)

// withAboutMe returns profile with its "About me" section's text replaced by
// cv (the section's guidance comments are kept), adding the section at the
// top if the user removed it. hadText reports whether the section held the
// user's own writing.
func withAboutMe(profile, cv string) (updated string, hadText bool) {
	// The profile's sections are "# " headings; the CV's own headings move
	// down two levels so they stay inside "About me".
	cv = mdHeadRE.ReplaceAllString(cv, "##$1$2")
	lines := strings.Split(profile, "\n")
	start := -1
	for i, l := range lines {
		if aboutMeRE.MatchString(strings.TrimSpace(l)) {
			start = i
			break
		}
	}
	if start < 0 {
		return "# About me\n\n" + cv + "\n\n" + profile, false
	}
	end := len(lines)
	for i := start + 1; i < len(lines); i++ {
		if h1RE.MatchString(lines[i]) {
			end = i
			break
		}
	}
	body := strings.Join(lines[start+1:end], "\n")
	hadText = profileFilled(body)
	comments := strings.Join(htmlCommentRE.FindAllString(body, -1), "\n")
	section := []string{lines[start], ""}
	if comments != "" {
		section = append(section, comments, "")
	}
	section = append(section, cv, "", "")
	out := append(append(append([]string{}, lines[:start]...), section...), lines[end:]...)
	return strings.Join(out, "\n"), hadText
}

// baseName is the file name without the folders a browser or Windows may
// send along with it.
func baseName(name string) string {
	return filepath.Base(strings.ReplaceAll(name, `\`, "/"))
}

// safeFileName keeps the uploaded name readable (job sites show it to the
// employer) but strips odd characters, and gives it the kind's extension.
func safeFileName(base string, kind cvfile.Kind) string {
	stem := strings.TrimSpace(unsafeName.ReplaceAllString(strings.TrimSuffix(base, filepath.Ext(base)), "_"))
	stem = strings.Trim(stem, ". ")
	if stem == "" {
		stem = "cv"
	}
	if r := []rune(stem); len(r) > 80 {
		stem = string(r[:80])
	}
	return stem + "." + string(kind)
}

// writePrivate replaces path's content atomically, readable by the user only.
func writePrivate(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp.Name(), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
