package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Jonathan-A-White/sermon-index/internal/sources"
)

func loadFixtureList(t *testing.T) *List {
	t.Helper()
	l, err := ReadList(filepath.Join("testdata", "series.tsv"))
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func TestReadListKeepsEntriesAndUnsureLines(t *testing.T) {
	l := loadFixtureList(t)
	if len(l.Entries) != 8 {
		t.Fatalf("%d entries, want 8", len(l.Entries))
	}
	e := l.Entries[0]
	if e.Date != "2026-11-01" || e.Title != "Gleaning in the Fields" || e.Speaker != "Ann Example" || e.Passage != "Ruth 1:22-2:3" || e.Series != "Ruth: A Made-Up Series" {
		t.Errorf("first entry %+v", e)
	}
	if len(l.Unsure) != 1 || !strings.Contains(l.Unsure[0], "Maybe Sermon") || strings.HasPrefix(l.Unsure[0], "#") {
		t.Errorf("unsure %q", l.Unsure)
	}
}

func TestReadListRefusesABadTable(t *testing.T) {
	dir := t.TempDir()
	write := func(body string) string {
		p := filepath.Join(dir, "t.tsv")
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	if _, err := ReadList(write("series\tdate\ttitle\n")); err == nil {
		t.Error("a table without the speaker and passage columns was read")
	}
	if _, err := ReadList(write("series\tdate\ttitle\tspeaker\tpassage\nS\t2026-01-04\tT\tSp\n")); err == nil {
		t.Error("a short line was read")
	}
	if _, err := ReadList(write("series\tdate\ttitle\tspeaker\tpassage\nS\tJan 4\tT\tSp\tRuth 1:1\n")); err == nil {
		t.Error("a date that is not YYYY-MM-DD was read")
	}
	if _, err := ReadList(filepath.Join(dir, "missing.tsv")); err == nil {
		t.Error("a missing file was read")
	}
}

func rowsForMerge() []sources.Row {
	mk := func(id, date, title string) sources.Row {
		return sources.Row{ID: id, Title: title, URL: watchURL + id, Kind: ptr("link"), Date: ptr(date)}
	}
	rows := []sources.Row{
		mk("vidA", "2026-11-01", "Online Service | November 1, 2026"),
		mk("vidB", "2020-08-23", "Online Service | August 23, 2020"),
		mk("vidC", "2020-07-12", "Online Service | July 12, 2020"),
		mk("vidD", "2026-09-15", "Online Service | September 15, 2026"),
		mk("vidE", "2022-03-03", "Online Service | March 3, 2022"),
		mk("vidF", "2021-02-01", "Online Service | February 1, 2021"),
		mk("vidG", "2020-01-05", "Online Service | January 5, 2020"),
	}
	// a stale YouTube-derived preacher and passage, which the list overrides
	rows[1].Preacher = ptr("Somebody Else")
	rows[1].Ref = ptr("Gen.1.1")
	rows[1].Notes = ptr("Preacher named in the video's description.")
	return rows
}

func TestMergeSetsTitlePreacherAndPassageByDate(t *testing.T) {
	rows := rowsForMerge()
	m := MergeList(rows, loadFixtureList(t))

	a := rowByID(rows, "vidA")
	if a.Title != "Gleaning in the Fields" || str(a.Preacher) != "Ann Example" {
		t.Errorf("row A: title %q preacher %q", a.Title, str(a.Preacher))
	}
	// A range over a chapter break is a valid OSIS range.
	if str(a.Ref) != "Ruth.1.22-Ruth.2.3" {
		t.Errorf("row A ref %q", str(a.Ref))
	}
	if a.URL != watchURL+"vidA" || str(a.Date) != "2026-11-01" || str(a.Kind) != "link" || a.ID != "vidA" {
		t.Errorf("row A lost its link, id, date or kind: %+v", a)
	}
	if !strings.Contains(str(a.Notes), "Ruth: A Made-Up Series") {
		t.Errorf("notes %q do not name the series", str(a.Notes))
	}

	b := rowByID(rows, "vidB")
	if b.Title != "The Second Reaper" || str(b.Preacher) != "Ben Sample" || str(b.Ref) != "Ruth.2.4-Ruth.2.9" {
		t.Errorf("row B %+v", b)
	}
	if strings.Contains(str(b.Notes), "description") {
		t.Errorf("row B keeps a note about the old source: %q", str(b.Notes))
	}
	if m.Merged != 2 {
		t.Errorf("merged %d, want 2", m.Merged)
	}
	rows2 := rowsForMerge()
	// untouched rows are unchanged
	for _, id := range []string{"vidC", "vidD", "vidE", "vidF", "vidG"} {
		got, want := rowByID(rows, id), rowByID(rows2, id)
		if got.Title != want.Title || got.Ref != nil || got.Preacher != nil || got.Notes != nil {
			t.Errorf("row %s changed: %+v", id, got)
		}
	}
}

func TestMergeReportsWhatItDidNotMatch(t *testing.T) {
	rows := rowsForMerge()
	// two rows on one date: reported, both left alone
	rows = append(rows, sources.Row{ID: "vidA2", Title: "Second video that Sunday", URL: watchURL + "vidA2", Date: ptr("2026-11-01")})
	m := MergeList(rows, loadFixtureList(t))

	if a := rowByID(rows, "vidA"); a.Title == "Gleaning in the Fields" || a.Ref != nil {
		t.Errorf("a date with two rows was merged: %+v", a)
	}
	if m.Merged != 1 {
		t.Errorf("merged %d, want only the 2020-08-23 entry", m.Merged)
	}
	why := map[string]string{}
	for _, p := range m.Problems {
		why[p.Entry.Date+"|"+p.Entry.Title] = p.Why
	}
	cases := []struct{ key, want string }{
		{"2026-11-01|Gleaning in the Fields", "2 rows"},
		{"2020-07-12|A Bad Chapter", "passage"},     // refused
		{"2019-01-06|Nobody Posted This", "no row"}, // none on the date
		{"2026-09-15|Twice On One Day", "entries"},
		{"2026-09-15|The Other One", "entries"},
		{"2022-03-03|Not A Passage", "passage"}, // not a passage at all
		{"2021-02-01|Too Wide", "chapters"},     // a series, not a text
	}
	for _, c := range cases {
		if w, ok := why[c.key]; !ok || !strings.Contains(w, c.want) {
			t.Errorf("%s: reported %q (found %v), want a reason with %q", c.key, w, ok, c.want)
		}
	}
	if len(m.Problems) != 7 {
		t.Errorf("%d problems: %+v", len(m.Problems), m.Problems)
	}
	// the refused row keeps its title and gets no passage
	if c := rowByID(rows, "vidC"); c.Title != "Online Service | July 12, 2020" || c.Ref != nil {
		t.Errorf("a refused passage changed the row: %+v", c)
	}
}

func TestRunKeepsTheMergedFieldsOnARerun(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "sources", "brookfield-first")
	rephil := filepath.Join(dir, "data", "morning-rephil.jsonl")
	report := filepath.Join(out, "REPORT.md")
	list := filepath.Join("testdata", "series.tsv")

	var first []byte
	for i := 0; i < 2; i++ {
		if _, err := runFixtureWith(t, out, rephil, report, list); err != nil {
			t.Fatal(err)
		}
		b, err := os.ReadFile(filepath.Join(out, "rows.jsonl"))
		if err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			first = b
		} else if !bytes.Equal(first, b) {
			t.Error("the second run wrote other bytes")
		}
	}
	s := string(first)
	for _, w := range []string{`"title":"Gleaning in the Fields"`, `"ref":"Ruth.1.22-Ruth.2.3"`, `"preacher":"Ann Example"`, `"url":"https://www.youtube.com/watch?v=onlSvc0001A"`} {
		if !strings.Contains(s, w) {
			t.Errorf("rows.jsonl lacks %s", w)
		}
	}
	faults, warnings := sources.CheckReport(out)
	if len(faults) != 0 || len(warnings) != 0 {
		t.Errorf("check: faults %v warnings %v", faults, warnings)
	}

	rep, _ := os.ReadFile(report)
	for _, w := range []string{"Merged into a row: 2", "Nobody Posted This", "Twice On One Day", "Maybe Sermon", "Unsure", "Ruth 99:1-3"} {
		if !strings.Contains(string(rep), w) {
			t.Errorf("REPORT.md lacks %q\n%s", w, rep)
		}
	}
	toml, _ := os.ReadFile(filepath.Join(out, "source.toml"))
	if !strings.Contains(string(toml), "passages.tsv") {
		t.Error("source.toml does not say where the church's list comes from")
	}

	// With no list a run is the YouTube list alone.
	out2 := filepath.Join(dir, "plain")
	if _, err := runFixtureWith(t, out2, filepath.Join(dir, "r2.jsonl"), filepath.Join(out2, "REPORT.md"), ""); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(out2, "rows.jsonl"))
	if strings.Contains(string(b), "Gleaning") {
		t.Error("merged without a list")
	}
}

