// Package browser gives braveduck a built-in stealth browser so "Add"
// can render Cloudflare/JS-gated listings (TopCV, …) with zero external setup —
// no Python, no pip, no manual browser install. It self-provisions CloakHQ's
// patched Chromium (the same binary the CloakBrowser project ships, with its
// fingerprint patches compiled in) on first use, caches it under ~/.cloakbrowser,
// and drives it over CDP via go-rod. The download is pinned to a known version
// and checksum-verified; any failure surfaces to the caller, which degrades to a
// bare-URL add rather than blocking.
package browser

import (
	"archive/tar"
	"archive/zip"
	"bufio"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

// pinnedVersions maps a platform tag to the CloakBrowser Chromium build braveduck
// pulls. Pinned (not "latest") so a checksum stays valid and upstream can't shift
// under us. Bump deliberately alongside the SHA verification.
var pinnedVersions = map[string]string{
	"linux-x64":    "146.0.7680.177.5",
	"linux-arm64":  "146.0.7680.177.3",
	"darwin-arm64": "145.0.7632.109.2",
	"darwin-x64":   "145.0.7632.109.2",
	"windows-x64":  "146.0.7680.177.5",
}

// platformTag resolves the running OS/arch to CloakBrowser's release tag.
func platformTag() (string, error) {
	switch runtime.GOOS {
	case "linux":
		switch runtime.GOARCH {
		case "amd64":
			return "linux-x64", nil
		case "arm64":
			return "linux-arm64", nil
		}
	case "darwin":
		switch runtime.GOARCH {
		case "arm64":
			return "darwin-arm64", nil
		case "amd64":
			return "darwin-x64", nil
		}
	case "windows":
		if runtime.GOARCH == "amd64" {
			return "windows-x64", nil
		}
	}
	return "", fmt.Errorf("cloakbrowser: unsupported platform %s/%s", runtime.GOOS, runtime.GOARCH)
}

// cacheRoot is where provisioned Chromium builds live. Matches CloakBrowser's
// default (~/.cloakbrowser) so an existing install is reused, and honors the same
// CLOAKBROWSER_CACHE_DIR override.
func cacheRoot() (string, error) {
	if d := strings.TrimSpace(os.Getenv("CLOAKBROWSER_CACHE_DIR")); d != "" {
		return d, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".cloakbrowser"), nil
}

// binaryRelPath is the executable's location inside chromium-{version}/, which
// differs per platform (flat on Linux/Windows, inside the .app on macOS).
func binaryRelPath(version string) string {
	dir := "chromium-" + version
	switch runtime.GOOS {
	case "windows":
		return filepath.Join(dir, "chrome.exe")
	case "darwin":
		return filepath.Join(dir, "Chromium.app", "Contents", "MacOS", "Chromium")
	default:
		return filepath.Join(dir, "chrome")
	}
}

// The browser binary's state is on disk, under the cache root:
//
//	absent                    no chromium-{version}/ binary
//	downloading               <archive>.part: kept across runs, resumed
//	staged                    cloak-stage-*/: being extracted
//	ready                     chromium-{version}/<binary> exists
//
// download.lock (lockDownload) is held for the whole download, so two
// first launches never write the same .part or staging dir at once.
//
// cachedBinary is the one reader of "ready"; download is the one writer.
// A staging dir left by a crash is removed once it is staleStageAfter old.
const (
	partSuffix      = ".part"
	stagePattern    = "cloak-stage-*"
	staleStageAfter = time.Hour
)

// cachedBuild is the pinned build's place in the cache.
type cachedBuild struct {
	root, tag, version, bin string
	ready                   bool // downloaded and extracted
}

// cachedBinary locates the pinned build under the cache root and says
// whether it is ready.
func cachedBinary() (cachedBuild, error) {
	tag, err := platformTag()
	if err != nil {
		return cachedBuild{}, err
	}
	version, ok := pinnedVersions[tag]
	if !ok {
		return cachedBuild{}, fmt.Errorf("cloakbrowser: no pinned version for %s", tag)
	}
	root, err := cacheRoot()
	if err != nil {
		return cachedBuild{}, err
	}
	c := cachedBuild{root: root, tag: tag, version: version, bin: filepath.Join(root, binaryRelPath(version))}
	fi, err := os.Stat(c.bin)
	c.ready = err == nil && !fi.IsDir()
	return c, nil
}

// EnsureBinary returns the path to a ready-to-launch CloakBrowser Chromium,
// downloading and extracting it on first use. CLOAKBROWSER_BINARY_PATH short-
// circuits everything (bring-your-own binary); an already-cached build is reused.
func EnsureBinary(ctx context.Context) (string, error) {
	if p := strings.TrimSpace(os.Getenv("CLOAKBROWSER_BINARY_PATH")); p != "" {
		return p, nil
	}
	c, err := cachedBinary()
	if err != nil {
		return "", err
	}
	if c.ready {
		return c.bin, nil
	}
	// One download at a time: a second first launch waits, then finds the
	// build the first one made.
	unlock, err := lockDownload(ctx, c.root)
	if err != nil {
		return "", fmt.Errorf("cloakbrowser: waiting for another download: %w", err)
	}
	defer unlock()
	if c, err = cachedBinary(); err != nil {
		return "", err
	} else if c.ready {
		return c.bin, nil
	}
	if err := download(ctx, c.root, c.tag, c.version); err != nil {
		return "", err
	}
	if _, err := os.Stat(c.bin); err != nil {
		return "", fmt.Errorf("cloakbrowser: binary missing after extract: %w", err)
	}
	return c.bin, nil
}

// Provisioned reports whether the browser is ready without a download (an
// override binary, or an already-cached build), so callers can warn before a
// first, slow download.
func Provisioned() bool {
	if strings.TrimSpace(os.Getenv("CLOAKBROWSER_BINARY_PATH")) != "" {
		return true
	}
	c, err := cachedBinary()
	return err == nil && c.ready
}

// removeStaleStaging deletes staging dirs older than staleStageAfter: a
// crash mid-extract leaves one that nothing else removes. A younger one may
// belong to an extraction still running in another process.
func removeStaleStaging(root string, now time.Time) {
	dirs, _ := filepath.Glob(filepath.Join(root, stagePattern))
	for _, d := range dirs {
		if fi, err := os.Stat(d); err == nil && fi.IsDir() && now.Sub(fi.ModTime()) > staleStageAfter {
			_ = os.RemoveAll(d)
		}
	}
}

// download fetches, checksum-verifies, and extracts the Chromium archive into
// root/chromium-{version}. It tries CloakBrowser's CDN first, then the GitHub
// release mirror, for both the archive and the SHA256SUMS manifest.
func download(ctx context.Context, root, tag, version string) error {
	if err := os.MkdirAll(root, 0o755); err != nil {
		return err
	}
	ext := ".tar.gz"
	if runtime.GOOS == "windows" {
		ext = ".zip"
	}
	archiveName := "cloakbrowser-" + tag + ext

	bases := []string{
		"https://cloakbrowser.dev/chromium-v" + version,
		"https://github.com/CloakHQ/cloakbrowser/releases/download/chromium-v" + version,
	}
	var checksumURLs, archiveURLs []string
	for _, b := range bases {
		checksumURLs = append(checksumURLs, b+"/SHA256SUMS")
		archiveURLs = append(archiveURLs, b+"/"+archiveName)
	}

	want, err := expectedSHA(ctx, checksumURLs, archiveName)
	if err != nil {
		return err
	}

	// Older builds left random-named temp files behind when interrupted.
	if stale, _ := filepath.Glob(filepath.Join(root, "cloak-dl-*")); len(stale) > 0 {
		for _, f := range stale {
			_ = os.Remove(f)
		}
	}

	// The archive is ~200 MB and some mirrors serve it at tens of KB/s, so a
	// download can take hours: it is resumable (a fixed .part file kept across
	// attempts and across runs) and only a *stall* aborts it, never its total
	// duration. Nothing is trusted until the whole file matches the checksum.
	tmpPath := filepath.Join(root, archiveName+partSuffix)
	if err := fetchResumable(ctx, archiveURLs, tmpPath, want); err != nil {
		return fmt.Errorf("cloakbrowser: download failed: %w", err)
	}
	defer os.Remove(tmpPath)

	removeStaleStaging(root, time.Now())
	staging, err := os.MkdirTemp(root, stagePattern)
	if err != nil {
		return err
	}
	defer os.RemoveAll(staging)

	if ext == ".zip" {
		if err := extractZip(tmpPath, staging); err != nil {
			return err
		}
	} else {
		if err := extractTarGz(tmpPath, staging); err != nil {
			return err
		}
	}

	// The archive wraps everything in a single top-level dir; flatten it so the
	// binary lands at chromium-{version}/chrome (matching binaryRelPath).
	top := staging
	if entries, err := os.ReadDir(staging); err == nil && len(entries) == 1 && entries[0].IsDir() {
		top = filepath.Join(staging, entries[0].Name())
	}
	final := filepath.Join(root, "chromium-"+version)
	os.RemoveAll(final)
	if err := os.Rename(top, final); err != nil {
		return err
	}
	return os.Chmod(filepath.Join(root, binaryRelPath(version)), 0o755)
}

// expectedSHA fetches the first reachable SHA256SUMS manifest and returns the
// hash line matching archiveName. A hard requirement — we won't run an unverified
// downloaded executable.
func expectedSHA(ctx context.Context, urls []string, archiveName string) (string, error) {
	var lastErr error
	for _, u := range urls {
		body, err := httpGet(ctx, u)
		if err != nil {
			lastErr = err
			continue
		}
		sc := bufio.NewScanner(strings.NewReader(string(body)))
		for sc.Scan() {
			fields := strings.Fields(sc.Text())
			if len(fields) != 2 {
				continue
			}
			// SHA256SUMS binary mode prefixes the name with '*'.
			if strings.TrimPrefix(fields[1], "*") == archiveName {
				return strings.ToLower(fields[0]), nil
			}
		}
		lastErr = fmt.Errorf("cloakbrowser: %s not listed in %s", archiveName, u)
	}
	return "", fmt.Errorf("cloakbrowser: no checksum for %s: %w", archiveName, lastErr)
}

// stallTimeout aborts a transfer that receives no bytes for this long (the
// next attempt resumes). Overridable in tests.
var stallTimeout = 60 * time.Second

// maxRounds bounds the attempts across all mirrors; each one resumes where
// the last stopped, so rounds only matter for flaky links.
const maxRounds = 20

// fetchResumable downloads to dst from the first mirror that works, resuming
// across stalls, errors and mirrors, then verifies the SHA-256. On a checksum
// mismatch the partial file is discarded and the download restarts once from
// scratch (a resume may have stitched a bad fragment).
func fetchResumable(ctx context.Context, urls []string, dst, want string) error {
	var lastErr error
	restarted := false
	for round := 0; round < maxRounds; round++ {
		u := urls[round%len(urls)]
		if err := downloadTo(ctx, u, dst); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			lastErr = err
			continue
		}
		ok, err := fileHasSHA(dst, want)
		if err != nil {
			return err
		}
		if ok {
			return nil
		}
		_ = os.Remove(dst)
		lastErr = fmt.Errorf("checksum mismatch from %s", u)
		if restarted {
			return lastErr
		}
		restarted = true
	}
	return lastErr
}

