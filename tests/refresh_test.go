package tests

// Tests of the Brookfield First refresh: scripts/refresh-brookfield.sh,
// scripts/check-brookfield-stale.sh and the four units in deploy/laptop that
// run them. The refresh runs in a temporary clone with a bare repository as
// its origin, with `go` and `mw` replaced by fakes: nothing here reaches
// YouTube, the vault or the real home.

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

const fakeKey = "fake-key-for-test-7731"

// fakeGoRefresh answers "go run ./tools/brookfield-youtube" the way the tool
// does: it writes the three data files from FAKE_ROWS, or (FAKE_FETCH=fail)
// writes nothing and exits 1 as the tool does when the API refuses, or
// (FAKE_FETCH=partial) leaves a half-written file behind and exits 1. It logs
// that the key reached its environment, never the key.
const fakeGoRefresh = `#!/bin/sh
echo "go $*" >> "$FAKE_LOG"
[ "$1" = run ] || exit 2
[ -n "$YOUTUBE_API_KEY" ] && echo "key-in-environment $2" >> "$FAKE_LOG"
case "$2" in
./tools/allennolan-youtube)
	case "$FAKE_ALLEN" in
	fail) echo "allennolan-youtube: playlists.list: 403 quota exceeded" >&2; exit 1 ;;
	partial) echo garbage > sources/allennolan/rows.jsonl; echo "allennolan-youtube: disk full" >&2; exit 1 ;;
	esac
	if [ -n "$FAKE_ALLEN_N" ]; then seq 1 "$FAKE_ALLEN_N" | sed 's/^/allen row /' > sources/allennolan/rows.jsonl
	else printf '%s\n' "${FAKE_ALLEN_ROWS:-old allen row}" > sources/allennolan/rows.jsonl; fi
	if [ -n "$FAKE_ALLEN_DELETED" ]; then printf -- '- Confirmed deleted, dropped: %s\n' "$FAKE_ALLEN_DELETED" > sources/allennolan/REPORT.md; fi
	if [ -n "$FAKE_ALLEN_UPCOMING" ]; then printf -- '- Upcoming, taken out of the file: %s\n' "$FAKE_ALLEN_UPCOMING" >> sources/allennolan/REPORT.md; fi
	echo "wrote allennolan"
	exit 0
	;;
./tools/brookfield-youtube) ;;
*) exit 2 ;;
esac
case "$FAKE_FETCH" in
fail) echo "brookfield-youtube: playlistItems.list: 403 quota exceeded" >&2; exit 1 ;;
partial) echo garbage > sources/brookfield-first/rows.jsonl; echo "brookfield-youtube: disk full" >&2; exit 1 ;;
esac
if [ -n "$FAKE_ROWS_N" ]; then seq 1 "$FAKE_ROWS_N" | sed 's/^/row /' > sources/brookfield-first/rows.jsonl
else printf '%s\n' "$FAKE_ROWS" > sources/brookfield-first/rows.jsonl; fi
if [ -n "$FAKE_REPHIL_N" ]; then seq 1 "$FAKE_REPHIL_N" | sed 's/.*/{"number":&}/' > data/morning-rephil.jsonl
else printf '{"number":1}\n' > data/morning-rephil.jsonl; fi
if [ -n "$FAKE_MERGED" ]; then printf -- '- Entries in the list: 100\n- Merged into a row: %s\n' "$FAKE_MERGED" > sources/brookfield-first/REPORT.md; fi
if [ -n "$FAKE_DELETED" ]; then printf -- '- Confirmed deleted, sermons dropped: %s\n- Confirmed deleted, Morning RePhil dropped: %s\n' "$FAKE_DELETED" "${FAKE_DELETED_REPHIL:-0}" >> sources/brookfield-first/REPORT.md; fi
if [ -n "$FAKE_UPCOMING" ]; then printf -- '- Upcoming, taken out of the file, sermons: %s\n- Upcoming, taken out of the file, Morning RePhil: %s\n' "$FAKE_UPCOMING" "${FAKE_UPCOMING_REPHIL:-0}" >> sources/brookfield-first/REPORT.md; fi
echo "wrote $FAKE_ROWS"
`

// fakeMw answers "mw secrets get youtube_api_key" with the key, or (FAKE_MW=down)
// fails as the vault does when it cannot be read.
const fakeMw = `#!/bin/sh
echo "mw $*" >> "$FAKE_LOG"
[ "$1 $2 $3" = "secrets get youtube_api_key" ] || exit 2
[ "$FAKE_MW" = down ] && { echo "mw: the vault is locked" >&2; exit 1; }
echo "fake-key-for-test-7731"
`

// fakeSermons answers "sermons load --all <dir>" the way the command does, and
// logs what it saw: whether the commit was already on the remote, whether the
// stamp was already written, whether DATABASE_URL (from the service's env file)
// and YOUTUBE_API_KEY were in its environment. FAKE_LOAD=fail makes it fail as
// it does when the database refuses.
const fakeSermons = `#!/bin/sh
echo "sermons $*" >> "$FAKE_LOG"
[ "$1 $2" = "load --all" ] || exit 2
[ -n "$DATABASE_URL" ] && echo "database-url-in-environment" >> "$FAKE_LOG"
[ -n "$YOUTUBE_API_KEY" ] && echo "key-reached-load" >> "$FAKE_LOG"
[ "$(git -C "$REFRESH_ROOT" rev-parse HEAD)" = "$(git -C "$REFRESH_ROOT" rev-parse origin/main)" ] && echo "load-after-push" >> "$FAKE_LOG"
[ -e "$SERMON_INDEX_HOME/.local/state/sermon-index/brookfield-refreshed" ] && echo "stamp-before-load" >> "$FAKE_LOG"
if [ "$FAKE_LOAD" = fail ]; then echo "sermons: load: the database refused" >&2; exit 1; fi
echo "loaded"
`