// --- entries from the Governor's messages (a row column) ---

func writeTSV(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "passages.tsv")
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

const listHeader6 = "series\tdate\ttitle\tspeaker\tpassage\trow\n"

func TestReadListTakesAnOptionalRowColumn(t *testing.T) {
	l, err := ReadList(writeTSV(t, listHeader6+"Easter\t2026-04-05\tThe Running Man\tPhil Morgan\tLuke 24:33-46\tvidB\nS\t2026-01-04\tT\tSp\tRuth 1:1\n"))
	if err != nil {
		t.Fatal(err)
	}
	if len(l.Entries) != 2 || l.Entries[0].Row != "vidB" || l.Entries[1].Row != "" {
		t.Errorf("%+v", l.Entries)
	}
	// The five-column list of before is still read.
	if _, err := ReadList(writeTSV(t, "series\tdate\ttitle\tspeaker\tpassage\nS\t2026-01-04\tT\tSp\tRuth 1:1\n")); err != nil {
		t.Errorf("five-column list: %v", err)
	}
	// A sixth column that is not 'row' is refused.
	if _, err := ReadList(writeTSV(t, "series\tdate\ttitle\tspeaker\tpassage\tid\n")); err == nil {
		t.Error("a sixth column named id was read")
	}
}

func TestMergeLandsAMessageEntryOnItsRowAndTheDayAfter(t *testing.T) {
	rows := rowsForMerge() // vidA is dated 2026-11-01
	l, err := ReadList(writeTSV(t, listHeader6+"Easter\t2026-10-31\tThe Running Man\tPhil Morgan\tLuke 24:33-46\tvidA\n"))
	if err != nil {
		t.Fatal(err)
	}
	m := MergeList(rows, l)
	a := rowByID(rows, "vidA")
	if m.Merged != 1 || m.FromMessages != 1 || len(m.Problems) != 0 {
		t.Fatalf("%+v", m)
	}
	if a.Title != "The Running Man" || str(a.Preacher) != "Phil Morgan" || str(a.Ref) != "Luke.24.33-Luke.24.46" {
		t.Errorf("row A %+v", a)
	}
	if !strings.Contains(str(a.Notes), "message") || !strings.Contains(str(a.Notes), "Easter") {
		t.Errorf("notes %q", str(a.Notes))
	}
	if a.URL != watchURL+"vidA" || str(a.Date) != "2026-11-01" {
		t.Errorf("lost link or date: %+v", a)
	}
}