// downloadTo appends url's remaining bytes to dst (asking for a Range from
// dst's current size). A server that ignores the Range gets a fresh copy. It
// returns an error if the server sends nothing for stallTimeout.
func downloadTo(ctx context.Context, url, dst string) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	var have int64
	if fi, err := os.Stat(dst); err == nil {
		have = fi.Size()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	if have > 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", have))
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	flags := os.O_WRONLY | os.O_CREATE
	switch {
	case resp.StatusCode == http.StatusPartialContent && have > 0:
		flags |= os.O_APPEND
	case resp.StatusCode == http.StatusRequestedRangeNotSatisfiable && have > 0:
		return nil // already complete; the checksum decides
	case resp.StatusCode == http.StatusOK:
		flags |= os.O_TRUNC
	default:
		return fmt.Errorf("GET %s: %s", url, resp.Status)
	}
	f, err := os.OpenFile(dst, flags, 0o644)
	if err != nil {
		return err
	}

	// Watchdog: every read that returns bytes pushes the deadline out.
	timer := time.AfterFunc(stallTimeout, cancel)
	defer timer.Stop()
	_, err = io.Copy(f, readFunc(func(p []byte) (int, error) {
		n, err := resp.Body.Read(p)
		if n > 0 {
			timer.Reset(stallTimeout)
		}
		return n, err
	}))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil && ctx.Err() != nil {
		return fmt.Errorf("stalled: no data from %s for %s", url, stallTimeout)
	}
	return err
}

