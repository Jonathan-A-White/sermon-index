package main

import (
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// An episode whose title prints no number is the next after the highest
// number printed by the episodes published before it, not its place in the
// list (the live list served 171 for the newest, when the series was at 481).
func TestBuildNumbersAnUnnumberedEpisodeAfterTheHighestBefore(t *testing.T) {
	res := Build([]Item{
		// Newest first, as the playlist gives them.
		{VideoID: "newNoNumber1", Title: "Morning RePhil", Published: "2026-11-23T13:00:00Z"},
		{VideoID: "rephil480aaa", Title: "Morning RePhil #480", Published: "2026-11-21T03:37:00Z"},
		{VideoID: "rephil479aaa", Title: "Morning RePhil #479", Published: "2026-11-13T12:00:00Z"},
		{VideoID: "oldNoNumber1", Title: "Morning RePhil", Published: "2023-01-05T12:00:00Z"},
	})
	got := map[string]int{}
	for _, r := range res.Rephil {
		got[r.URL[len(watchURL):]] = r.Number
	}
	if got["newNoNumber1"] != 481 {
		t.Errorf("the unnumbered episode after #480 is %d, want 481", got["newNoNumber1"])
	}
	if got["oldNoNumber1"] != 1 {
		t.Errorf("the unnumbered episode before every numbered one is %d, want its place, 1", got["oldNoNumber1"])
	}
	if got["rephil480aaa"] != 480 || got["rephil479aaa"] != 479 {
		t.Errorf("numbers a title prints changed: %v", got)
	}
	if len(res.Unnumbered) != 2 {
		t.Errorf("unnumbered %v", res.Unnumbered)
	}
}

// Two unnumbered episodes in a row count on from the first.
func TestBuildNumbersTwoUnnumberedEpisodesInARow(t *testing.T) {
	res := Build([]Item{
		{VideoID: "bbbbbbbbbbb", Title: "Morning RePhil", Published: "2026-11-24T12:00:00Z"},
		{VideoID: "aaaaaaaaaaa", Title: "Morning RePhil", Published: "2026-11-23T12:00:00Z"},
		{VideoID: "rephil480aaa", Title: "Morning RePhil #480", Published: "2026-11-21T12:00:00Z"},
	})
	if n := res.Rephil[1].Number; n != 481 {
		t.Errorf("first unnumbered %d, want 481", n)
	}
	if n := res.Rephil[2].Number; n != 482 {
		t.Errorf("second unnumbered %d, want 482", n)
	}
}

// YouTube gives the publish instant in UTC; the church is in Connecticut. An
// episode published 2026-11-21T03:37Z went up on the evening of the 20th.
func TestBuildDatesAnEpisodeByTheChurchsDay(t *testing.T) {
	res := Build([]Item{
		{VideoID: "rephil480aaa", Title: "Morning RePhil #480", Published: "2026-11-21T03:37:00Z"},
		{VideoID: "rephilSummer1", Title: "Morning RePhil #300", Published: "2025-07-01T02:30:00Z"},
	})
	byNum := map[int]string{}
	for _, r := range res.Rephil {
		byNum[r.Number] = r.Date
	}
	if byNum[480] != "2026-11-20" {
		t.Errorf("#480 dated %q, want 2026-11-20", byNum[480])
	}
	if byNum[300] != "2025-06-30" {
		t.Errorf("#300 dated %q, want 2025-06-30 (daylight time)", byNum[300])
	}
}

// The 2026-12-01 refresh (de57e63): MznqGO5oI2U's date moved from 11-22 to
// 11-30, so the unnumbered 11-26 video, numbered 482 after it, was numbered
// 481 and two videos shared #481. A number once given to a video stays, and a
// number a title prints is never given to another.
func TestBuildKeepsANumberAndNeverGivesTwoVideosOne(t *testing.T) {
	run1 := []Item{
		{VideoID: "vZfcRe7Qz6c", Title: "Morning RePhil", Published: "2026-11-26T13:00:00Z"},
		{VideoID: "MznqGO5oI2U", Title: "Morning RePhil #481", Published: "2026-11-22T13:00:00Z"},
		{VideoID: "a1x_g9kP71M", Title: "Morning RePhil #480", Published: "2026-11-20T13:00:00Z"},
	}
	first := BuildWith(run1, nil, nil)
	known := map[string]int{}
	for _, r := range first.Rephil {
		known[r.URL[len(watchURL):]] = r.Number
	}
	if known["vZfcRe7Qz6c"] != 482 || known["MznqGO5oI2U"] != 481 {
		t.Fatalf("first run numbers %v", known)
	}
	// Second run: YouTube now says MznqGO5oI2U was published on the 30th.
	run2 := []Item{
		{VideoID: "MznqGO5oI2U", Title: "Morning RePhil #481", Published: "2026-11-30T13:00:00Z"},
		{VideoID: "vZfcRe7Qz6c", Title: "Morning RePhil", Published: "2026-11-26T13:00:00Z"},
		{VideoID: "a1x_g9kP71M", Title: "Morning RePhil #480", Published: "2026-11-20T13:00:00Z"},
	}
	second := BuildWith(run2, known, nil)
	seen := map[int]string{}
	for _, r := range second.Rephil {
		id := r.URL[len(watchURL):]
		if other, dup := seen[r.Number]; dup {
			t.Errorf("%s and %s share #%d", other, id, r.Number)
		}
		seen[r.Number] = id
		if known[id] != r.Number {
			t.Errorf("%s was #%d, now #%d", id, known[id], r.Number)
		}
	}
	if len(second.RepeatedNumbers) != 0 {
		t.Errorf("repeated numbers %v", second.RepeatedNumbers)
	}
	// Without the earlier run's numbers (the file as de57e63 left it, the
	// unnumbered video held as 481) the clash is still undone.
	healed := BuildWith(run2, map[string]int{"vZfcRe7Qz6c": 481, "MznqGO5oI2U": 481}, nil)
	byID := map[string]int{}
	for _, r := range healed.Rephil {
		byID[r.URL[len(watchURL):]] = r.Number
	}
	if byID["MznqGO5oI2U"] != 481 || byID["vZfcRe7Qz6c"] != 482 {
		t.Errorf("healed numbers %v, want the title's 481 kept and the other 482", byID)
	}
}

// MznqGO5oI2U's case: an episode's date is the title's own if it has one,
// else the day it went live (liveStreamingDetails.actualStartTime), else the
// day it was published.
func TestBuildDatesAnEpisodeByTitleThenGoingLiveThenPublishing(t *testing.T) {
	res := Build([]Item{
		// Published (made public) on the 30th, but it went live on the 22nd.
		{VideoID: "MznqGO5oI2U", Title: "Morning RePhil #481", Published: "2026-11-30T13:00:00Z", Started: "2026-11-22T14:00:00Z"},
		{VideoID: "titleDate001", Title: "Morning RePhil #479 - November 13, 2026", Published: "2026-11-14T13:00:00Z", Started: "2026-11-14T12:00:00Z"},
		{VideoID: "noStart00001", Title: "Morning RePhil #478", Published: "2026-11-10T13:00:00Z"},
	})
	by := map[string]string{}
	for _, r := range res.Rephil {
		by[r.URL[len(watchURL):]] = r.Date
	}
	if by["MznqGO5oI2U"] != "2026-11-22" {
		t.Errorf("MznqGO5oI2U dated %q, want 2026-11-22 (went live)", by["MznqGO5oI2U"])
	}
	if by["titleDate001"] != "2026-11-13" {
		t.Errorf("titled date: %q, want 2026-11-13", by["titleDate001"])
	}
	if by["noStart00001"] != "2026-11-10" {
		t.Errorf("no start: %q, want 2026-11-10", by["noStart00001"])
	}
}

// A run keeps the number Subsplash gave an unnumbered video (the line holds a
// share link; here 999, not the 478 its place would give), dates the episodes by the day they
// went live, asks videos.list for the live details of every video (an
// upcoming stream is left out, a sermon's as well as an episode), and
// writes the report with the rows that have no preacher, as the hourly merge
// does (de57e63 lost 123 lines of it).
func TestRunKeepsNumbersAndReportsLikeTheHourlyMerge(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "sources", "brookfield-first")
	rephil := filepath.Join(dir, "data", "morning-rephil.jsonl")
	report := filepath.Join(out, "REPORT.md")
	if err := os.MkdirAll(filepath.Dir(rephil), 0o755); err != nil {
		t.Fatal(err)
	}
	old := `{"number":999,"title":"Morning RePhil","date":"2026-11-01","url":"https://www.youtube.com/watch?v=repHilNoNo1","share":"https://brookfieldfirst.subspla.sh/abc1234"}` + "\n"
	if err := os.WriteFile(rephil, []byte(old), 0o644); err != nil {
		t.Fatal(err)
	}
	var reqs []*http.Request
	srv := fakeAPI(t, &reqs)
	c := &Client{Base: srv.URL, Key: testKey, HTTP: srv.Client(), Gap: time.Nanosecond}
	list := filepath.Join(out, "passages.tsv")
	if err := os.MkdirAll(out, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(list, []byte("series\tdate\ttitle\tspeaker\tpassage\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := run(context.Background(), c, "@BrookfieldFirst", out, rephil, report, list, io.Discard); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(rephil)
	if !strings.Contains(string(b), `"number":999,"title":"Morning RePhil","date":"2026-11-08","url":"https://www.youtube.com/watch?v=repHilNoNo1","share"`) {
		t.Errorf("the unnumbered video lost its number or kept a stale date:\n%s", b)
	}
	for _, r := range reqs {
		// The live-details call (part=liveStreamingDetails) asks about every
		// video; the call about a doubted video (part=status) is another (see
		// doubts.go).
		if r.URL.Path != "/youtube/v3/videos" || r.URL.Query().Get("part") != "liveStreamingDetails" {
			continue
		}
		ids := r.URL.Query().Get("id")
		if !strings.Contains(ids, "badRef000001") || !strings.Contains(ids, "repHil477A1") {
			t.Errorf("videos.list asked for %q", ids)
		}
	}
	rep, _ := os.ReadFile(report)
	if !strings.Contains(string(rep), "- Rows with a preacher:") {
		t.Errorf("REPORT.md lacks the rows-with-a-preacher list:\n%s", rep)
	}
}

// The 2026-12-21 file: three episodes with no number in the title were given
// 486, 487 and 485 (an earlier run's counted numbers, kept though a date
// moved), with 482 to 484 missing. A counted number is not kept: they are
// numbered again in date order after #481.
func TestRunRecountsCountedNumbersInDateOrder(t *testing.T) {
	items := []Item{
		{VideoID: "a246pqcjWhM", Title: "Morning RePhil", Published: "2026-12-21T13:00:00Z"},
		{VideoID: "lqeqmwixWss", Title: "Morning RePhil", Published: "2026-12-20T13:00:00Z"},
		{VideoID: "vz5jGes6Xcc", Title: "Morning RePhil", Published: "2026-12-17T13:00:00Z"},
		{VideoID: "MznqGO5oI2U", Title: "Morning RePhil #481", Published: "2026-11-30T13:00:00Z"},
	}
	// The file as the 12-21 refresh left it: no share, so no Subsplash number.
	kept := []RephilRow{
		{Number: 481, Title: "Morning RePhil #481", Date: "2026-11-30", URL: watchURL + "MznqGO5oI2U"},
		{Number: 486, Title: "Morning RePhil", Date: "2026-12-17", URL: watchURL + "vz5jGes6Xcc"},
		{Number: 487, Title: "Morning RePhil", Date: "2026-12-20", URL: watchURL + "lqeqmwixWss"},
		{Number: 485, Title: "Morning RePhil", Date: "2026-12-21", URL: watchURL + "a246pqcjWhM"},
	}
	byVideo, byDay := SubsplashNumbers(kept)
	res := BuildWithSubsplash(items, byVideo, byDay, nil)
	got := map[string]int{}
	for _, r := range res.Rephil {
		got[r.URL[len(watchURL):]] = r.Number
	}
	if got["vz5jGes6Xcc"] != 482 || got["lqeqmwixWss"] != 483 || got["a246pqcjWhM"] != 484 {
		t.Errorf("counted numbers %v, want 482, 483, 484 in date order", got)
	}
	if len(res.Counted) != 3 {
		t.Errorf("counted %v, want the three", res.Counted)
	}
	if len(res.RepeatedNumbers) != 0 {
		t.Errorf("repeated %v", res.RepeatedNumbers)
	}
}

// An unnumbered episode whose day Subsplash's series page names (a line with
// a share and no url, written by subsplash-notes browse) takes that number,
// and the counted ones go on after it.
func TestBuildTakesSubsplashsNumberForAnUnnumberedEpisode(t *testing.T) {
	kept := []RephilRow{
		{Number: 482, Title: "Morning RePhil #482", Date: "2026-12-17", Share: "https://brookfieldfirst.subspla.sh/abc1234"},
		{Number: 481, Title: "Morning RePhil #481", Date: "2026-11-30", URL: watchURL + "MznqGO5oI2U"},
		// A video's own line with a share: Subsplash's number for it.
		{Number: 490, Title: "Morning RePhil", Date: "2026-12-21", URL: watchURL + "a246pqcjWhM", Share: "https://brookfieldfirst.subspla.sh/zzz9999"},
	}
	items := []Item{
		{VideoID: "vz5jGes6Xcc", Title: "Morning RePhil", Published: "2026-12-17T13:00:00Z"},
		{VideoID: "lqeqmwixWss", Title: "Morning RePhil", Published: "2026-12-20T13:00:00Z"},
		{VideoID: "a246pqcjWhM", Title: "Morning RePhil", Published: "2026-12-21T13:00:00Z"},
		{VideoID: "MznqGO5oI2U", Title: "Morning RePhil #481", Published: "2026-11-30T13:00:00Z"},
	}
	byVideo, byDay := SubsplashNumbers(kept)
	res := BuildWithSubsplash(items, byVideo, byDay, nil)
	got := map[string]int{}
	for _, r := range res.Rephil {
		got[r.URL[len(watchURL):]] = r.Number
	}
	if got["vz5jGes6Xcc"] != 482 || got["a246pqcjWhM"] != 490 || got["lqeqmwixWss"] != 483 {
		t.Errorf("numbers %v, want 482 (Subsplash's, by day), 483 counted, 490 (Subsplash's)", got)
	}
	if len(res.Counted) != 1 || res.Counted[0] != "lqeqmwixWss" {
		t.Errorf("counted %v, want only lqeqmwixWss", res.Counted)
	}
}

// The report marks the counted numbers and lists a gap.
func TestReportMarksCountedNumbersAndGaps(t *testing.T) {
	res := Build([]Item{
		{VideoID: "vz5jGes6Xcc", Title: "Morning RePhil", Published: "2026-12-17T13:00:00Z"},
		{VideoID: "MznqGO5oI2U", Title: "Morning RePhil #481", Published: "2026-11-30T13:00:00Z"},
		{VideoID: "far00000001", Title: "Morning RePhil #490", Published: "2026-12-30T13:00:00Z"},
	})
	md := res.Markdown()
	if !strings.Contains(md, "`vz5jGes6Xcc`: number 482, counted") {
		t.Errorf("the counted number is not marked:\n%s", md)
	}
	if !strings.Contains(md, "missing") || !strings.Contains(md, "483") {
		t.Errorf("the gap 483 to 489 is not listed:\n%s", md)
	}
}