func TestMergeAMessageEntryWithNoPassageKeepsTheRowsRef(t *testing.T) {
	rows := rowsForMerge()
	rows[0].Ref = ptr("Gen.1.1")
	l, _ := ReadList(writeTSV(t, listHeader6+"\t2026-11-01\tRun the Race\t\t\tvidA\n"))
	m := MergeList(rows, l)
	a := rowByID(rows, "vidA")
	if m.Merged != 1 || a.Title != "Run the Race" || str(a.Ref) != "Gen.1.1" || a.Preacher != nil {
		t.Errorf("%+v %+v", m, a)
	}
}

func TestMergeAMessageEntryNamesAMissingRowAndTwoOnOneRow(t *testing.T) {
	rows := rowsForMerge()
	l, _ := ReadList(writeTSV(t, listHeader6+
		"\t2026-11-01\tOne\tA\tRuth 1:1\tnope\n"+
		"\t2026-11-01\tTwo\tA\tRuth 1:2\tvidA\n"+
		"\t2026-11-01\tThree\tA\tRuth 1:3\tvidA\n"))
	m := MergeList(rows, l)
	if m.Merged != 0 || len(m.Problems) != 3 {
		t.Errorf("%+v", m)
	}
}

func TestMergeRowsFileAppliesTheListWithoutTheAPIAndIsIdempotent(t *testing.T) {
	dir := t.TempDir()
	rowsPath := filepath.Join(dir, "rows.jsonl")
	line := func(id, date, extra string) string {
		return `{"id":"` + id + `","title":"Brookfield First - Online Service | ` + date + `","url":"https://www.youtube.com/watch?v=` + id + `","kind":"link","date":"` + date + `"` + extra + `}` + "\n"
	}
	os.WriteFile(rowsPath, []byte(line("vidA", "2026-04-06", `,"alt_url":"https://subsplash.com/u/brookfieldfirst/media/d/abc1234-x"`)+line("vidB", "2026-04-13", "")), 0o644)
	list := writeTSV(t, listHeader6+"Easter\t2026-04-05\tThe Running Man\tPhil Morgan\tLuke 24:33-46\tvidA\n")
	m, changed, err := MergeRowsFile(rowsPath, list)
	if err != nil {
		t.Fatal(err)
	}
	if changed != 1 || m.Merged != 1 {
		t.Fatalf("changed %d, %+v", changed, m)
	}
	b, _ := os.ReadFile(rowsPath)
	got := string(b)
	if !strings.Contains(got, `"title":"The Running Man"`) || !strings.Contains(got, `"ref":"Luke.24.33-Luke.24.46"`) || !strings.Contains(got, `"preacher":"Phil Morgan"`) {
		t.Errorf("rows.jsonl:\n%s", got)
	}
	if !strings.Contains(got, `"alt_url":"https://subsplash.com/u/brookfieldfirst/media/d/abc1234-x"`) || !strings.Contains(got, `"url":"https://www.youtube.com/watch?v=vidA"`) {
		t.Errorf("url or alt_url changed:\n%s", got)
	}
	if !strings.HasSuffix(got, line("vidB", "2026-04-13", "")) {
		t.Errorf("the other row changed:\n%s", got)
	}
	// A second run changes nothing.
	_, changed, err = MergeRowsFile(rowsPath, list)
	if err != nil || changed != 0 {
		t.Errorf("second run: changed %d err %v", changed, err)
	}
	if again, _ := os.ReadFile(rowsPath); string(again) != got {
		t.Error("the second run rewrote rows.jsonl")
	}
}