type readFunc func([]byte) (int, error)

func (f readFunc) Read(p []byte) (int, error) { return f(p) }

// fileHasSHA reports whether the file at path hashes to want (hex SHA-256).
func fileHasSHA(path, want string) (bool, error) {
	f, err := os.Open(path)
	if err != nil {
		return false, err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return false, err
	}
	return hex.EncodeToString(h.Sum(nil)) == want, nil
}

// httpGet is a small GET-into-memory helper for the checksum manifest (tiny).
func httpGet(ctx context.Context, url string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GET %s: %s", url, resp.Status)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 1<<20))
}

// extractTarGz unpacks a .tar.gz into dest, rejecting path-traversal entries and
// preserving directories, regular files, symlinks, and hard links.
func extractTarGz(archivePath, dest string) error {
	f, err := os.Open(archivePath)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	defer gz.Close()

	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		target, err := safeJoin(dest, hdr.Name)
		if err != nil {
			return err
		}
		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
		case tar.TypeReg:
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return err
			}
			out, err := os.OpenFile(target, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, os.FileMode(hdr.Mode)&0o777)
			if err != nil {
				return err
			}
			if _, err := io.Copy(out, tr); err != nil {
				out.Close()
				return err
			}
			out.Close()
		case tar.TypeSymlink:
			os.MkdirAll(filepath.Dir(target), 0o755)
			os.Remove(target)
			if err := os.Symlink(hdr.Linkname, target); err != nil {
				return err
			}
		case tar.TypeLink:
			linkTarget, err := safeJoin(dest, hdr.Linkname)
			if err != nil {
				return err
			}
			os.MkdirAll(filepath.Dir(target), 0o755)
			os.Remove(target)
			if err := os.Link(linkTarget, target); err != nil {
				return err
			}
		}
	}
}

