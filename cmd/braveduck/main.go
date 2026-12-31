// Command braveduck is the local-first job-board CLI. This is the CLI face over
// the shared core (internal/core/*) and the SQLite store (internal/store); the
// MCP server and embedded web board are separate faces over the same core.
//
// Dispatch is a plain switch over stdlib flag rather than a framework: the
// command set is small, and staying dependency-free keeps release cross-builds
// and this RAM-limited dev box happy. Commands that need a live browser or LLM
// (rate/cv/draft/apply/crawl/sync) are honest stubs in this build.
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"github.com/khangpworking/braveduck-cli/internal/core/cvfile"
	"github.com/khangpworking/braveduck-cli/internal/core/errreport"
	"github.com/khangpworking/braveduck-cli/internal/core/fbwatcher"
	mcpserver "github.com/khangpworking/braveduck-cli/internal/mcp"
	"github.com/khangpworking/braveduck-cli/internal/service"
	"github.com/khangpworking/braveduck-cli/internal/store"
)

const usage = `braveduck — local-first job board

Usage: braveduck [--db PATH] <command> [args]

Jobs
  add <link> [text...]
             add a job from a TopCV, VietnamWorks, JobOKO, CareerLink, Nghiên AI or
             Facebook link; text after the link is the post or JD ("-" reads
             it from stdin). Job text on its own works too.
  add --title ...   add a job field by field (--company, --url, --salary, --source, --jd)
  facebook follow <group link> | groups | unfollow <key>
             follow Facebook groups (also: add <group link>); a public
             group's matching posts come in through a scanner (fb-watcher):
             facebook status <key> --visibility … and facebook ingest <key>
  today      what to act on now: best matches, deadlines this week, follow-ups
  export [--json] [--out file]   every job as CSV (or full JSON records)
  backup [file]   copy the database now (default: ~/.braveduck/backups/, where
             the running board also keeps a daily copy for a week)
  list       list jobs            (--status, --source, --search "ky su ai")
  show <id>  job detail
  edit <id>  change details  (--title, --company, --salary, --location, --notes)
  status <id> <stage>   move a job to a lane (saved/waiting/applied/interview/offer/closed)
  pin <id>   toggle pin
  keep <id>  toggle keep (exempt from auto-clear)
  favorite <id>  toggle the favorite star
  followup <id>   you asked the company about an application: Today stops
             reminding you until another week passes without an answer
  rm <id>    delete a job

Rating (bring your own AI: braveduck stores no API keys)
  profile              show where your profile lives and whether it's filled in
  rate [--limit N]     print a rating brief for unrated jobs, to paste into any AI
  rate <id>            print a rating brief for one job
  rate <id> --score 4.2 --why "..." [--letter B] [--model m]   save a verdict
  rate-config [--ab] [--models a,b,c] [--default a]   show or set the A/B rater config
  jev [status|enable|rate <id>|rate --all]   rate with Jev (TypeSafe's decision model)
  jev lead-check [on|off <source>]   Jev closes posts that aren't jobs (default: facebook)
  jev check-leads [--dry-run]        re-check Saved posts from those sources

Keywords (crawler filter lists — start empty)
  keywords                       show every list and its terms
  keywords add <list> <term>...  add terms to a list
  keywords rm  <list> <term>...  remove terms from a list
  keywords check <id>            test a stored job against the filter

Your location (for job distances; addresses looked up with OpenStreetMap)
  location                          show it
  location set "<address>" [--max-km 10]   or: location set --lat 10.77 --lng 106.70
  location clear                    forget it and all job distances

Job-site logins (you log in yourself; braveduck keeps the session, encrypted)
  platforms            list sites and whether you're logged in
  login <site>         open a browser window to log in to a site
  logout <site>|--all  delete a saved login
  platforms check <site>   re-check whether a saved login still works

Crawlers (search queries come from: braveduck keywords add search_queries ...)
  crawl [<source>]                      fetch new jobs now (built-in: vietnamworks, careerlink, nghienai)
  crawl-schedule                        how often each source fetches new jobs
  crawl-schedule <source> <2h|30m|off>  change it (built-ins run while the board is up)
  crawl-report <source> --ok            external tools: record a successful run
  crawl-report <source> --fail "why"    external tools: record a failed run

Web board
  serve      run the local web board + JSON API   (--addr, --no-open)
  serve --users DIR   a shared server: one board per user, behind a login
             proxy (see deploy/hosted)  (--proxy-secret-file, --max-users),
             or behind Cloudflare Tunnel + Access (deploy/cloudflare)
             (--access-team, --access-aud)

AI agents
  mcp        MCP server on stdio, for Claude Code / Codex / agy
             (claude mcp add braveduck -- braveduck mcp)

Job-site status
  sync topcv           read your TopCV application history; update the board
                       (also runs as the "topcv-sync" source in crawl-schedule)

CVs and emails (your AI writes them; braveduck stores them and never sends)
  cv upload <file>            upload your CV (.pdf, .docx, .md, .html): kept for
                              applying, and its text goes into your profile's
                              About me (--replace to overwrite what's there)
  cv                          show the CV you uploaded
  cv <id>                     print a brief to paste into any AI
  cv <id> --file cv.md        save the tailored CV it wrote (new version)
  cv <id> --pdf out.pdf       render the current CV as a PDF
  draft <id> [--notes N]      print an email brief
  draft <id> --file email.txt save the email ("Subject: ..." line, blank, body)
  draft <id> --sent|--reject  after sending it yourself, or to discard it
  gmail connect|status|disconnect
                             connect your own Gmail (OAuth, this computer
                             only) for preview; braveduck never sends email

Apply (you approve and submit each one; braveduck never clicks submit)
  apply <id>                  open the TopCV job in a window with your login;
                              you submit there, braveduck confirms afterwards

Other
  doctor     environment + database health check

Global
  --db PATH  database file (default: $BRAVEDUCK_DB or ~/.braveduck/braveduck.db)
`