func TestRenewCountsKeepsTheNotesRight(t *testing.T) {
	r := &Result{Rows: nil, Handle: "@X", Merge: &Merge{Entries: 4, Merged: 3, FromMessages: 2}}
	toml := r.SourceTOML()
	if !strings.Contains(toml, "3 of them carry") || !strings.Contains(toml, "passage of 3 rows") || !strings.Contains(toml, "1 typed by hand") || !strings.Contains(toml, "2 from messages the Governor sent") {
		t.Errorf("source.toml:\n%s", toml)
	}
	md := r.Markdown()
	if !strings.Contains(md, "Of them from the Governor's messages: 2") {
		t.Errorf("report:\n%s", md)
	}
	// After the list grows, the patch brings both texts to the new counts.
	m2 := &Merge{Entries: 6, Merged: 5, FromMessages: 4, Problems: []Problem{{Entry: Entry{Date: "2020-01-01", Title: "X"}, Why: "no row"}}}
	if got := renewSourceTOML(toml, m2); !strings.Contains(got, "5 of them carry") || !strings.Contains(got, "passage of 5 rows") || !strings.Contains(got, "1 typed by hand") || !strings.Contains(got, "4 from messages") || strings.Contains(got, "3 of them") {
		t.Errorf("renewed source.toml:\n%s", got)
	}
	got := renewReport(md, m2)
	if !strings.Contains(got, "Entries in the list: 6") || !strings.Contains(got, "Merged into a row: 5") || !strings.Contains(got, "messages: 4") || !strings.Contains(got, "no row") {
		t.Errorf("renewed report:\n%s", got)
	}
	if !strings.Contains(got, "Unsure, left out") {
		t.Errorf("the unsure line was lost:\n%s", got)
	}
}

// A passages.tsv cell with an abbreviated book (a 'No notes' message prints
// "2 Cor. 10:1-6") is read by the shared book names (mw-qtu3zvz.59.13).
func TestListPassageReadsAnAbbreviatedBook(t *testing.T) {
	for cell, want := range map[string]string{
		"2 Cor. 10:1-6": "2Cor.10.1-2Cor.10.6",
		"Ex. 20:1-17":   "Exod.20.1-Exod.20.17",
		"Rev. 4:1":      "Rev.4.1",
		"Romans 8:14":   "Rom.8.14",
	} {
		if got, why := listPassage(cell); got != want || why != "" {
			t.Errorf("listPassage(%q) = %q, %q; want %q", cell, got, why, want)
		}
	}
}