// extractZip unpacks a .zip into dest (Windows builds), rejecting traversal.
func extractZip(archivePath, dest string) error {
	zr, err := zip.OpenReader(archivePath)
	if err != nil {
		return err
	}
	defer zr.Close()
	for _, zf := range zr.File {
		target, err := safeJoin(dest, zf.Name)
		if err != nil {
			return err
		}
		if zf.FileInfo().IsDir() {
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		rc, err := zf.Open()
		if err != nil {
			return err
		}
		out, err := os.OpenFile(target, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, zf.Mode())
		if err != nil {
			rc.Close()
			return err
		}
		_, cErr := io.Copy(out, rc)
		out.Close()
		rc.Close()
		if cErr != nil {
			return cErr
		}
	}
	return nil
}

// safeJoin joins name under base, refusing entries that would escape it.
func safeJoin(base, name string) (string, error) {
	target := filepath.Join(base, name)
	if target != base && !strings.HasPrefix(target, base+string(os.PathSeparator)) {
		return "", fmt.Errorf("cloakbrowser: unsafe path in archive: %q", name)
	}
	return target, nil
}

// downloadLockName is the lock file in the cache root that lets one launch
// (in this process or another: the board and the CLI) download at a time.
// Its holder touches it every lockBeat; one untouched for lockStaleAfter was
// left by a crash and is taken over.
const downloadLockName = "download.lock"

var (
	lockBeat       = 30 * time.Second
	lockStaleAfter = 3 * time.Minute
	lockPoll       = 200 * time.Millisecond
)

// lockDownload waits until no other launch holds the download lock under
// root, or ctx ends; the returned func releases it.
func lockDownload(ctx context.Context, root string) (func(), error) {
	if err := os.MkdirAll(root, 0o755); err != nil {
		return nil, err
	}
	path := filepath.Join(root, downloadLockName)
	for {
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err == nil {
			fmt.Fprintf(f, "%d\n", os.Getpid())
			f.Close()
			stop := make(chan struct{})
			go func() {
				t := time.NewTicker(lockBeat)
				defer t.Stop()
				for {
					select {
					case <-stop:
						return
					case now := <-t.C:
						_ = os.Chtimes(path, now, now)
					}
				}
			}()
			var once sync.Once
			return func() { once.Do(func() { close(stop); _ = os.Remove(path) }) }, nil
		}
		if !os.IsExist(err) {
			return nil, err
		}
		if fi, err := os.Stat(path); err == nil && time.Since(fi.ModTime()) > lockStaleAfter {
			// Left by a crash. Rename first, so of two waiters only one
			// removes it (the other's rename finds nothing).
			gone := fmt.Sprintf("%s.stale-%d", path, os.Getpid())
			if os.Rename(path, gone) == nil {
				_ = os.Remove(gone)
			}
			continue
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(lockPoll):
		}
	}
}