type refreshRig struct {
	t      *testing.T
	script string // the repo's scripts directory
	stubs  string // the directory of fake commands at the front of PATH
	clone  string
	origin string
	home   string
	log    string
	env    []string
}

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null",
		"GIT_AUTHOR_NAME=T", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=T", "GIT_COMMITTER_EMAIL=t@example.com")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func newRefreshRig(t *testing.T) *refreshRig {
	t.Helper()
	tmp := t.TempDir()
	r := &refreshRig{t: t, stubs: filepath.Join(tmp, "stubs"), script: repoRoot(t), clone: filepath.Join(tmp, "clone"), origin: filepath.Join(tmp, "origin.git"),
		home: filepath.Join(tmp, "home"), log: filepath.Join(tmp, "calls.log")}
	stubs := filepath.Join(tmp, "stubs")
	for _, d := range []string{stubs, r.home, r.clone} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for name, body := range map[string]string{"go": fakeGoRefresh, "mw": fakeMw, "sermons": fakeSermons} {
		if err := os.WriteFile(filepath.Join(stubs, name), []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	conf := filepath.Join(r.home, ".config/sermon-index")
	if err := os.MkdirAll(conf, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(conf, "env"), []byte("DATABASE_URL=postgres://fake\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git(t, tmp, "init", "--bare", "-b", "main", r.origin)
	git(t, r.clone, "init", "-b", "main")
	git(t, r.clone, "remote", "add", "origin", r.origin)
	for rel, body := range map[string]string{
		"sources/brookfield-first/rows.jsonl":  "old row\n",
		"sources/brookfield-first/source.toml": "id = 'x'\n",
		"sources/allennolan/rows.jsonl":        "old allen row\n",
		"sources/allennolan/source.toml":       "id = 'allennolan'\n",
		"data/morning-rephil.jsonl":            "{\"number\":1}\n",
		"README.md":                            "readme\n",
	} {
		p := filepath.Join(r.clone, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	git(t, r.clone, "add", ".")
	git(t, r.clone, "commit", "-m", "first")
	git(t, r.clone, "push", "-u", "origin", "main")
	r.env = []string{
		"PATH=" + stubs + ":" + os.Getenv("PATH"),
		"SERMON_INDEX_HOME=" + r.home,
		"REFRESH_ROOT=" + r.clone,
		"FAKE_LOG=" + r.log,
		"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null",
		"GIT_AUTHOR_NAME=T", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=T", "GIT_COMMITTER_EMAIL=t@example.com",
	}
	return r
}

func (r *refreshRig) run(script string, extra ...string) (string, int) {
	r.t.Helper()
	cmd := exec.Command("sh", filepath.Join(r.script, script))
	cmd.Dir = r.script
	cmd.Env = append(append([]string{}, r.env...), extra...)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	code := 0
	if err := cmd.Run(); err != nil {
		ee, ok := err.(*exec.ExitError)
		if !ok {
			r.t.Fatalf("%s: %v", script, err)
		}
		code = ee.ExitCode()
	}
	return out.String(), code
}

func (r *refreshRig) stamp() string {
	return filepath.Join(r.home, ".local/state/sermon-index/brookfield-refreshed")
}

func (r *refreshRig) writeStamp(at time.Time) {
	r.t.Helper()
	if err := os.MkdirAll(filepath.Dir(r.stamp()), 0o755); err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(r.stamp(), []byte(strconv.FormatInt(at.Unix(), 10)+"\n"), 0o644); err != nil {
		r.t.Fatal(err)
	}
}

func (r *refreshRig) commits() string { return git(r.t, r.clone, "rev-list", "--count", "HEAD") }

func (r *refreshRig) file(rel string) string {
	b, err := os.ReadFile(filepath.Join(r.clone, rel))
	if err != nil {
		r.t.Fatal(err)
	}
	return string(b)
}

func TestRefreshCommitsAndPushesWhenTheOutputChanged(t *testing.T) {
	r := newRefreshRig(t)
	out, code := r.run("scripts/refresh-brookfield.sh", "FAKE_FETCH=ok", "FAKE_ROWS=new row")
	if code != 0 {
		t.Fatalf("exit %d:\n%s", code, out)
	}
	if got := r.commits(); got != "2" {
		t.Errorf("commits = %s, want 2 (a commit for the changed output)", got)
	}
	if got := r.file("sources/brookfield-first/rows.jsonl"); got != "new row\n" {
		t.Errorf("rows.jsonl = %q", got)
	}
	if st := git(t, r.clone, "status", "--porcelain"); st != "" {
		t.Errorf("the tree is not clean after the commit:\n%s", st)
	}
	if head, remote := git(t, r.clone, "rev-parse", "HEAD"), git(t, r.origin, "rev-parse", "main"); head != remote {
		t.Errorf("the commit was not pushed: HEAD %s, origin %s", head, remote)
	}
	msg := git(t, r.clone, "log", "-1", "--format=%B")
	if strings.Contains(strings.ToLower(msg), "co-authored") || strings.Contains(strings.ToLower(msg), "generated") {
		t.Errorf("the commit message carries an attribution line:\n%s", msg)
	}
	// Only the data files were committed.
	if files := git(t, r.clone, "show", "--name-only", "--format=", "HEAD"); strings.Contains(files, "README.md") {
		t.Errorf("the commit holds more than the data files:\n%s", files)
	}
	b, err := os.ReadFile(r.stamp())
	if err != nil {
		t.Fatalf("no stamp after a good run: %v", err)
	}
	at, err := strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64)
	if err != nil || time.Since(time.Unix(at, 0)) > time.Minute {
		t.Errorf("stamp %q is not a recent epoch (%v)", b, err)
	}
	// The key reached the one go run, and is printed nowhere.
	logb, _ := os.ReadFile(r.log)
	if !strings.Contains(string(logb), "key-in-environment ./tools/brookfield-youtube") {
		t.Errorf("the key did not reach go run's environment:\n%s", logb)
	}
	if strings.Contains(out, fakeKey) || strings.Contains(string(logb), fakeKey) {
		t.Error("the key was printed or logged")
	}
	if st := git(t, r.clone, "log", "--all", "-p"); strings.Contains(st, fakeKey) {
		t.Error("the key is in the repository")
	}
}

func TestRefreshWithTheSameBytesMakesNoCommit(t *testing.T) {
	r := newRefreshRig(t)
	out, code := r.run("scripts/refresh-brookfield.sh", "FAKE_FETCH=ok", "FAKE_ROWS=old row")
	if code != 0 {
		t.Fatalf("exit %d:\n%s", code, out)
	}
	if got := r.commits(); got != "1" {
		t.Errorf("commits = %s, want 1 (nothing changed, nothing to commit)", got)
	}
	if !strings.Contains(out, "unchanged") {
		t.Errorf("the run does not say the list was unchanged:\n%s", out)
	}
	// A refresh that found nothing new is still a good refresh: the 30 days
	// start again, so the stamp is written.
	if _, err := os.Stat(r.stamp()); err != nil {
		t.Errorf("no stamp after an unchanged run: %v", err)
	}
}

func TestRefreshWhenTheFetchFailsLeavesTheFilesAndFails(t *testing.T) {
	for _, mode := range []string{"fail", "partial"} {
		t.Run(mode, func(t *testing.T) {
			r := newRefreshRig(t)
			old := time.Now().Add(-10 * 24 * time.Hour)
			r.writeStamp(old)
			before := r.file("sources/brookfield-first/rows.jsonl")
			out, code := r.run("scripts/refresh-brookfield.sh", "FAKE_FETCH="+mode, "FAKE_ROWS=new row")
			if code == 0 {
				t.Fatalf("exit 0 though the fetch failed:\n%s", out)
			}
			if !strings.Contains(out, "brookfield-youtube") {
				t.Errorf("the failure does not say what failed:\n%s", out)
			}
			if got := r.file("sources/brookfield-first/rows.jsonl"); got != before {
				t.Errorf("rows.jsonl changed to %q", got)
			}
			if st := git(t, r.clone, "status", "--porcelain"); st != "" {
				t.Errorf("the tree is not clean after the failure:\n%s", st)
			}
			if got := r.commits(); got != "1" {
				t.Errorf("commits = %s, want 1", got)
			}
			b, _ := os.ReadFile(r.stamp())
			if strings.TrimSpace(string(b)) != strconv.FormatInt(old.Unix(), 10) {
				t.Errorf("a failed run moved the stamp to %q", b)
			}
		})
	}
}

func TestRefreshWhenTheKeyCannotBeReadDoesNotFetch(t *testing.T) {
	r := newRefreshRig(t)
	out, code := r.run("scripts/refresh-brookfield.sh", "FAKE_MW=down", "FAKE_ROWS=new row")
	if code == 0 {
		t.Fatalf("exit 0 though the key could not be read:\n%s", out)
	}
	logb, _ := os.ReadFile(r.log)
	if strings.Contains(string(logb), "go run") {
		t.Error("go run was started without a key")
	}
	if _, err := os.Stat(r.stamp()); err == nil {
		t.Error("a failed run wrote the stamp")
	}
}

func TestRefreshRefusesAnEditedDataFile(t *testing.T) {
	r := newRefreshRig(t)
	if err := os.WriteFile(filepath.Join(r.clone, "sources/brookfield-first/rows.jsonl"), []byte("someone's edit\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out, code := r.run("scripts/refresh-brookfield.sh", "FAKE_ROWS=new row")
	if code == 0 {
		t.Fatalf("exit 0 over an edited data file:\n%s", out)
	}
	if got := r.file("sources/brookfield-first/rows.jsonl"); got != "someone's edit\n" {
		t.Errorf("the edit was overwritten: %q", got)
	}
}

func TestRefreshPushesAnEarlierCommitThatNeverLeft(t *testing.T) {
	r := newRefreshRig(t)
	// A first run whose push is refused commits and fails; the next run,
	// finding the same list, pushes what is waiting and succeeds.
	hook := filepath.Join(r.origin, "hooks/pre-receive")
	if err := os.MkdirAll(filepath.Dir(hook), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(hook, []byte("#!/bin/sh\necho refused >&2\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	out, code := r.run("scripts/refresh-brookfield.sh", "FAKE_ROWS=new row")
	if code == 0 {
		t.Fatalf("exit 0 though the push was refused:\n%s", out)
	}
	if _, err := os.Stat(r.stamp()); err == nil {
		t.Error("the stamp was written though the push failed")
	}
	_ = os.Remove(hook)
	out, code = r.run("scripts/refresh-brookfield.sh", "FAKE_ROWS=new row")
	if code != 0 {
		t.Fatalf("second run exit %d:\n%s", code, out)
	}
	if head, remote := git(t, r.clone, "rev-parse", "HEAD"), git(t, r.origin, "rev-parse", "main"); head != remote {
		t.Errorf("the waiting commit was not pushed: HEAD %s, origin %s", head, remote)
	}
	if got := r.commits(); got != "2" {
		t.Errorf("commits = %s, want 2", got)
	}
}

func (r *refreshRig) calls() string {
	b, _ := os.ReadFile(r.log)
	return string(b)
}

func TestRefreshLoadsTheSourcesAfterThePushAndBeforeTheStamp(t *testing.T) {
	for name, rows := range map[string]string{"changed": "new row", "unchanged": "old row"} {
		t.Run(name, func(t *testing.T) {
			r := newRefreshRig(t)
			out, code := r.run("scripts/refresh-brookfield.sh", "FAKE_ROWS="+rows)
			if code != 0 {
				t.Fatalf("exit %d:\n%s", code, out)
			}
			log := r.calls()
			if want := "sermons load --all " + r.clone + "/sources"; !strings.Contains(log, want) {
				t.Errorf("no %q in the calls:\n%s", want, log)
			}
			if n := strings.Count(log, "sermons load"); n != 1 {
				t.Errorf("load ran %d times, want 1:\n%s", n, log)
			}
			if !strings.Contains(log, "database-url-in-environment") {
				t.Errorf("the load did not get the service's env file:\n%s", log)
			}
			if strings.Contains(log, "key-reached-load") {
				t.Errorf("the YouTube key reached the load:\n%s", log)
			}
			if !strings.Contains(log, "load-after-push") {
				t.Errorf("the load ran before the commit was on the remote:\n%s", log)
			}
			if strings.Contains(log, "stamp-before-load") {
				t.Errorf("the stamp was written before the load:\n%s", log)
			}
			if _, err := os.Stat(r.stamp()); err != nil {
				t.Errorf("no stamp after a good run: %v", err)
			}
		})
	}
}

func TestRefreshWhenTheLoadFailsFailsAndLeavesTheStamp(t *testing.T) {
	r := newRefreshRig(t)
	old := time.Now().Add(-10 * 24 * time.Hour)
	r.writeStamp(old)
	out, code := r.run("scripts/refresh-brookfield.sh", "FAKE_ROWS=new row", "FAKE_LOAD=fail")
	if code == 0 {
		t.Fatalf("exit 0 though the load failed:\n%s", out)
	}
	if !strings.Contains(out, "load") {
		t.Errorf("the failure does not say the load failed:\n%s", out)
	}
	b, _ := os.ReadFile(r.stamp())
	if strings.TrimSpace(string(b)) != strconv.FormatInt(old.Unix(), 10) {
		t.Errorf("a failed load moved the stamp to %q", b)
	}
	// The commit was made and pushed before the load: it is kept.
	if head, remote := git(t, r.clone, "rev-parse", "HEAD"), git(t, r.origin, "rev-parse", "main"); head != remote {
		t.Errorf("the commit was not pushed: HEAD %s, origin %s", head, remote)
	}
	// The next run, with the database back, loads and writes the stamp.
	if out, code := r.run("scripts/refresh-brookfield.sh", "FAKE_ROWS=new row"); code != 0 {
		t.Fatalf("second run exit %d:\n%s", code, out)
	}
	b, _ = os.ReadFile(r.stamp())
	if strings.TrimSpace(string(b)) == strconv.FormatInt(old.Unix(), 10) {
		t.Error("the stamp was not moved by the good run after the failed load")
	}
}

func TestRefreshWithoutTheServiceEnvFileDoesNotLoadOrStamp(t *testing.T) {
	r := newRefreshRig(t)
	if err := os.Remove(filepath.Join(r.home, ".config/sermon-index/env")); err != nil {
		t.Fatal(err)
	}
	out, code := r.run("scripts/refresh-brookfield.sh", "FAKE_ROWS=new row")
	if code == 0 {
		t.Fatalf("exit 0 with no env file:\n%s", out)
	}
	if strings.Contains(r.calls(), "sermons load") {
		t.Error("load ran without the env file")
	}
	if _, err := os.Stat(r.stamp()); err == nil {
		t.Error("the stamp was written though the load could not run")
	}
}

func TestStaleCheck(t *testing.T) {
	r := newRefreshRig(t)
	day := 24 * time.Hour
	// Missing: non-zero, and it says where the stamp should be.
	out, code := r.run("scripts/check-brookfield-stale.sh")
	if code == 0 || !strings.Contains(out, "brookfield-refreshed") {
		t.Errorf("missing stamp: exit %d, output %q", code, out)
	}
	// 26 days: still inside the 27.
	r.writeStamp(time.Now().Add(-26 * day))
	if out, code := r.run("scripts/check-brookfield-stale.sh"); code != 0 {
		t.Errorf("26 days old: exit %d:\n%s", code, out)
	}
	// 28 days: stale, and the message says so in days.
	r.writeStamp(time.Now().Add(-28 * day))
	out, code = r.run("scripts/check-brookfield-stale.sh")
	if code == 0 || !strings.Contains(out, "28 days") {
		t.Errorf("28 days old: exit %d, output %q", code, out)
	}
	// Just refreshed.
	r.writeStamp(time.Now())
	if out, code := r.run("scripts/check-brookfield-stale.sh"); code != 0 {
		t.Errorf("fresh: exit %d:\n%s", code, out)
	}
	// A stamp that is not a number is as good as none.
	if err := os.WriteFile(r.stamp(), []byte("yesterday\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, code := r.run("scripts/check-brookfield-stale.sh"); code == 0 {
		t.Errorf("garbage stamp: exit 0:\n%s", out)
	}
}

func TestRefreshUnits(t *testing.T) {
	root := repoRoot(t)
	read := func(name string) string {
		b, err := os.ReadFile(filepath.Join(root, "deploy/laptop", name))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	want := map[string][]string{
		"sermon-index-brookfield-refresh.service": {
			"Description=", "OnFailure=mw-unit-failed@%n.service", "Type=oneshot",
			"ExecStart=/bin/sh %h/sermon-index/scripts/refresh-brookfield.sh", "TimeoutStartSec=",
			"EnvironmentFile=-%h/.config/mw/dispatch.env", "Environment=SERMONS=%h/.local/bin/sermons",
		},
		"sermon-index-brookfield-stale.service": {
			"Description=", "OnFailure=mw-unit-failed@%n.service", "Type=oneshot",
			"ExecStart=/bin/sh %h/sermon-index/scripts/check-brookfield-stale.sh", "TimeoutStartSec=",
		},
		"sermon-index-brookfield-refresh.timer": {
			"Description=", "OnCalendar=*-*-* 18:00:00 UTC", "Persistent=true", "WantedBy=timers.target",
		},
		"sermon-index-brookfield-stale.timer": {
			"Description=", "OnCalendar=*-*-* 13:00:00 UTC", "Persistent=true", "WantedBy=timers.target",
		},
	}
	for name, lines := range want {
		body := read(name)
		for _, l := range lines {
			if !strings.Contains(body, l) {
				t.Errorf("%s lacks %q", name, l)
			}
		}
		if strings.Contains(body, "AI"+"za") || strings.Contains(body, "YOUTUBE_API_KEY=") {
			t.Errorf("%s holds a key", name)
		}
	}
	// A timer's unit is named by the timer's own name: the .timer needs no
	// Unit= line, and must not name another.
	for _, name := range []string{"sermon-index-brookfield-refresh.timer", "sermon-index-brookfield-stale.timer"} {
		if strings.Contains(read(name), "Unit=") {
			t.Errorf("%s names a Unit=", name)
		}
	}
}

func TestInstallEnablesTheRefreshTimersAndUninstallRemovesThem(t *testing.T) {
	r := newRig(t)
	r.install()
	units := []string{"sermon-index-brookfield-refresh.service", "sermon-index-brookfield-refresh.timer",
		"sermon-index-brookfield-stale.service", "sermon-index-brookfield-stale.timer"}
	for _, u := range units {
		want, err := os.ReadFile(filepath.Join(r.root, "deploy/laptop", u))
		if err != nil {
			t.Fatal(err)
		}
		if got := r.read(".config/systemd/user/" + u); got != string(want) {
			t.Errorf("installed %s differs from deploy/laptop/%s", u, u)
		}
	}
	for _, timer := range []string{"sermon-index-brookfield-refresh.timer", "sermon-index-brookfield-stale.timer"} {
		if !strings.Contains(r.calls(), "systemctl --user enable --now "+timer) {
			t.Errorf("%s was not enabled and started:\n%s", timer, r.calls())
		}
	}
	// The services are run by their timers, never enabled themselves.
	for _, svc := range []string{"sermon-index-brookfield-refresh.service", "sermon-index-brookfield-stale.service"} {
		if strings.Contains(r.calls(), "enable --now "+svc) {
			t.Errorf("%s was enabled", svc)
		}
	}
	// A second install enables nothing again.
	r.clearCalls()
	second := r.install()
	if !strings.Contains(second, "nothing changed") {
		t.Errorf("the second install did not say nothing changed:\n%s", second)
	}
	if strings.Contains(r.calls(), "enable --now sermon-index-brookfield") {
		t.Errorf("the second run enabled a timer again:\n%s", r.calls())
	}
	// The install never fetches or refreshes anything.
	if strings.Contains(r.calls(), "brookfield-youtube") || strings.Contains(r.calls(), "secrets") {
		t.Errorf("the install ran the refresh:\n%s", r.calls())
	}

	r.clearCalls()
	if out, code := r.run("scripts/uninstall-laptop.sh"); code != 0 {
		t.Fatalf("uninstall exited %d:\n%s", code, out)
	}
	for _, u := range units {
		if _, err := os.Stat(r.path(".config/systemd/user/" + u)); !os.IsNotExist(err) {
			t.Errorf("%s is still there", u)
		}
	}
	for _, timer := range []string{"sermon-index-brookfield-refresh.timer", "sermon-index-brookfield-stale.timer"} {
		if !strings.Contains(r.calls(), "systemctl --user disable --now "+timer) {
			t.Errorf("uninstall did not disable %s:\n%s", timer, r.calls())
		}
	}
}

func TestRefreshRunsAllennolanWithTheKeyAndCommitsOnlyWhatChanged(t *testing.T) {
	r := newRefreshRig(t)
	// Brookfield unchanged, allennolan changed: one commit, holding allennolan only.
	out, code := r.run("scripts/refresh-brookfield.sh", "FAKE_ROWS=old row", "FAKE_ALLEN_ROWS=new allen row")
	if code != 0 {
		t.Fatalf("exit %d:\n%s", code, out)
	}
	if !strings.Contains(r.calls(), "go run ./tools/allennolan-youtube") {
		t.Errorf("allennolan-youtube was not run:\n%s", r.calls())
	}
	if !strings.Contains(r.calls(), "key-in-environment ./tools/allennolan-youtube") {
		t.Errorf("the key did not reach allennolan-youtube:\n%s", r.calls())
	}
	if strings.Contains(out, fakeKey) || strings.Contains(r.calls(), fakeKey) {
		t.Error("the key was printed or logged")
	}
	if got := r.file("sources/allennolan/rows.jsonl"); got != "new allen row\n" {
		t.Errorf("allennolan rows.jsonl = %q", got)
	}
	if got := r.commits(); got != "2" {
		t.Errorf("commits = %s, want 2", got)
	}
	files := git(t, r.clone, "show", "--name-only", "--format=", "HEAD")
	if files != "sources/allennolan/rows.jsonl" {
		t.Errorf("the commit holds %q, want only sources/allennolan/rows.jsonl", files)
	}
	if head, remote := git(t, r.clone, "rev-parse", "HEAD"), git(t, r.origin, "rev-parse", "main"); head != remote {
		t.Errorf("the commit was not pushed")
	}
	if _, err := os.Stat(r.stamp()); err != nil {
		t.Errorf("no stamp after a good run: %v", err)
	}
}

func TestRefreshWithAllennolanUnchangedMakesNoCommit(t *testing.T) {
	r := newRefreshRig(t)
	out, code := r.run("scripts/refresh-brookfield.sh", "FAKE_ROWS=old row", "FAKE_ALLEN_ROWS=old allen row")
	if code != 0 {
		t.Fatalf("exit %d:\n%s", code, out)
	}
	if got := r.commits(); got != "1" {
		t.Errorf("commits = %s, want 1", got)
	}
	if !strings.Contains(r.calls(), "go run ./tools/allennolan-youtube") {
		t.Errorf("allennolan-youtube was not run:\n%s", r.calls())
	}
}

func TestRefreshWhenAllennolanFailsRestoresBothAndLeavesTheStamp(t *testing.T) {
	for _, mode := range []string{"fail", "partial"} {
		t.Run(mode, func(t *testing.T) {
			r := newRefreshRig(t)
			old := time.Now().Add(-10 * 24 * time.Hour)
			r.writeStamp(old)
			out, code := r.run("scripts/refresh-brookfield.sh", "FAKE_ROWS=old row", "FAKE_ALLEN="+mode)
			if code == 0 {
				t.Fatalf("exit 0 though allennolan-youtube failed:\n%s", out)
			}
			if !strings.Contains(out, "allennolan-youtube") {
				t.Errorf("the failure does not say what failed:\n%s", out)
			}
			if got := r.file("sources/allennolan/rows.jsonl"); got != "old allen row\n" {
				t.Errorf("allennolan rows.jsonl changed to %q", got)
			}
			if st := git(t, r.clone, "status", "--porcelain"); st != "" {
				t.Errorf("the tree is not clean after the failure:\n%s", st)
			}
			if got := r.commits(); got != "1" {
				t.Errorf("commits = %s, want 1", got)
			}
			b, _ := os.ReadFile(r.stamp())
			if strings.TrimSpace(string(b)) != strconv.FormatInt(old.Unix(), 10) {
				t.Errorf("a failed run moved the stamp to %q", b)
			}
		})
	}
}

func TestRefreshWhenAllennolanFailsStillKeepsBrookfieldsNewList(t *testing.T) {
	r := newRefreshRig(t)
	old := time.Now().Add(-10 * 24 * time.Hour)
	r.writeStamp(old)
	out, code := r.run("scripts/refresh-brookfield.sh", "FAKE_ROWS=new row", "FAKE_ALLEN=fail")
	if code == 0 {
		t.Fatalf("exit 0 though allennolan-youtube failed:\n%s", out)
	}
	if got := r.file("sources/brookfield-first/rows.jsonl"); got != "new row\n" {
		t.Errorf("brookfield's new list was dropped: %q", got)
	}
	if got := r.commits(); got != "2" {
		t.Errorf("commits = %s, want 2", got)
	}
	if files := git(t, r.clone, "show", "--name-only", "--format=", "HEAD"); strings.Contains(files, "allennolan") {
		t.Errorf("the commit holds allennolan files:\n%s", files)
	}
	b, _ := os.ReadFile(r.stamp())
	if strings.TrimSpace(string(b)) != strconv.FormatInt(old.Unix(), 10) {
		t.Errorf("a failed run moved the stamp to %q", b)
	}
}

func TestRefreshRefusesAnEditedAllennolanFile(t *testing.T) {
	r := newRefreshRig(t)
	if err := os.WriteFile(filepath.Join(r.clone, "sources/allennolan/rows.jsonl"), []byte("someone's edit\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out, code := r.run("scripts/refresh-brookfield.sh", "FAKE_ROWS=new row")
	if code == 0 {
		t.Fatalf("exit 0 over an edited allennolan file:\n%s", out)
	}
	if got := r.file("sources/allennolan/rows.jsonl"); got != "someone's edit\n" {
		t.Errorf("the edit was overwritten: %q", got)
	}
}

func TestStaleMessageAndRefreshUnitNameAllennolan(t *testing.T) {
	r := newRefreshRig(t)
	r.writeStamp(time.Now().Add(-28 * 24 * time.Hour))
	if out, code := r.run("scripts/check-brookfield-stale.sh"); code == 0 || !strings.Contains(out, "allennolan") {
		t.Errorf("the stale message does not name allennolan: exit %d, %q", code, out)
	}
	b, err := os.ReadFile(filepath.Join(repoRoot(t), "deploy/laptop/sermon-index-brookfield-refresh.service"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), "allennolan") {
		t.Error("the refresh service does not say it also refreshes allennolan")
	}
}

// bigBaseline replaces the rig's one-line files with 100 rows of Brookfield
// First, 100 Morning RePhil episodes and 100 rows of allennolan, and a report
// that says 90 entries of the church's list were merged, and commits and
// pushes them: the sizes a drop is measured against.
func (r *refreshRig) bigBaseline() {
	r.t.Helper()
	gen := func(n int, prefix string, json bool) string {
		var b strings.Builder
		for i := 1; i <= n; i++ {
			if json {
				b.WriteString("{\"number\":" + strconv.Itoa(i) + "}\n")
			} else {
				b.WriteString(prefix + strconv.Itoa(i) + "\n")
			}
		}
		return b.String()
	}
	for rel, body := range map[string]string{
		"sources/brookfield-first/rows.jsonl": gen(100, "row ", false),
		"sources/allennolan/rows.jsonl":       gen(100, "allen row ", false),
		"data/morning-rephil.jsonl":           gen(100, "", true),
		"sources/brookfield-first/REPORT.md":  "- Entries in the list: 100\n- Merged into a row: 90\n",
	} {
		if err := os.WriteFile(filepath.Join(r.clone, rel), []byte(body), 0o644); err != nil {
			r.t.Fatal(err)
		}
	}
	git(r.t, r.clone, "add", ".")
	git(r.t, r.clone, "commit", "-m", "big baseline")
	git(r.t, r.clone, "push", "origin", "main")
}

// A run whose output has lost more than 2% of a list, or of the church's list
// matches, is not committed: it exits non-zero with both counts, and the files
// are as they were. The 16:00Z run of 2026-12-21 wrote 311 sermons for 359
// (and 296 matches for 344) because the API gave 49 entries of the playlist as
// "Deleted video".
func TestRefreshRefusesAShrunkList(t *testing.T) {
	for _, tc := range []struct {
		name    string
		env     []string
		file    string // the file whose old count is named
		counts  string // "100 ... 50" as the message must give them
		leaveOK []string
	}{
		{"brookfield rows", []string{"FAKE_ROWS_N=52", "FAKE_MERGED=90"}, "sources/brookfield-first/rows.jsonl", "100 -> 52", nil},
		{"church list matches", []string{"FAKE_ROWS_N=100", "FAKE_MERGED=50"}, "sources/brookfield-first/rows.jsonl", "90 -> 50", nil},
		{"morning rephil", []string{"FAKE_ROWS_N=100", "FAKE_MERGED=90", "FAKE_REPHIL_N=60"}, "data/morning-rephil.jsonl", "100 -> 60", nil},
		{"allennolan", []string{"FAKE_ROWS_N=100", "FAKE_MERGED=90", "FAKE_REPHIL_N=100", "FAKE_ALLEN_N=40"}, "sources/allennolan/rows.jsonl", "100 -> 40", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRefreshRig(t)
			r.bigBaseline()
			old := time.Now().Add(-10 * 24 * time.Hour)
			r.writeStamp(old)
			before := r.file(tc.file)
			head := git(t, r.clone, "rev-parse", "HEAD")
			out, code := r.run("scripts/refresh-brookfield.sh", append([]string{"FAKE_FETCH=ok", "FAKE_ALLEN_N=100", "FAKE_REPHIL_N=100"}, tc.env...)...)
			if code == 0 {
				t.Fatalf("exit 0 though the list shrank:\n%s", out)
			}
			if !strings.Contains(out, tc.counts) {
				t.Errorf("the message does not give both counts %q:\n%s", tc.counts, out)
			}
			if got := git(t, r.clone, "rev-parse", "HEAD"); got != head {
				t.Errorf("a shrunk list was committed (%s -> %s)", head, got)
			}
			if got := r.file(tc.file); got != before {
				t.Errorf("%s was not put back", tc.file)
			}
			if st := git(t, r.clone, "status", "--porcelain"); st != "" {
				t.Errorf("the tree is not clean after the refusal:\n%s", st)
			}
			b, _ := os.ReadFile(r.stamp())
			if strings.TrimSpace(string(b)) != strconv.FormatInt(old.Unix(), 10) {
				t.Errorf("a refused run moved the stamp to %q", b)
			}
		})
	}
}

// The unit's OnFailure= mail carries the last 20 lines of the unit's journal
// (mw doctor unit-failed), and the load that follows a refusal can print more
// than that, so the refusal and both counts are said again in the run's last
// line, the one the mail cannot miss.
func TestRefreshRefusalIsTheLastLineOfTheRun(t *testing.T) {
	r := newRefreshRig(t)
	r.bigBaseline()
	out, code := r.run("scripts/refresh-brookfield.sh", "FAKE_FETCH=ok", "FAKE_ALLEN_N=100", "FAKE_REPHIL_N=100", "FAKE_ROWS_N=52", "FAKE_MERGED=90")
	if code == 0 {
		t.Fatalf("exit 0 though the list shrank:\n%s", out)
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	last := lines[len(lines)-1]
	for _, want := range []string{"100 -> 52", "sources/brookfield-first/rows.jsonl", "not committed"} {
		if !strings.Contains(last, want) {
			t.Errorf("the last line does not hold %q:\n%s", want, last)
		}
	}
}

// A normal run, which loses a row or two (a video made private) and gains
// others, still commits.
func TestRefreshWithASmallDropStillCommits(t *testing.T) {
	r := newRefreshRig(t)
	r.bigBaseline()
	out, code := r.run("scripts/refresh-brookfield.sh", "FAKE_FETCH=ok", "FAKE_ROWS_N=99", "FAKE_MERGED=89", "FAKE_REPHIL_N=102", "FAKE_ALLEN_N=100")
	if code != 0 {
		t.Fatalf("exit %d:\n%s", code, out)
	}
	if got := r.commits(); got != "3" {
		t.Errorf("commits = %s, want 3 (the baseline and the refresh)", got)
	}
	if got := git(t, r.clone, "rev-parse", "HEAD"); got != git(t, r.origin, "rev-parse", "main") {
		t.Error("the commit was not pushed")
	}
}

// The tools drop a video only when videos.list confirms it gone and say how
// many in REPORT.md ("Confirmed deleted, ..."), so a real mass deletion is not
// a shrunk list: the guard counts only what fell short of that.
func TestRefreshCommitsAMassDeletionTheToolsConfirmed(t *testing.T) {
	for _, tc := range []struct {
		name string
		env  []string
	}{
		{"brookfield rows and church matches", []string{"FAKE_ROWS_N=70", "FAKE_MERGED=63", "FAKE_DELETED=30", "FAKE_REPHIL_N=100", "FAKE_ALLEN_N=100"}},
		{"morning rephil", []string{"FAKE_ROWS_N=100", "FAKE_MERGED=90", "FAKE_REPHIL_N=60", "FAKE_DELETED=0", "FAKE_DELETED_REPHIL=40", "FAKE_ALLEN_N=100"}},
		{"allennolan", []string{"FAKE_ROWS_N=100", "FAKE_MERGED=90", "FAKE_REPHIL_N=100", "FAKE_ALLEN_N=60", "FAKE_ALLEN_DELETED=40"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRefreshRig(t)
			r.bigBaseline()
			out, code := r.run("scripts/refresh-brookfield.sh", append([]string{"FAKE_FETCH=ok"}, tc.env...)...)
			if code != 0 {
				t.Fatalf("exit %d though every drop was confirmed:\n%s", code, out)
			}
			if got := r.commits(); got != "3" {
				t.Errorf("commits = %s, want 3 (the baseline and the refresh)", got)
			}
		})
	}
}

// Confirmed deletions do not excuse a list that lost more than they say: 48
// of 100 rows are gone and 10 are confirmed, so 38 are not accounted for.
func TestRefreshRefusesWhatTheConfirmedDeletionsDoNotAccountFor(t *testing.T) {
	r := newRefreshRig(t)
	r.bigBaseline()
	head := git(t, r.clone, "rev-parse", "HEAD")
	out, code := r.run("scripts/refresh-brookfield.sh", "FAKE_FETCH=ok", "FAKE_ALLEN_N=100", "FAKE_REPHIL_N=100", "FAKE_ROWS_N=52", "FAKE_MERGED=90", "FAKE_DELETED=10")
	if code == 0 {
		t.Fatalf("exit 0 though 38 rows were not accounted for:\n%s", out)
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	last := lines[len(lines)-1]
	for _, want := range []string{"100 -> 52", "10 confirmed deleted", "not committed"} {
		if !strings.Contains(last, want) {
			t.Errorf("the last line does not hold %q:\n%s", want, last)
		}
	}
	if got := git(t, r.clone, "rev-parse", "HEAD"); got != head {
		t.Error("a shrunk list was committed")
	}
}

// A livestream scheduled and not begun is taken out of the file by the tool,
// which says how many lines it took out ("Upcoming, taken out of the file");
// that is no deletion and no short answer, so the guard does not count it as
// lost, and does not excuse more than it says.
func TestRefreshCommitsWhatTheToolTookOutForAnUpcomingStream(t *testing.T) {
	for _, tc := range []struct {
		name string
		env  []string
	}{
		{"morning rephil", []string{"FAKE_ROWS_N=100", "FAKE_MERGED=90", "FAKE_REPHIL_N=96", "FAKE_UPCOMING=0", "FAKE_UPCOMING_REPHIL=4", "FAKE_ALLEN_N=100"}},
		{"brookfield rows and church matches", []string{"FAKE_ROWS_N=96", "FAKE_MERGED=86", "FAKE_UPCOMING=4", "FAKE_REPHIL_N=100", "FAKE_ALLEN_N=100"}},
		{"allennolan", []string{"FAKE_ROWS_N=100", "FAKE_MERGED=90", "FAKE_REPHIL_N=100", "FAKE_ALLEN_N=96", "FAKE_ALLEN_UPCOMING=4"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRefreshRig(t)
			r.bigBaseline()
			out, code := r.run("scripts/refresh-brookfield.sh", append([]string{"FAKE_FETCH=ok"}, tc.env...)...)
			if code != 0 {
				t.Fatalf("exit %d though the lines were an upcoming stream's:\n%s", code, out)
			}
			if got := r.commits(); got != "3" {
				t.Errorf("commits = %s, want 3 (the baseline and the refresh)", got)
			}
		})
	}
}

func TestRefreshRefusesWhatTheUpcomingStreamsDoNotAccountFor(t *testing.T) {
	r := newRefreshRig(t)
	r.bigBaseline()
	head := git(t, r.clone, "rev-parse", "HEAD")
	out, code := r.run("scripts/refresh-brookfield.sh", "FAKE_FETCH=ok", "FAKE_ALLEN_N=100", "FAKE_REPHIL_N=100", "FAKE_ROWS_N=52", "FAKE_MERGED=90", "FAKE_UPCOMING=2")
	if code == 0 {
		t.Fatalf("exit 0 though 46 rows were not accounted for:\n%s", out)
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	last := lines[len(lines)-1]
	for _, want := range []string{"100 -> 52", "2 upcoming taken out", "not committed"} {
		if !strings.Contains(last, want) {
			t.Errorf("the last line does not hold %q:\n%s", want, last)
		}
	}
	if got := git(t, r.clone, "rev-parse", "HEAD"); got != head {
		t.Error("a shrunk list was committed")
	}
}