// A passage cell of a Governor's message may name two passages ("Luke 24, John
// 5"; "Exodus 2:1-10, Hebrews 11:23") or a whole series ("Genesis 37-49"); the
// church's own screenshot list still takes exactly one text (mw-qtu3zvz.59.20).
func TestMessageEntryTakesATwoPassageCellAndAWidePassage(t *testing.T) {
	rows := rowsForMerge()
	l, err := ReadList(writeTSV(t, listHeader6+
		"\t2026-11-01\tHow to Read the Bible Like Jesus\tSam Morgan\tLuke 24, John 5\tvidA\n"+
		"\t2020-08-23\tHer Legacy of Faith\tPhil Morgan\tExodus 2:1-10, Hebrews 11:23\tvidB\n"+
		"The Life of Joseph\t2020-07-12\tI Am My Brother's Keeper\tJim Wiley\tGenesis 37-49\tvidC\n"+
		"\t2026-09-15\tNot A Passage\tJim Wiley\tLuke 24, the empty tomb\tvidD\n"+
		"\t2022-03-03\tBad Book\tJim Wiley\tLuke 24, Romans 99:1\tvidE\n"))
	if err != nil {
		t.Fatal(err)
	}
	m := MergeList(rows, l)
	if m.Merged != 3 || m.FromMessages != 3 || len(m.Problems) != 2 {
		t.Fatalf("merged %d from messages %d, problems %+v", m.Merged, m.FromMessages, m.Problems)
	}

	a := rowByID(rows, "vidA")
	if a.Title != "How to Read the Bible Like Jesus" || str(a.Preacher) != "Sam Morgan" || str(a.Ref) != "Luke.24" || len(a.Cited) != 1 || a.Cited[0] != "John.5" || a.IsSeries() {
		t.Errorf("Luke 24, John 5: %+v", a)
	}
	b := rowByID(rows, "vidB")
	if b.Title != "Her Legacy of Faith" || str(b.Ref) != "Exod.2.1-Exod.2.10" || len(b.Cited) != 1 || b.Cited[0] != "Heb.11.23" {
		t.Errorf("Exodus 2:1-10, Hebrews 11:23: %+v", b)
	}
	// a wide passage makes the row a series, with its first chapter as the ref
	c := rowByID(rows, "vidC")
	if c.Title != "I Am My Brother's Keeper" || str(c.Preacher) != "Jim Wiley" || str(c.Ref) != "Gen.37" || !c.IsSeries() || len(c.Cited) != 0 {
		t.Errorf("Genesis 37-49: %+v", c)
	}
	if !strings.Contains(str(c.Notes), "series") || !strings.Contains(str(c.Notes), "Gen.37-Gen.49") {
		t.Errorf("notes %q", str(c.Notes))
	}
	// a cell with words that are no passage, or a book the table refuses, is still refused
	for _, id := range []string{"vidD", "vidE"} {
		if r := rowByID(rows, id); strings.HasPrefix(r.Title, "Not A") || r.Title == "Bad Book" || r.Ref != nil {
			t.Errorf("row %s was merged: %+v", id, r)
		}
	}
	// a second run of a row that was a series earlier clears the mark
	l2, _ := ReadList(writeTSV(t, listHeader6+"\t2020-07-12\tI Am My Brother's Keeper\tJim Wiley\tGenesis 37:1-11\tvidC\n"))
	MergeList(rows, l2)
	if c := rowByID(rows, "vidC"); c.IsSeries() || str(c.Ref) != "Gen.37.1-Gen.37.11" {
		t.Errorf("series mark kept: %+v", c)
	}
}

// A place with no book takes the book of the place before it
// ("2 Corinthians 2:15; 10:13-16"); a bare book is read like a wide passage
// (mw-qtu3zvz.59.22).
func TestMessagePassagesTakesTheBookBeforeAndABareBook(t *testing.T) {
	for cell, want := range map[string][]string{
		"2 Corinthians 2:15; 10:13-16":    {"2Cor.2.15", "2Cor.10.13-2Cor.10.16"},
		"Matthew 6:9/Romans 8:14-16":      {"Matt.6.9", "Rom.8.14-Rom.8.16"},
		"John 3:16, 18":                   nil, // a bare verse with no colon is still no place
		"Job":                             {"Job"},
		"Job, Luke 24":                    {"Job", "Luke.24"},
		"2 Corinthians 2:15 and 10:13-16": {"2Cor.2.15", "2Cor.10.13-2Cor.10.16"},
		"Romans 8:1; 10:13-16; 12:1-2":    {"Rom.8.1", "Rom.10.13-Rom.10.16", "Rom.12.1-Rom.12.2"},
	} {
		got, why := messagePassages(cell)
		if want == nil {
			if why == "" || got != nil {
				t.Errorf("messagePassages(%q) = %q, %q; want a refusal", cell, got, why)
			}
			continue
		}
		if why != "" || strings.Join(got, "|") != strings.Join(want, "|") {
			t.Errorf("messagePassages(%q) = %q, %q; want %q", cell, got, why, want)
		}
	}
	// a place with no book before it, and a cell with other words, are still refused
	for _, cell := range []string{"10:13-16", "Luke 24, the empty tomb", "Luke 24, Romans 99:1", "Luke 24, Job", "Job the sufferer", "", "; 10:13"} {
		if got, why := messagePassages(cell); why == "" || got != nil {
			t.Errorf("messagePassages(%q) = %q, %q; want a refusal", cell, got, why)
		}
	}
	if _, why := messagePassages("10:13-16"); !strings.Contains(why, "10:13-16") {
		t.Errorf("the refusal names no reason: %q", why)
	}
}

