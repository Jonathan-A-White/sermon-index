package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func sermonDates(res *Result) map[string]string {
	by := map[string]string{}
	for _, r := range res.Rows {
		if r.Date != nil {
			by[r.ID] = *r.Date
		}
	}
	return by
}

// A video's publishedAt moves when it is made public later: the date the
// file already holds for a sermon's id is kept, and a sermon the file does
// not hold is dated by its publishedAt. A date the title prints still wins.
func TestBuildWithKeepsTheDateTheFileHolds(t *testing.T) {
	run1 := []Item{
		{VideoID: "sermonAAAA1", Title: "Sunday Service", Published: "2026-11-22T14:00:00Z"},
		{VideoID: "sermonAAAA3", Title: "Service - November 8, 2026", Published: "2026-11-09T14:00:00Z"},
	}
	first := sermonDates(BuildWith(run1, nil, nil))
	if first["sermonAAAA1"] != "2026-11-22" {
		t.Fatalf("first run %v", first)
	}
	run2 := []Item{
		{VideoID: "sermonAAAA1", Title: "Sunday Service", Published: "2026-11-30T14:00:00Z"},
		{VideoID: "sermonAAAA2", Title: "Another Sunday", Published: "2026-11-29T14:00:00Z"},
		{VideoID: "sermonAAAA3", Title: "Service - November 8, 2026", Published: "2026-11-30T14:00:00Z"},
	}
	res := BuildWith(run2, nil, map[string]string{"sermonAAAA1": "2026-11-22", "sermonAAAA3": "2026-11-01"})
	got := sermonDates(res)
	if got["sermonAAAA1"] != "2026-11-22" {
		t.Errorf("a stored date moved with publishedAt: %q, want 2026-11-22", got["sermonAAAA1"])
	}
	if got["sermonAAAA2"] != "2026-11-29" {
		t.Errorf("a new sermon: %q, want its publishedAt's day 2026-11-29", got["sermonAAAA2"])
	}
	if got["sermonAAAA3"] != "2026-11-08" {
		t.Errorf("the title's date: %q, want 2026-11-08", got["sermonAAAA3"])
	}
	if res.First != "2026-11-08" || res.Last != "2026-11-29" {
		t.Errorf("First/Last %q %q", res.First, res.Last)
	}
}

func TestReadRowDatesReadsTheDateOfEachId(t *testing.T) {
	p := filepath.Join(t.TempDir(), "rows.jsonl")
	if d, err := ReadRowDates(p); err != nil || len(d) != 0 {
		t.Fatalf("a missing file: %v %v", d, err)
	}
	body := `{"id":"a1","date":"2026-11-22","title":"x"}` + "\n" + `{"id":"a2","title":"no date"}` + "\n"
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	d, err := ReadRowDates(p)
	if err != nil {
		t.Fatal(err)
	}
	if len(d) != 1 || d["a1"] != "2026-11-22" {
		t.Errorf("dates %v", d)
	}
}

// A Sunday service uploaded on Monday (New York) is dated the Sunday: a
// sermon row with no printed date and a Monday date, published now or kept
// from an earlier run, takes the Sunday before. A date the title prints
// stays, a RePhil episode is not moved, and other weekdays are untouched.
func TestBuildWithDatesAMondayUploadTheSundayBefore(t *testing.T) {
	items := []Item{
		// Monday 2026-11-16 09:00 New York
		{VideoID: "monday00001", Title: "Why the Mission Cannot Wait | Revelation 5:9-10 | Pastor Phil Morgan", Published: "2026-11-16T14:00:00Z"},
		// 2026-11-17 02:00Z is Monday evening 21:00 in New York
		{VideoID: "monday00002", Title: "Another Sermon", Published: "2026-11-17T02:00:00Z"},
		// 2026-11-16 03:00Z is Sunday evening in New York: already a Sunday
		{VideoID: "sunday00001", Title: "Sunday Evening Upload", Published: "2026-11-16T03:00:00Z"},
		// a Monday kept from an earlier run
		{VideoID: "monday00003", Title: "The Hidden Star", Published: "2026-11-30T15:00:00Z"},
		// a Tuesday upload is not moved
		{VideoID: "tuesday0001", Title: "Midweek", Published: "2026-11-17T15:00:00Z"},
		// a Monday upload whose title prints its date keeps that date
		{VideoID: "printed0001", Title: "Service - November 8, 2026", Published: "2026-11-09T14:00:00Z"},
	}
	stored := map[string]string{"monday00003": "2026-11-30"}
	res := BuildWith(items, nil, stored)
	got := sermonDates(res)
	want := map[string]string{
		"monday00001": "2026-11-15",
		"monday00002": "2026-11-15",
		"sunday00001": "2026-11-15",
		"monday00003": "2026-11-29",
		"tuesday0001": "2026-11-17",
		"printed0001": "2026-11-08",
	}
	for id, w := range want {
		if got[id] != w {
			t.Errorf("%s dated %q, want %q", id, got[id], w)
		}
	}
	if res.MondayDates != 3 {
		t.Errorf("MondayDates %d, want 3", res.MondayDates)
	}
}

// The Sundays of the newest sermon's year that no sermon row is dated are
// listed, so REPORT.md says which services have no video.
func TestSundaysWithNoRowListsTheGaps(t *testing.T) {
	items := []Item{
		{VideoID: "a0000000001", Title: "One", Published: "2026-01-04T16:00:00Z"},
		{VideoID: "a0000000002", Title: "Three", Published: "2026-01-18T16:00:00Z"},
		{VideoID: "a0000000003", Title: "Four", Published: "2026-01-26T14:00:00Z"}, // Monday: the 25th
		{VideoID: "a0000000004", Title: "Last year", Published: "2025-12-14T16:00:00Z"},
	}
	res := BuildWith(items, nil, nil)
	got := strings.Join(res.NoVideoSundays, ",")
	if got != "2026-01-11" {
		t.Errorf("NoVideoSundays %q, want 2026-01-11", got)
	}
	if md := res.Markdown(); !strings.Contains(md, "2026-01-11") {
		t.Errorf("REPORT.md does not name the Sunday with no video:\n%s", md)
	}
}
