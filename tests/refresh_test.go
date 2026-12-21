package tests

// Tests of allennolan's refresh: scripts/refresh-allennolan.sh,
// scripts/check-allennolan-stale.sh and the four units in deploy/laptop that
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

// fakeGoRefresh answers "go run ./tools/allennolan-youtube" the way the tool
// does: it writes rows.jsonl from FAKE_ALLEN_ROWS (or FAKE_ALLEN_N lines), or
// (FAKE_ALLEN=fail) writes nothing and exits 1 as the tool does when the API
// refuses, or (FAKE_ALLEN=partial) leaves a half-written file behind and exits
// 1. It logs that the key reached its environment, never the key.
const fakeGoRefresh = `#!/bin/sh
echo "go $*" >> "$FAKE_LOG"
[ "$1" = run ] || exit 2
[ -n "$YOUTUBE_API_KEY" ] && echo "key-in-environment $2" >> "$FAKE_LOG"
[ "$2" = ./tools/allennolan-youtube ] || exit 2
case "$FAKE_ALLEN" in
fail) echo "allennolan-youtube: playlists.list: 403 quota exceeded" >&2; exit 1 ;;
partial) echo garbage > sources/allennolan/rows.jsonl; echo "allennolan-youtube: disk full" >&2; exit 1 ;;
esac
if [ -n "$FAKE_ALLEN_N" ]; then seq 1 "$FAKE_ALLEN_N" | sed 's/^/allen row /' > sources/allennolan/rows.jsonl
else printf '%s\n' "${FAKE_ALLEN_ROWS:-old allen row}" > sources/allennolan/rows.jsonl; fi
if [ -n "$FAKE_ALLEN_DELETED" ]; then printf -- '- Confirmed deleted, dropped: %s\n' "$FAKE_ALLEN_DELETED" > sources/allennolan/REPORT.md; fi
if [ -n "$FAKE_ALLEN_UPCOMING" ]; then printf -- '- Upcoming, taken out of the file: %s\n' "$FAKE_ALLEN_UPCOMING" >> sources/allennolan/REPORT.md; fi
echo "wrote allennolan"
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
[ -e "$SERMON_INDEX_HOME/.local/state/sermon-index/allennolan-refreshed" ] && echo "stamp-before-load" >> "$FAKE_LOG"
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
		"sources/allennolan/rows.jsonl":  "old allen row\n",
		"sources/allennolan/source.toml": "id = 'allennolan'\n",
		"README.md":                      "readme\n",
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
	return filepath.Join(r.home, ".local/state/sermon-index/allennolan-refreshed")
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
	out, code := r.run("scripts/refresh-allennolan.sh", "FAKE_ALLEN_ROWS=new allen row")
	if code != 0 {
		t.Fatalf("exit %d:\n%s", code, out)
	}
	if got := r.commits(); got != "2" {
		t.Errorf("commits = %s, want 2 (a commit for the changed output)", got)
	}
	if got := r.file("sources/allennolan/rows.jsonl"); got != "new allen row\n" {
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
	// Only allennolan's files were committed.
	if files := git(t, r.clone, "show", "--name-only", "--format=", "HEAD"); files != "sources/allennolan/rows.jsonl" {
		t.Errorf("the commit holds %q, want only sources/allennolan/rows.jsonl", files)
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
	if !strings.Contains(string(logb), "key-in-environment ./tools/allennolan-youtube") {
		t.Errorf("the key did not reach go run's environment:\n%s", logb)
	}
	if strings.Contains(out, fakeKey) || strings.Contains(string(logb), fakeKey) {
		t.Error("the key was printed or logged")
	}
	if st := git(t, r.clone, "log", "--all", "-p"); strings.Contains(st, fakeKey) {
		t.Error("the key is in the repository")
	}
	// The one tool run is allennolan's: nothing of the old collection.
	if n := strings.Count(string(logb), "go run"); n != 1 {
		t.Errorf("go run was called %d times, want 1:\n%s", n, logb)
	}
}

func TestRefreshWithTheSameBytesMakesNoCommit(t *testing.T) {
	r := newRefreshRig(t)
	out, code := r.run("scripts/refresh-allennolan.sh", "FAKE_ALLEN_ROWS=old allen row")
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
			out, code := r.run("scripts/refresh-allennolan.sh", "FAKE_ALLEN="+mode)
			if code == 0 {
				t.Fatalf("exit 0 though allennolan-youtube failed:\n%s", out)
			}
			if !strings.Contains(out, "allennolan-youtube") {
				t.Errorf("the failure does not say what failed:\n%s", out)
			}
			if got := r.file("sources/allennolan/rows.jsonl"); got != "old allen row\n" {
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
	out, code := r.run("scripts/refresh-allennolan.sh", "FAKE_MW=down", "FAKE_ALLEN_ROWS=new allen row")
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
	if err := os.WriteFile(filepath.Join(r.clone, "sources/allennolan/rows.jsonl"), []byte("someone's edit\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out, code := r.run("scripts/refresh-allennolan.sh", "FAKE_ALLEN_ROWS=new allen row")
	if code == 0 {
		t.Fatalf("exit 0 over an edited data file:\n%s", out)
	}
	if got := r.file("sources/allennolan/rows.jsonl"); got != "someone's edit\n" {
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
	out, code := r.run("scripts/refresh-allennolan.sh", "FAKE_ALLEN_ROWS=new allen row")
	if code == 0 {
		t.Fatalf("exit 0 though the push was refused:\n%s", out)
	}
	if _, err := os.Stat(r.stamp()); err == nil {
		t.Error("the stamp was written though the push failed")
	}
	_ = os.Remove(hook)
	out, code = r.run("scripts/refresh-allennolan.sh", "FAKE_ALLEN_ROWS=new allen row")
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
	for name, rows := range map[string]string{"changed": "new allen row", "unchanged": "old allen row"} {
		t.Run(name, func(t *testing.T) {
			r := newRefreshRig(t)
			out, code := r.run("scripts/refresh-allennolan.sh", "FAKE_ALLEN_ROWS="+rows)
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
	out, code := r.run("scripts/refresh-allennolan.sh", "FAKE_ALLEN_ROWS=new allen row", "FAKE_LOAD=fail")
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
	if out, code := r.run("scripts/refresh-allennolan.sh", "FAKE_ALLEN_ROWS=new allen row"); code != 0 {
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
	out, code := r.run("scripts/refresh-allennolan.sh", "FAKE_ALLEN_ROWS=new allen row")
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
	out, code := r.run("scripts/check-allennolan-stale.sh")
	if code == 0 || !strings.Contains(out, "allennolan-refreshed") {
		t.Errorf("missing stamp: exit %d, output %q", code, out)
	}
	// 26 days: still inside the 27.
	r.writeStamp(time.Now().Add(-26 * day))
	if out, code := r.run("scripts/check-allennolan-stale.sh"); code != 0 {
		t.Errorf("26 days old: exit %d:\n%s", code, out)
	}
	// 28 days: stale, and the message says so in days and names allennolan.
	r.writeStamp(time.Now().Add(-28 * day))
	out, code = r.run("scripts/check-allennolan-stale.sh")
	if code == 0 || !strings.Contains(out, "28 days") || !strings.Contains(out, "allennolan") {
		t.Errorf("28 days old: exit %d, output %q", code, out)
	}
	// Just refreshed.
	r.writeStamp(time.Now())
	if out, code := r.run("scripts/check-allennolan-stale.sh"); code != 0 {
		t.Errorf("fresh: exit %d:\n%s", code, out)
	}
	// A stamp that is not a number is as good as none.
	if err := os.WriteFile(r.stamp(), []byte("yesterday\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, code := r.run("scripts/check-allennolan-stale.sh"); code == 0 {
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
		"sermon-index-allennolan-refresh.service": {
			"Description=", "OnFailure=mw-unit-failed@%n.service", "Type=oneshot",
			"ExecStart=/bin/sh %h/sermon-index/scripts/refresh-allennolan.sh", "TimeoutStartSec=",
			"EnvironmentFile=-%h/.config/mw/dispatch.env", "Environment=SERMONS=%h/.local/bin/sermons",
		},
		"sermon-index-allennolan-stale.service": {
			"Description=", "OnFailure=mw-unit-failed@%n.service", "Type=oneshot",
			"ExecStart=/bin/sh %h/sermon-index/scripts/check-allennolan-stale.sh", "TimeoutStartSec=",
		},
		"sermon-index-allennolan-refresh.timer": {
			"Description=", "OnCalendar=Mon *-*-* 18:00:00 UTC", "Persistent=true", "WantedBy=timers.target", "PROVISIONAL",
		},
		"sermon-index-allennolan-stale.timer": {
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
	for _, name := range []string{"sermon-index-allennolan-refresh.timer", "sermon-index-allennolan-stale.timer"} {
		if strings.Contains(read(name), "Unit=") {
			t.Errorf("%s names a Unit=", name)
		}
	}
	// The units of the old collection are gone from the repository.
	for _, u := range oldUnits {
		if _, err := os.Stat(filepath.Join(root, "deploy/laptop", u)); !os.IsNotExist(err) {
			t.Errorf("deploy/laptop/%s is still there", u)
		}
	}
}

func TestInstallEnablesTheRefreshTimersAndUninstallRemovesThem(t *testing.T) {
	r := newRig(t)
	r.install()
	units := []string{"sermon-index-allennolan-refresh.service", "sermon-index-allennolan-refresh.timer",
		"sermon-index-allennolan-stale.service", "sermon-index-allennolan-stale.timer"}
	for _, u := range units {
		want, err := os.ReadFile(filepath.Join(r.root, "deploy/laptop", u))
		if err != nil {
			t.Fatal(err)
		}
		if got := r.read(".config/systemd/user/" + u); got != string(want) {
			t.Errorf("installed %s differs from deploy/laptop/%s", u, u)
		}
	}
	for _, timer := range allennolanTimers {
		if !strings.Contains(r.calls(), "systemctl --user enable --now "+timer) {
			t.Errorf("%s was not enabled and started:\n%s", timer, r.calls())
		}
	}
	// The services are run by their timers, never enabled themselves.
	for _, svc := range []string{"sermon-index-allennolan-refresh.service", "sermon-index-allennolan-stale.service"} {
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
	if strings.Contains(r.calls(), "enable --now sermon-index-allennolan") {
		t.Errorf("the second run enabled a timer again:\n%s", r.calls())
	}
	// The install never fetches or refreshes anything.
	if strings.Contains(r.calls(), "allennolan-youtube") || strings.Contains(r.calls(), "secrets") {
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
	for _, timer := range allennolanTimers {
		if !strings.Contains(r.calls(), "systemctl --user disable --now "+timer) {
			t.Errorf("uninstall did not disable %s:\n%s", timer, r.calls())
		}
	}
}

func TestRefreshUnitNamesAllennolan(t *testing.T) {
	b, err := os.ReadFile(filepath.Join(repoRoot(t), "deploy/laptop/sermon-index-allennolan-refresh.service"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), "allennolan") {
		t.Error("the refresh service does not say it refreshes allennolan")
	}
}

// bigBaseline replaces the rig's one-line list with 100 rows of allennolan and
// commits and pushes them: the size a drop is measured against.
func (r *refreshRig) bigBaseline() {
	r.t.Helper()
	var b strings.Builder
	for i := 1; i <= 100; i++ {
		b.WriteString("allen row " + strconv.Itoa(i) + "\n")
	}
	if err := os.WriteFile(filepath.Join(r.clone, "sources/allennolan/rows.jsonl"), []byte(b.String()), 0o644); err != nil {
		r.t.Fatal(err)
	}
	git(r.t, r.clone, "add", ".")
	git(r.t, r.clone, "commit", "-m", "big baseline")
	git(r.t, r.clone, "push", "origin", "main")
}

// A run whose output has lost more than 2% of the list is not committed: it
// exits non-zero with both counts, and the file is as it was. On 2026-12-21 the
// API gave 49 entries of a playlist as "Deleted video" and a short list was
// written.
func TestRefreshRefusesAShrunkList(t *testing.T) {
	r := newRefreshRig(t)
	r.bigBaseline()
	old := time.Now().Add(-10 * 24 * time.Hour)
	r.writeStamp(old)
	before := r.file("sources/allennolan/rows.jsonl")
	head := git(t, r.clone, "rev-parse", "HEAD")
	out, code := r.run("scripts/refresh-allennolan.sh", "FAKE_ALLEN_N=40")
	if code == 0 {
		t.Fatalf("exit 0 though the list shrank:\n%s", out)
	}
	if !strings.Contains(out, "100 -> 40") {
		t.Errorf("the message does not give both counts:\n%s", out)
	}
	if got := git(t, r.clone, "rev-parse", "HEAD"); got != head {
		t.Errorf("a shrunk list was committed (%s -> %s)", head, got)
	}
	if got := r.file("sources/allennolan/rows.jsonl"); got != before {
		t.Error("rows.jsonl was not put back")
	}
	if st := git(t, r.clone, "status", "--porcelain"); st != "" {
		t.Errorf("the tree is not clean after the refusal:\n%s", st)
	}
	b, _ := os.ReadFile(r.stamp())
	if strings.TrimSpace(string(b)) != strconv.FormatInt(old.Unix(), 10) {
		t.Errorf("a refused run moved the stamp to %q", b)
	}
}

// The unit's OnFailure= mail carries the last 20 lines of the unit's journal
// (mw doctor unit-failed), and the load that follows a refusal can print more
// than that, so the refusal and both counts are said again in the run's last
// line, the one the mail cannot miss.
func TestRefreshRefusalIsTheLastLineOfTheRun(t *testing.T) {
	r := newRefreshRig(t)
	r.bigBaseline()
	out, code := r.run("scripts/refresh-allennolan.sh", "FAKE_ALLEN_N=52")
	if code == 0 {
		t.Fatalf("exit 0 though the list shrank:\n%s", out)
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	last := lines[len(lines)-1]
	for _, want := range []string{"100 -> 52", "sources/allennolan/rows.jsonl", "not committed"} {
		if !strings.Contains(last, want) {
			t.Errorf("the last line does not hold %q:\n%s", want, last)
		}
	}
}

// A normal run, which loses a row or two (a video made private), still commits.
func TestRefreshWithASmallDropStillCommits(t *testing.T) {
	r := newRefreshRig(t)
	r.bigBaseline()
	out, code := r.run("scripts/refresh-allennolan.sh", "FAKE_ALLEN_N=99")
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

// The tool drops a video only when videos.list confirms it gone and says how
// many in REPORT.md ("Confirmed deleted, dropped: N"), so a real mass deletion
// is not a shrunk list; a livestream scheduled and not begun is taken out and
// counted apart ("Upcoming, taken out of the file: N"). The guard counts only
// what fell short of those.
func TestRefreshCommitsWhatTheToolAccountsFor(t *testing.T) {
	for _, tc := range []struct {
		name string
		env  []string
	}{
		{"confirmed deleted", []string{"FAKE_ALLEN_N=60", "FAKE_ALLEN_DELETED=40"}},
		{"upcoming", []string{"FAKE_ALLEN_N=96", "FAKE_ALLEN_UPCOMING=4"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRefreshRig(t)
			r.bigBaseline()
			out, code := r.run("scripts/refresh-allennolan.sh", tc.env...)
			if code != 0 {
				t.Fatalf("exit %d though every drop was accounted for:\n%s", code, out)
			}
			if got := r.commits(); got != "3" {
				t.Errorf("commits = %s, want 3 (the baseline and the refresh)", got)
			}
		})
	}
}

// What the tool does not account for is still refused: 48 of 100 rows are gone
// and 10 are confirmed (or 2 are upcoming), so the rest is a short answer.
func TestRefreshRefusesWhatTheToolDoesNotAccountFor(t *testing.T) {
	for _, tc := range []struct {
		name string
		env  []string
		want string
	}{
		{"confirmed deleted", []string{"FAKE_ALLEN_N=52", "FAKE_ALLEN_DELETED=10"}, "10 confirmed deleted"},
		{"upcoming", []string{"FAKE_ALLEN_N=52", "FAKE_ALLEN_UPCOMING=2"}, "2 upcoming taken out"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRefreshRig(t)
			r.bigBaseline()
			head := git(t, r.clone, "rev-parse", "HEAD")
			out, code := r.run("scripts/refresh-allennolan.sh", tc.env...)
			if code == 0 {
				t.Fatalf("exit 0 though rows were not accounted for:\n%s", out)
			}
			lines := strings.Split(strings.TrimSpace(out), "\n")
			last := lines[len(lines)-1]
			for _, want := range []string{"100 -> 52", tc.want, "not committed"} {
				if !strings.Contains(last, want) {
					t.Errorf("the last line does not hold %q:\n%s", want, last)
				}
			}
			if got := git(t, r.clone, "rev-parse", "HEAD"); got != head {
				t.Error("a shrunk list was committed")
			}
		})
	}
}

// Two runs never write the list together: a run that finds the lock held waits
// for it and, past REFRESH_LOCK_WAIT, fails and changes nothing.
func TestRefreshWaitsForTheLockAndFailsWhenItStaysHeld(t *testing.T) {
	r := newRefreshRig(t)
	lock := filepath.Join(r.home, ".local/state/sermon-index/allennolan.lock")
	if err := os.MkdirAll(filepath.Dir(lock), 0o755); err != nil {
		t.Fatal(err)
	}
	holder := exec.Command("flock", lock, "sleep", "20")
	if err := holder.Start(); err != nil {
		t.Skipf("flock is not available: %v", err)
	}
	defer func() { _ = holder.Process.Kill(); _ = holder.Wait() }()
	time.Sleep(500 * time.Millisecond)
	out, code := r.run("scripts/refresh-allennolan.sh", "REFRESH_LOCK_WAIT=1", "FAKE_ALLEN_ROWS=new allen row")
	if code == 0 || !strings.Contains(out, "allennolan.lock") {
		t.Fatalf("exit %d with the lock held:\n%s", code, out)
	}
	if got := r.file("sources/allennolan/rows.jsonl"); got != "old allen row\n" {
		t.Errorf("a run without the lock changed the list: %q", got)
	}
	if _, err := os.Stat(r.stamp()); err == nil {
		t.Error("a run without the lock wrote the stamp")
	}
}