// A refusal names the piece that is wrong, not only the cell (mw-qtu3zvz.59.27):
// a bare book after the first place is a whole book, which is allowed only first.
func TestMessagePassagesRefusalNamesThePiece(t *testing.T) {
	_, why := messagePassages("Luke 24, Job")
	if !strings.Contains(why, `"Job"`) || !strings.Contains(why, "whole book") || !strings.Contains(why, "first") || strings.Contains(why, "spans") {
		t.Errorf("Luke 24, Job: %q", why)
	}
	_, why = messagePassages("Luke 24; Job; John 5")
	if !strings.Contains(why, `"Job"`) || strings.Contains(why, "spans") {
		t.Errorf("Luke 24; Job; John 5: %q", why)
	}
	// a wide passage after the first is still refused by its width
	if _, why = messagePassages("Luke 24, Genesis 37-49"); !strings.Contains(why, "Gen.37-Gen.49") || !strings.Contains(why, "spans") {
		t.Errorf("Luke 24, Genesis 37-49: %q", why)
	}
	// a place the book table refuses is named by itself
	if _, why = messagePassages("Luke 24, Romans 99:1"); !strings.Contains(why, `"Romans 99:1"`) {
		t.Errorf("Luke 24, Romans 99:1: %q", why)
	}
	if _, why = messagePassages("Luke 24; 99:1"); !strings.Contains(why, `"99:1"`) {
		t.Errorf("Luke 24; 99:1: %q", why)
	}
	if _, why = listPassage("Luke 24, Romans 99:1"); !strings.Contains(why, `"Romans 99:1"`) {
		t.Errorf("listPassage Luke 24, Romans 99:1: %q", why)
	}
}

// A message whose cell is a bare book is a series with its first chapter as
// ref ("Job" -> Job.1), like Genesis 37-49.
func TestMessageEntryWithABareBookIsASeries(t *testing.T) {
	rows := rowsForMerge()
	l, err := ReadList(writeTSV(t, listHeader6+"\t2020-07-12\tIt Ain't Over\tPhil Morgan\tJob\tvidC\n"))
	if err != nil {
		t.Fatal(err)
	}
	if m := MergeList(rows, l); m.Merged != 1 || len(m.Problems) != 0 {
		t.Fatalf("%+v", m)
	}
	c := rowByID(rows, "vidC")
	if str(c.Ref) != "Job.1" || !c.IsSeries() || len(c.Cited) != 0 || str(c.Preacher) != "Phil Morgan" {
		t.Errorf("Job: %+v", c)
	}
}

// mw-qtu3zvz.59.25: a line of the list written from a notes mail (the 'from'
// column says "notes") puts the mail's title and passage on its row, says so in
// the row's notes, and leaves the preacher as the video gave it.
func TestMergeANotesLineGivesTitleAndPassageAndKeepsThePreacher(t *testing.T) {
	rows := rowsForMerge()
	rows[0].Preacher = ptr("Phil Morgan")
	l, err := ReadList(writeTSV(t, "series\tdate\ttitle\tspeaker\tpassage\trow\tfrom\n"+
		"\t2026-11-01\tLightning in Clay Pots\t\t2 Corinthians 13\tvidA\tnotes\n"+
		"\t2020-08-23\tPictures of Our Father\t\tMatthew 6:9; Romans 8:14-16\tvidB\tnotes\n"))
	if err != nil {
		t.Fatal(err)
	}
	if l.Entries[0].From != "notes" {
		t.Fatalf("from = %q", l.Entries[0].From)
	}
	m := MergeList(rows, l)
	if m.Merged != 2 || len(m.Problems) != 0 {
		t.Fatalf("%+v", m)
	}
	a := rowByID(rows, "vidA")
	if a.Title != "Lightning in Clay Pots" || str(a.Ref) != "2Cor.13" || str(a.Preacher) != "Phil Morgan" {
		t.Errorf("row A %+v", a)
	}
	if n := str(a.Notes); !strings.Contains(n, "notes") || strings.Contains(n, "no notes exist") || strings.Contains(n, "Governor sent") {
		t.Errorf("notes %q", n)
	}
	b := rowByID(rows, "vidB")
	if str(b.Ref) != "Matt.6.9" || len(b.Cited) != 1 || b.Cited[0] != "Rom.8.14-Rom.8.16" {
		t.Errorf("row B %+v", b)
	}
	// A header of six columns still reads, and its lines have no 'from'.
	l, err = ReadList(writeTSV(t, listHeader6+"\t2026-11-01\tX\tY\tLuke 24\tvidA\n"))
	if err != nil || l.Entries[0].From != "" {
		t.Errorf("%v %+v", err, l)
	}
}