func main() {
	if cvfile.IsChild() { // started by cvfile to read one PDF under limits
		os.Exit(cvfile.RunChild())
	}
	// Error reports (README: "Error reports"), for every face; off with
	// BRAVEDUCK_SENTRY=off. A panic is reported and then crashes as before.
	errreport.Init(reportConfig())
	defer errreport.Repanic()
	err := run(os.Args[1:])
	errreport.Flush()
	if err != nil {
		fmt.Fprintln(os.Stderr, "braveduck: "+err.Error())
		os.Exit(1)
	}
}

// run parses the optional global --db flag, then dispatches the subcommand.
func run(args []string) error {
	dbPath, args := extractDBFlag(args)
	if len(args) == 0 {
		fmt.Print(usage)
		return nil
	}
	cmd, rest := args[0], args[1:]

	switch cmd {
	case "help", "-h", "--help":
		fmt.Print(usage)
		return nil
	case "doctor":
		return cmdDoctor(dbPath)
	case "browser-service": // deploy/hosted's browser container
		return cmdBrowserService(rest)
	case "serve":
		if isHostedServe(rest) { // one database per user, not --db's
			return cmdServeHosted(context.Background(), rest)
		}
	}

	// Everything below needs the store.
	st, resolved, err := openStore(dbPath)
	if err != nil {
		return err
	}
	defer st.Close()
	ctx := context.Background()
	svc := service.New(st)
	svc.SetDataDir(filepath.Dir(resolved))
	// AI Tailor CV: off unless BRAVEDUCK_CV_AI_ENABLED=1 with a key;
	// a key alone never enables it (R-DOC06 exception, 2026-12-20).
	svc.ConfigureCVAssistFromEnv()
	if fbw, err := fbwatcher.FromEnv(); err != nil {
		fmt.Fprintln(os.Stderr, "braveduck: fb-watcher is off:", err)
	} else {
		svc.SetFBWatcher(fbw)
	}

	switch cmd {
	case "add":
		return cmdAdd(ctx, svc, rest)
	case "facebook", "fb":
		return cmdFacebook(ctx, svc, rest)
	case "today":
		return cmdToday(ctx, svc)
	case "backup":
		return cmdBackup(ctx, svc, rest)
	case "export":
		return cmdExport(ctx, svc, rest)
	case "list", "ls":
		return cmdList(ctx, svc, rest)
	case "show", "get":
		return cmdShow(ctx, svc, rest)
	case "edit":
		return cmdEdit(ctx, svc, rest)
	case "status":
		return cmdStatus(ctx, svc, rest)
	case "pin":
		return cmdToggle(ctx, svc, rest, "pin")
	case "keep":
		return cmdToggle(ctx, svc, rest, "keep")
	case "favorite", "fav":
		return cmdToggle(ctx, svc, rest, "favorite")
	case "followup":
		return cmdFollowUp(ctx, svc, rest)
	case "rm", "delete":
		return cmdDelete(ctx, svc, rest)
	case "location":
		return cmdLocation(ctx, svc, rest)
	case "platforms":
		return cmdPlatforms(ctx, svc, rest)
	case "login":
		return cmdLogin(ctx, svc, rest)
	case "logout":
		return cmdLogout(ctx, svc, rest)
	case "crawl":
		return cmdCrawl(ctx, svc, rest)
	case "crawl-schedule":
		return cmdCrawlSchedule(ctx, svc, rest)
	case "crawl-report":
		return cmdCrawlReport(ctx, svc, rest)
	case "profile":
		return cmdProfile(ctx, svc)
	case "rate":
		return cmdRate(ctx, svc, rest)
	case "jev":
		return cmdJev(ctx, svc, rest)
	case "rate-config":
		return cmdRateConfig(ctx, svc, rest)
	case "keywords", "kw":
		return cmdKeywords(ctx, st, rest)
	case "serve":
		return cmdServe(ctx, st, svc, rest)
	case "mcp":
		// Runs until the client closes stdin; Ctrl-C/SIGTERM also end it.
		ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
		defer stop()
		return mcpserver.Serve(ctx, svc)
	case "sync":
		return cmdSync(ctx, svc, rest)
	case "cv":
		return cmdCV(ctx, svc, rest)
	case "draft":
		return cmdDraft(ctx, svc, rest)
	case "gmail":
		return cmdGmail(ctx, svc, rest)
	case "apply":
		return cmdApply(ctx, svc, rest)
	default:
		return fmt.Errorf("unknown command %q (try `braveduck help`)", cmd)
	}
}

