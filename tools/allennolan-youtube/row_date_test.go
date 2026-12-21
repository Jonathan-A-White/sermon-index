package main

import (
	"os"
	"path/filepath"
	"testing"
)

func dateTestSeries(published ...string) []SeriesItems {
	titles := []string{"Abraham (Genesis 12:1-3)", "Isaac (Genesis 22:1-3)"}
	ids := []string{"dateAAAAA01", "dateAAAAA02"}
	var items []Item
	for i, p := range published {
		items = append(items, Item{VideoID: ids[i], Title: titles[i], Published: p})
	}
	return []SeriesItems{{Series: Series{Playlist: Playlist{ID: "PLgen", Title: "Book of Genesis Bible Study"}, Book: "Gen"}, Items: items}}
}

func rowDates(res *Result) map[string]string {
	by := map[string]string{}
	for _, r := range res.Rows {
		if r.Date != nil {
			by[r.ID] = *r.Date
		}
	}
	return by
}

// A video's publishedAt moves when it is made public later (as
// MznqGO5oI2U's did, 11-22 to 11-30): the date the file already holds for
// its id is kept, and a video the file does not hold is dated by its
// publishedAt.
func TestBuildKeepsTheDateTheFileHolds(t *testing.T) {
	l := &Listing{Channel: Channel{ID: testChannel}}
	first := Build(l, dateTestSeries("2026-11-22T14:00:00Z", "2026-11-23T14:00:00Z"))
	got := rowDates(first)
	if got["dateAAAAA01"] != "2026-11-22" || got["dateAAAAA02"] != "2026-11-23" {
		t.Fatalf("first run dates %v", got)
	}
	// Second run: the first video was made public again on the 30th.
	second := BuildWith(l, dateTestSeries("2026-11-30T14:00:00Z", "2026-11-23T14:00:00Z"), map[string]string{"dateAAAAA01": got["dateAAAAA01"]})
	got2 := rowDates(second)
	if got2["dateAAAAA01"] != "2026-11-22" {
		t.Errorf("a stored date moved with publishedAt: %q, want 2026-11-22", got2["dateAAAAA01"])
	}
	if got2["dateAAAAA02"] != "2026-11-23" {
		t.Errorf("a new video: %q, want its publishedAt's day 2026-11-23", got2["dateAAAAA02"])
	}
	if second.First != "2026-11-22" || second.Last != "2026-11-23" {
		t.Errorf("First/Last %q %q, want the kept dates", second.First, second.Last)
	}
	if len(second.Rows) != 2 || second.Rows[0].ID != "dateAAAAA01" {
		t.Errorf("rows not in date order: %v", second.Rows)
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

// This channel's videos are Bible studies on every day of the week (in
// sources/allennolan/rows.jsonl 70 of 134 are Wednesday, 12 Sunday, 6
// Monday), not Sunday services as Brookfield's are, so a Monday upload is
// dated that Monday: brookfield-youtube's sundayBeforeMonday does not apply.
func TestBuildKeepsAMondayUploadOnItsMonday(t *testing.T) {
	l := &Listing{Channel: Channel{ID: testChannel}}
	// 2026-11-23 is a Monday.
	got := rowDates(Build(l, dateTestSeries("2026-11-23T14:00:00Z")))
	if got["dateAAAAA01"] != "2026-11-23" {
		t.Errorf("a Monday upload dated %q, want its own day 2026-11-23", got["dateAAAAA01"])
	}
}