// His report (2026-11-12): 'When Angels Go to Church' (Gc3PYgXzzjQ) is Phil
// Morgan's and the row showed no preacher. A notes line with a speaker puts
// that speaker on the row and its note says where the speaker came from: the
// notes PDF's header ('notes') or the Governor's word ('notes+<txid of his message>').
func TestMergeANotesLineWithASpeakerPutsItOnTheRowAndSaysWhere(t *testing.T) {
	rows := rowsForMerge()
	l, err := ReadList(writeTSV(t, "series\tdate\ttitle\tspeaker\tpassage\trow\tfrom\n"+
		"\t2026-11-01\tLightning in Clay Pots\tPhil Morgan\t2 Corinthians 13\tvidA\tnotes\n"+
		"\t2020-08-23\tPictures of Our Father\tSam Morgan\tMatthew 6:9\tvidB\tnotes+direct:abc123\n"))
	if err != nil {
		t.Fatal(err)
	}
	m := MergeList(rows, l)
	if m.Merged != 2 || len(m.Problems) != 0 || m.FromNotes != 2 || m.FromMessages != 0 {
		t.Fatalf("%+v", m)
	}
	a := rowByID(rows, "vidA")
	if str(a.Preacher) != "Phil Morgan" || str(a.Ref) != "2Cor.13" {
		t.Errorf("row A %+v", a)
	}
	if n := str(a.Notes); !strings.Contains(n, "Preacher") || !strings.Contains(n, "notes PDF") || strings.Contains(n, "Governor's message") {
		t.Errorf("row A notes %q", n)
	}
	b := rowByID(rows, "vidB")
	if str(b.Preacher) != "Sam Morgan" || str(b.Ref) != "Matt.6.9" {
		t.Errorf("row B %+v", b)
	}
	if n := str(b.Notes); !strings.Contains(n, "Preacher") || !strings.Contains(n, "Governor's message direct:abc123") {
		t.Errorf("row B notes %q", n)
	}
	// A notes line with no speaker says nothing of a preacher.
	l, _ = ReadList(writeTSV(t, "series\tdate\ttitle\tspeaker\tpassage\trow\tfrom\n\t2020-07-12\tX\t\tLuke 24\tvidC\tnotes\n"))
	MergeList(rows, l)
	if n := str(rowByID(rows, "vidC").Notes); strings.Contains(n, "reacher") {
		t.Errorf("row C notes %q", n)
	}
}

// The checked-in rows carry every speaker the checked-in list names, and the
// three rows whose preacher a source names: his word for Gc3PYgXzzjQ, and the
// header of the notes PDFs of L4mXkwT7tW4 and P-CduhO5oPo ('Pastor Phil Morgan').
func TestBrookfieldFirstRowsCarryTheListsSpeakers(t *testing.T) {
	dir := filepath.Join("..", "..", "sources", "brookfield-first")
	l, err := ReadList(filepath.Join(dir, "passages.tsv"))
	if err != nil {
		t.Fatal(err)
	}
	rows := readRowsFile(t, filepath.Join(dir, "rows.jsonl"))
	by := map[string]sources.Row{}
	for _, r := range rows {
		by[r.ID] = r
	}
	for _, e := range l.Entries {
		if e.Speaker != "" && e.Row != "" && str(by[e.Row].Preacher) != e.Speaker {
			t.Errorf("passages.tsv:%d names %q for row %s, the row has %q", e.Line, e.Speaker, e.Row, str(by[e.Row].Preacher))
		}
	}
	for id, want := range map[string]string{"Gc3PYgXzzjQ": "Phil Morgan", "L4mXkwT7tW4": "Phil Morgan", "P-CduhO5oPo": "Phil Morgan"} {
		if got := str(by[id].Preacher); got != want {
			t.Errorf("row %s preacher %q, want %q", id, got, want)
		}
	}
	if n := str(by["Gc3PYgXzzjQ"].Notes); !strings.Contains(n, "direct:378beeb60224") {
		t.Errorf("Gc3PYgXzzjQ notes do not cite his message: %q", n)
	}
}