// extractDBFlag pulls a leading/trailing `--db PATH` or `--db=PATH` out of args
// so it can appear before the subcommand without a global flag.FlagSet.
func extractDBFlag(args []string) (string, []string) {
	path := os.Getenv("BRAVEDUCK_DB")
	var out []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--db" && i+1 < len(args):
			path = args[i+1]
			i++
		case len(a) > 5 && a[:5] == "--db=":
			path = a[5:]
		default:
			out = append(out, a)
		}
	}
	return path, out
}

// defaultDBPath is ~/.braveduck/braveduck.db, the local-first home for the DB.
func defaultDBPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".braveduck", "braveduck.db"), nil
}

// openStore resolves the db path (flag/env/default), ensures its directory
// exists, and opens the store (creating + migrating the schema on first run).
// It also returns the resolved path.
func openStore(dbPath string) (*store.Store, string, error) {
	if dbPath == "" {
		p, err := defaultDBPath()
		if err != nil {
			return nil, "", err
		}
		dbPath = p
	}
	// The data dir holds the profile (a CV), the session key and the sealed
	// sessions: owner-only, and tightened if an older braveduck made it 0755.
	if dir := filepath.Dir(dbPath); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, "", err
		}
		if dbPath == defaultPath() {
			_ = os.Chmod(dir, 0o700)
		}
	}
	st, err := store.Open(dbPath)
	if err == nil {
		for _, f := range []string{dbPath, dbPath + "-wal", dbPath + "-shm"} {
			_ = os.Chmod(f, 0o600) // best effort; missing -wal/-shm is fine
		}
	}
	return st, dbPath, err
}

// defaultPath is defaultDBPath without the error, for comparisons.
func defaultPath() string {
	p, _ := defaultDBPath()
	return p
}
