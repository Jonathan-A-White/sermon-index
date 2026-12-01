package main

import (
	"os"
	"path/filepath"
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