// The Dec 2023 Ruth series (his report, mw-o9rgo8m): the four Sundays were
// bare 'Online Service' rows with no ref, so the reader's 'Sermons for Ruth 4'
// said 'No sermons here.' Each checked-in row carries the title, preacher and
// chapter the church's app shows for it.
func TestBrookfieldFirstRuthSeriesRowsCarryTitlePreacherAndRef(t *testing.T) {
	rows := readRowsFile(t, filepath.Join("..", "..", "sources", "brookfield-first", "rows.jsonl"))
	by := map[string]sources.Row{}
	for _, r := range rows {
		by[r.ID] = r
	}
	for _, w := range []struct{ id, title, preacher, ref string }{
		{"_sjI7JQOmJg", "Back to Bethlehem", "Phil Morgan", "Ruth.1"},
		{"AR53xv-Ku4g", "Unwrapping Providence", "Sam Morgan", "Ruth.2"},
		{"Nm_0i3rWro4", "The Kinsman-Redeemer", "Phil Morgan", "Ruth.3"},
		{"yxuTboAxbjw", "The Romance of Christmas", "Sam Morgan", "Ruth.4"},
	} {
		r, ok := by[w.id]
		if !ok {
			t.Errorf("row %s is missing", w.id)
			continue
		}
		if r.Title != w.title || str(r.Preacher) != w.preacher || str(r.Ref) != w.ref {
			t.Errorf("row %s has title %q preacher %q ref %q, want %q %q %q", w.id, r.Title, str(r.Preacher), str(r.Ref), w.title, w.preacher, w.ref)
		}
	}
}

// A line from the church's app read through the Governor's browser
// (from = browse, written by subsplash-notes inventory-fill) sets the title,
// preacher and passage it carries, says so in the row's note, and is counted
// apart from the messages and the notes mails.
func TestMergeABrowseLineSaysWhereItCameFrom(t *testing.T) {
	rows := rowsForMerge()
	l, err := ReadList(writeTSV(t, "series\tdate\ttitle\tspeaker\tpassage\trow\tfrom\n"+
		"Letters\t2026-11-01\tLightning in Clay Pots\tPhil Morgan\t2 Corinthians 13\tvidA\tbrowse\n"))
	if err != nil {
		t.Fatal(err)
	}
	m := MergeList(rows, l)
	if m.Merged != 1 || len(m.Problems) != 0 || m.FromBrowse != 1 || m.FromNotes != 0 || m.FromMessages != 0 {
		t.Fatalf("%+v", m)
	}
	a := rowByID(rows, "vidA")
	if str(a.Preacher) != "Phil Morgan" || str(a.Ref) != "2Cor.13" || a.Title != "Lightning in Clay Pots" {
		t.Errorf("row %+v", a)
	}
	n := str(a.Notes)
	if !strings.Contains(n, "signed-in browser") || !strings.Contains(n, "Series: Letters.") || strings.Contains(n, "message the Governor sent") {
		t.Errorf("notes %q", n)
	}
	if !strings.Contains(listNoteText(m), "signed-in browser") || strings.Contains(listNoteText(m), "No tool read the app") {
		t.Errorf("the source note: %s", listNoteText(m))
	}
}

// The "Rows with a preacher" line is the same text whichever job writes it
// (the hourly merge or the daily refresh), so it holds no count that is not
// computed (mw-qtu3zvz.289).
func TestRowsWithAPreacherLineHasNoHardCodedCount(t *testing.T) {
	m := &Merge{Counted: true, RowsPreacher: 77, NoPreacher: []string{"a", "b"}}
	var line string
	for _, l := range strings.Split(m.countsMarkdown(), "\n") {
		if strings.HasPrefix(l, "- Rows with a preacher:") {
			line = l
		}
	}
	if line == "" {
		t.Fatal("no Rows with a preacher line")
	}
	if !strings.Contains(line, "77 of 79") || !strings.Contains(line, "the other 2 have none") {
		t.Errorf("the line does not carry the counts: %s", line)
	}
	if strings.Contains(line, "109") || strings.Contains(line, "before the speakers") {
		t.Errorf("the line holds a hard-coded count: %s", line)
	}
}
