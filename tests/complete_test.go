package tests

// Tests of the daily completeness check, scripts/check-brookfield-complete.sh,
// and the two units in deploy/laptop that run it. Each test lays down a small
// checkout (the Brookfield First and allennolan rows, Morning RePhil's file)
// and a home for the check's state in a temporary directory, and fixes "today"
// with COMPLETE_TODAY (2026-12-21, a Monday, so the Sundays before it are
// 12-20 and 12-13). Nothing here reaches YouTube, the vault or the real home.

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

type completeRig struct {
	t     *testing.T
	root  string // the fake checkout
	home  string
	today string
}

func newCompleteRig(t *testing.T) *completeRig {
	t.Helper()
	tmp := t.TempDir()
	r := &completeRig{t: t, root: filepath.Join(tmp, "checkout"), home: filepath.Join(tmp, "home"), today: "2026-12-21"}
	for _, d := range []string{"sources/brookfield-first", "sources/allennolan", "data", r.home} {
		if err := os.MkdirAll(filepath.Join(r.root, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	r.sundays("2026-12-13", "2026-12-20")
	r.allen(3)
	r.rephil(rephilLine(1, "2026-12-10"), rephilLine(2, "2026-12-14"), rephilLine(3, "2026-12-17"))
	return r
}

func rephilLine(n int, date string) string {
	return fmt.Sprintf(`{"number":%d,"title":"Morning RePhil #%d","date":"%s","url":"https://www.youtube.com/watch?v=v%d"}`, n, n, date, n)
}

func (r *completeRig) write(rel string, lines ...string) {
	r.t.Helper()
	if err := os.WriteFile(filepath.Join(r.root, rel), []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		r.t.Fatal(err)
	}
}

// sundays writes Brookfield's rows, one per date.
func (r *completeRig) sundays(dates ...string) {
	var ls []string
	for i, d := range dates {
		ls = append(ls, fmt.Sprintf(`{"id":"id%d","title":"T%d","url":"https://www.youtube.com/watch?v=id%d","kind":"link","date":"%s"}`, i, i, i, d))
	}
	r.write("sources/brookfield-first/rows.jsonl", ls...)
}

func (r *completeRig) allen(n int) {
	var ls []string
	for i := 0; i < n; i++ {
		ls = append(ls, fmt.Sprintf(`{"id":"a%d","title":"A%d","kind":"link"}`, i, i))
	}
	r.write("sources/allennolan/rows.jsonl", ls...)
}

func (r *completeRig) rephil(lines ...string) { r.write("data/morning-rephil.jsonl", lines...) }

func (r *completeRig) stateFile(name string) string {
	return filepath.Join(r.home, ".local/state/sermon-index", name)
}

func (r *completeRig) run(extra ...string) (string, int) {
	r.t.Helper()
	cmd := exec.Command("sh", filepath.Join(repoRoot(r.t), "scripts/check-brookfield-complete.sh"))
	cmd.Env = append([]string{"PATH=" + os.Getenv("PATH"), "SERMON_INDEX_HOME=" + r.home,
		"COMPLETE_ROOT=" + r.root, "COMPLETE_TODAY=" + r.today}, extra...)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	err := cmd.Run()
	code := 0
	if err != nil {
		ee, ok := err.(*exec.ExitError)
		if !ok {
			r.t.Fatal(err)
		}
		code = ee.ExitCode()
	}
	return out.String(), code
}

// findings are the lines of the output that name a finding.
func findings(out string) []string {
	var ls []string
	for _, l := range strings.Split(out, "\n") {
		if strings.HasPrefix(l, "check-brookfield-complete: FOUND ") {
			ls = append(ls, l)
		}
	}
	return ls
}

func (r *completeRig) wantFinding(extra []string, contains ...string) {
	r.t.Helper()
	out, code := r.run(extra...)
	if code == 0 {
		r.t.Fatalf("exit 0, want a finding with %q:\n%s", contains, out)
	}
	fs := findings(out)
	if len(fs) == 0 {
		r.t.Fatalf("no FOUND line:\n%s", out)
	}
	for _, c := range contains {
		if !strings.Contains(strings.Join(fs, "\n"), c) {
			r.t.Errorf("no finding names %q:\n%s", c, out)
		}
	}
}

func TestCompleteCleanLists(t *testing.T) {
	r := newCompleteRig(t)
	out, code := r.run()
	if code != 0 {
		t.Fatalf("exit %d on complete lists:\n%s", code, out)
	}
	if len(findings(out)) != 0 {
		t.Errorf("findings on complete lists:\n%s", out)
	}
	b, err := os.ReadFile(r.stateFile("brookfield-complete-checked"))
	if err != nil || strings.TrimSpace(string(b)) != "2026-12-20" {
		t.Errorf("the checked-date state = %q, %v; want 2026-12-20", b, err)
	}
	// A second run, with nothing new, is clean too.
	if out, code := r.run(); code != 0 {
		t.Errorf("second run exit %d:\n%s", code, out)
	}
}

func TestCompleteSundayWithNoRow(t *testing.T) {
	r := newCompleteRig(t)
	// The Monday-dated Sunday: the 13th's sermon is dated the 14th.
	r.sundays("2026-12-14", "2026-12-20")
	r.wantFinding(nil, "2026-12-13")
	// It is reported again the next day, and not let go until the row is there.
	r.today = "2026-12-22"
	r.wantFinding(nil, "2026-12-13")
	r.sundays("2026-12-13", "2026-12-20")
	if out, code := r.run(); code != 0 {
		t.Fatalf("the row is there, exit %d:\n%s", code, out)
	}
}

func TestCompleteTodaysSundayIsNotYetDue(t *testing.T) {
	r := newCompleteRig(t)
	r.today = "2026-12-20" // Sunday itself: the video may not be up yet
	r.sundays("2026-12-13")
	if out, code := r.run(); code != 0 {
		t.Fatalf("exit %d:\n%s", code, out)
	}
}

func TestCompleteSundayIgnoreList(t *testing.T) {
	r := newCompleteRig(t)
	r.sundays("2026-12-20")
	if err := os.MkdirAll(filepath.Dir(r.stateFile("x")), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(r.stateFile("brookfield-complete-ignore"), []byte("# no service, snow\n2026-12-13\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, code := r.run(); code != 0 {
		t.Fatalf("an ignored Sunday: exit %d:\n%s", code, out)
	}
}

func TestCompleteOnlySundaysSinceTheLastCheck(t *testing.T) {
	r := newCompleteRig(t)
	r.sundays("2026-12-20")
	if err := os.MkdirAll(filepath.Dir(r.stateFile("x")), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(r.stateFile("brookfield-complete-checked"), []byte("2026-12-13\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, code := r.run(); code != 0 {
		t.Fatalf("the 13th was checked before; exit %d:\n%s", code, out)
	}
}

func TestCompleteRephilSkipped(t *testing.T) {
	r := newCompleteRig(t)
	r.rephil(rephilLine(1, "2026-12-10"), rephilLine(2, "2026-12-14"), rephilLine(5, "2026-12-17"))
	r.wantFinding(nil, "3", "4")
}

func TestCompleteRephilRepeated(t *testing.T) {
	r := newCompleteRig(t)
	two := strings.Replace(rephilLine(2, "2026-12-17"), "v2", "other", 1)
	r.rephil(rephilLine(1, "2026-12-10"), rephilLine(2, "2026-12-14"), two)
	r.wantFinding(nil, "repeated", "2")
}

func TestCompleteRephilOneEpisodeOnTwoLinesIsNotRepeated(t *testing.T) {
	r := newCompleteRig(t)
	// A Subsplash-only line (no url) beside the YouTube line of the same number.
	r.rephil(rephilLine(1, "2026-12-10"), `{"number":2,"title":"Morning RePhil #2","date":"2026-12-14","share":"https://x/y"}`,
		rephilLine(2, "2026-12-14"), rephilLine(3, "2026-12-17"))
	if out, code := r.run(); code != 0 {
		t.Fatalf("exit %d:\n%s", code, out)
	}
}

func TestCompleteRephilNumberedByCount(t *testing.T) {
	r := newCompleteRig(t)
	r.rephil(rephilLine(1, "2026-12-10"), rephilLine(2, "2026-12-14"),
		`{"number":3,"title":"Morning RePhil","date":"2026-12-17","url":"https://www.youtube.com/watch?v=v3"}`)
	r.wantFinding(nil, "by count", "3")
}

func TestCompleteRephilOutOfDateOrder(t *testing.T) {
	r := newCompleteRig(t)
	r.rephil(rephilLine(1, "2026-12-10"), rephilLine(2, "2026-12-17"), rephilLine(3, "2026-12-14"))
	r.wantFinding(nil, "date order")
}

func TestCompleteAListShrank(t *testing.T) {
	for _, list := range []string{"brookfield", "allennolan", "rephil"} {
		t.Run(list, func(t *testing.T) {
			r := newCompleteRig(t)
			if out, code := r.run(); code != 0 {
				t.Fatalf("baseline run exit %d:\n%s", code, out)
			}
			switch list {
			case "brookfield":
				r.sundays("2026-12-20", "2026-12-13", "2026-12-06")
				if out, code := r.run(); code != 0 { // grew: fine, the new baseline
					t.Fatalf("grew, exit %d:\n%s", code, out)
				}
				r.sundays("2026-12-20", "2026-12-13")
			case "allennolan":
				r.allen(2)
			case "rephil":
				r.rephil(rephilLine(1, "2026-12-10"), rephilLine(2, "2026-12-14"))
			}
			r.wantFinding(nil, "shrank", list)
			// It stays reported until the list is back: the baseline is not lowered.
			r.wantFinding(nil, "shrank", list)
		})
	}
}

func TestCompleteOneLinePerFinding(t *testing.T) {
	r := newCompleteRig(t)
	r.sundays("2026-12-14", "2026-12-21")
	r.rephil(rephilLine(1, "2026-12-10"), rephilLine(2, "2026-12-14"), rephilLine(4, "2026-12-17"))
	out, code := r.run()
	if code == 0 {
		t.Fatalf("exit 0:\n%s", out)
	}
	if fs := findings(out); len(fs) < 3 {
		t.Errorf("want a line each for the two missing Sundays and the skipped number, got %d:\n%s", len(fs), out)
	}
}

func TestCompleteUnits(t *testing.T) {
	root := repoRoot(t)
	read := func(name string) string {
		b, err := os.ReadFile(filepath.Join(root, "deploy/laptop", name))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	svc := read("sermon-index-brookfield-complete.service")
	for _, l := range []string{"Description=", "OnFailure=mw-unit-failed@%n.service", "Type=oneshot",
		"ExecStart=/bin/sh %h/sermon-index/scripts/check-brookfield-complete.sh", "TimeoutStartSec="} {
		if !strings.Contains(svc, l) {
			t.Errorf("the service lacks %q", l)
		}
	}
	tm := read("sermon-index-brookfield-complete.timer")
	for _, l := range []string{"Description=", "OnCalendar=*-*-* 19:00:00 UTC", "Persistent=true", "WantedBy=timers.target"} {
		if !strings.Contains(tm, l) {
			t.Errorf("the timer lacks %q", l)
		}
	}
	if strings.Contains(tm, "Unit=") {
		t.Error("the timer names a Unit=")
	}
}

func TestInstallEnablesTheCompleteTimerAndUninstallRemovesIt(t *testing.T) {
	r := newRig(t)
	r.install()
	for _, u := range []string{"sermon-index-brookfield-complete.service", "sermon-index-brookfield-complete.timer"} {
		want, err := os.ReadFile(filepath.Join(r.root, "deploy/laptop", u))
		if err != nil {
			t.Fatal(err)
		}
		if got := r.read(".config/systemd/user/" + u); got != string(want) {
			t.Errorf("installed %s differs from deploy/laptop/%s", u, u)
		}
	}
	if !strings.Contains(r.calls(), "systemctl --user enable --now sermon-index-brookfield-complete.timer") {
		t.Errorf("the timer was not enabled and started:\n%s", r.calls())
	}
	if strings.Contains(r.calls(), "enable --now sermon-index-brookfield-complete.service") {
		t.Error("the service was enabled")
	}
	r.clearCalls()
	if out, code := r.run("scripts/uninstall-laptop.sh"); code != 0 {
		t.Fatalf("uninstall exited %d:\n%s", code, out)
	}
	for _, u := range []string{"sermon-index-brookfield-complete.service", "sermon-index-brookfield-complete.timer"} {
		if _, err := os.Stat(r.path(".config/systemd/user/" + u)); !os.IsNotExist(err) {
			t.Errorf("%s is still there", u)
		}
	}
	if !strings.Contains(r.calls(), "systemctl --user disable --now sermon-index-brookfield-complete.timer") {
		t.Errorf("uninstall did not disable the timer:\n%s", r.calls())
	}
}

// The OnFailure= mail carries only the last 20 lines of the journal, and each
// FOUND line is printed as it is found with a count after them all, so with
// more than 19 findings the first fell out of the mail. The last line says the
// first finding again.
func TestBrookfieldCompleteLastLineNamesTheFirstFinding(t *testing.T) {
	r := newCompleteRig(t)
	r.sundays("2026-06-01")
	if err := os.MkdirAll(filepath.Dir(r.stateFile("x")), 0o755); err != nil {
		t.Fatal(err)
	}
	// 25 Sundays, 2026-07-05 to 2026-12-20, with no row each.
	if err := os.WriteFile(r.stateFile("brookfield-complete-checked"), []byte("2026-06-28\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out, code := r.run()
	if code == 0 {
		t.Fatalf("exit 0:\n%s", out)
	}
	if fs := findings(out); len(fs) != 25 {
		t.Fatalf("want 25 findings, got %d:\n%s", len(fs), out)
	}
	ls := strings.Split(strings.TrimRight(out, "\n"), "\n")
	last := ls[len(ls)-1]
	if !strings.Contains(last, "25 finding") || !strings.Contains(last, "2026-07-05") {
		t.Errorf("the last line does not name the count and the first finding (Sunday 2026-07-05): %q", last)
	}
}
