// Command brookfield-youtube writes the sermon source sources/brookfield-first
// and the Morning RePhil list data/morning-rephil.jsonl from the YouTube
// channel @BrookfieldFirst, by YouTube's official Data API (v3).
//
//	YOUTUBE_API_KEY="$(mw secrets get youtube_api_key)" go run ./tools/brookfield-youtube
//
// It resolves the handle with channels.list, walks the channel's uploads
// playlist with playlistItems.list (50 a page), reads the start time of the
// Morning RePhil episodes with videos.list, one request at a time and a
// second apart, and keeps, for each video, only facts: its title as YouTube
// prints it, its date, the preacher and the passage where the title or the
// description names one, and the watch link. Nothing is downloaded: no video,
// no audio, no caption, no page. The description is read for a preacher and a
// passage and is never written out.
//
// The key is read from the environment variable YOUTUBE_API_KEY alone. It is
// sent in a request header, never written to a file, a log or the report, and
// any error text that would hold it has it blanked.
//
// It rewrites rows.jsonl whole, but alt_url is not its field: the one that
// tools/subsplash-links wrote to a row is read from the file first and kept on
// the row with the same id. A row the channel no longer lists loses it; a new
// row has none. url (the watch link) is always the API's.
//
// --merge-only applies passages.tsv to the rows already in rows.jsonl with no
// call to the API and no key (MergeRowsFile), and brings the counts in
// source.toml and REPORT.md to the list's. scripts/subsplash-hourly.sh runs it
// after tools/subsplash-links --read-messages has added the Governor's
// messages about sermons with no notes to passages.tsv (the lines with a row
// id, which are matched by that id and not by date).
//
// A video the playlist's answer doubts (an entry given as "Deleted video" or
// "Private video", or a video the files hold that it does not list) is asked
// about with videos.list (part=status): dropped, and counted as confirmed
// deleted, when that returns no such video or one that is not public; kept
// with its old row when it is still public. A page with a "Deleted video" entry
// is read twice. If the videos still public are more than 2% of the rows the
// files hold, the answer is taken for a short one: the tool exits non-zero,
// says both counts and writes nothing (see doubts.go).
//
// A second run over the same channel writes the same bytes (the order is
// publish order, oldest first), so a diff shows only new videos.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata" // the church's zone, on a host with no zoneinfo

	"github.com/Jonathan-A-White/sermon-index/internal/passage"
	"github.com/Jonathan-A-White/sermon-index/internal/sources"
)

const (
	keyVar        = "YOUTUBE_API_KEY"
	defaultHandle = "@BrookfieldFirst"
	sourceID      = "brookfield-first"
	watchURL      = "https://www.youtube.com/watch?v="
)

func main() {
	handle := flag.String("handle", defaultHandle, "the channel's handle")
	out := flag.String("out", "sources/"+sourceID, "the source directory to write source.toml, rows.jsonl and REPORT.md in")
	rephil := flag.String("rephil", "data/morning-rephil.jsonl", "the Morning RePhil list to write")
	report := flag.String("report", "", "write the report here (default: REPORT.md in --out)")
	list := flag.String("passages", "", "the church's list of its sermons, merged by date into the rows (default: passages.tsv in --out; \"none\" merges nothing)")
	mergeOnly := flag.Bool("merge-only", false, "apply passages.tsv to the rows already in rows.jsonl, with no call to the API and no key")
	flag.Parse()
	if flag.NArg() != 0 {
		fmt.Fprintln(os.Stderr, "usage: "+keyVar+"=<key> brookfield-youtube [--handle @BrookfieldFirst] [--out sources/brookfield-first] [--rephil data/morning-rephil.jsonl] [--report <file>] [--passages <file>|none]\n       brookfield-youtube --merge-only [--out sources/brookfield-first] [--passages <file>]")
		os.Exit(2)
	}
	if *mergeOnly {
		list := *list
		if list == "" || list == "none" {
			list = filepath.Join(*out, "passages.tsv")
		}
		rep := *report
		if rep == "" {
			rep = filepath.Join(*out, "REPORT.md")
		}
		if err := runMergeOnly(*out, list, rep, os.Stdout); err != nil {
			fmt.Fprintln(os.Stderr, "brookfield-youtube:", err)
			os.Exit(1)
		}
		return
	}
	key, err := keyFromEnv(os.Getenv)
	if err != nil {
		fmt.Fprintln(os.Stderr, "brookfield-youtube:", err)
		os.Exit(1)
	}
	if *report == "" {
		*report = filepath.Join(*out, "REPORT.md")
	}
	switch *list {
	case "":
		// A refresh must not wipe the merged fields, so a list that is
		// missing from its place is an error and not a run without it.
		*list = filepath.Join(*out, "passages.tsv")
	case "none":
		*list = ""
	}
	if *list != "" {
		if _, err := os.Stat(*list); err != nil {
			fmt.Fprintln(os.Stderr, "brookfield-youtube:", err, "(--passages none runs without the church's list)")
			os.Exit(1)
		}
	}
	c := &Client{Key: key, HTTP: &http.Client{Timeout: time.Minute}}
	if err := run(context.Background(), c, *handle, *out, *rephil, *report, *list, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "brookfield-youtube:", err)
		os.Exit(1)
	}
}

// runMergeOnly applies the church's list to the rows in out/rows.jsonl without
// the API (see MergeRowsFile) and brings the counts in
// out/source.toml and the report to the list's. It prints what it did and any
// entry it could not merge.
func runMergeOnly(out, listPath, reportPath string, stdout io.Writer) error {
	rowsPath := filepath.Join(out, "rows.jsonl")
	m, changed, err := MergeRowsFile(rowsPath, listPath)
	if err != nil {
		return err
	}
	for _, p := range m.Problems {
		fmt.Fprintf(stdout, "merge: %s %q: not merged: %s\n", p.Entry.Date, p.Entry.Title, p.Why)
	}
	patch := func(path string, f func(string, *Merge) string) error {
		b, err := os.ReadFile(path)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if got := f(string(b), m); got != string(b) {
			return os.WriteFile(path, []byte(got), 0o644)
		}
		return nil
	}
	if err := patch(filepath.Join(out, "source.toml"), renewSourceTOML); err != nil {
		return err
	}
	if err := patch(reportPath, renewReport); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "merge: %d entries in the list, %d merged (%d from the Governor's messages, %d from the notes mails, %d from the browser), %d row(s) changed\n", m.Entries, m.Merged, m.FromMessages, m.FromNotes, m.FromBrowse, changed)
	return nil
}

// keyFromEnv reads the API key from the environment, or says plainly that it
// is not there. The key itself is never part of a message.
func keyFromEnv(getenv func(string) string) (string, error) {
	k := strings.TrimSpace(getenv(keyVar))
	if k == "" {
		return "", errors.New(keyVar + " is empty: run it as " + keyVar + `="$(mw secrets get youtube_api_key)" go run ./tools/brookfield-youtube`)
	}
	return k, nil
}

// run writes the source. listPath is the church's list (passages.tsv) to merge
// by date into the YouTube rows; empty merges nothing.
func run(ctx context.Context, c *Client, handle, out, rephilPath, reportPath, listPath string, stdout io.Writer) error {
	playlist, err := c.UploadsPlaylist(ctx, handle)
	if err != nil {
		return err
	}
	items, err := c.Uploads(ctx, playlist)
	if err != nil {
		return err
	}
	// The numbers Subsplash gave the episodes (the series page that
	// subsplash-notes browse reads): an episode keeps those however the dates
	// move; a number this tool counted is counted again each run.
	kept, err := ReadRephil(rephilPath)
	if err != nil {
		return err
	}
	known, knownDays := SubsplashNumbers(kept)
	// The videos the answer leaves in doubt (entries given as "Deleted video",
	// rows the answer does not list) are asked about directly: one videos.list
	// confirms a video gone (its row is dropped) or still public (its old row
	// is kept). Too many still public is a short answer: the run is refused
	// before anything is written.
	held, err := ReadHeld(filepath.Join(out, "rows.jsonl"), kept)
	if err != nil {
		return err
	}
	doubts, err := Judge(ctx, c, Doubted(items, held), held)
	if err != nil {
		return err
	}
	if err := doubts.Refusal(held); err != nil {
		return err
	}
	// A Morning RePhil episode is dated by when it went live, and a stream
	// that is scheduled and has not begun is left out (Item.Upcoming): both
	// are read from liveStreamingDetails, for every video.
	var liveIDs []string
	for _, it := range items {
		if it.VideoID != "" && !privateTitle.MatchString(strings.TrimSpace(it.Title)) {
			liveIDs = append(liveIDs, it.VideoID)
		}
	}
	lives, err := c.LiveDetails(ctx, liveIDs)
	if err != nil {
		return err
	}
	for i := range items {
		l := lives[items[i].VideoID]
		items[i].Started, items[i].Scheduled = l.Actual, l.Scheduled
	}
	// The dates the file gave each sermon before: a sermon keeps its date
	// however its publishedAt moves.
	rowDates, err := ReadRowDates(filepath.Join(out, "rows.jsonl"))
	if err != nil {
		return err
	}
	res := BuildWithSubsplash(items, known, knownDays, rowDates)
	doubts.Apply(res)
	res.DropUpcoming(held)
	res.Units = c.Units
	res.Handle = handle
	if listPath != "" {
		l, err := ReadList(listPath)
		if err != nil {
			return err
		}
		res.Merge = MergeList(res.Rows, l)
		res.Merge.countRows(res.Rows)
		res.recount()
	}
	// alt_url is written by tools/subsplash-links, not by this tool: a
	// regeneration keeps each row's, matched on the row id.
	alts, err := ReadAltURLs(filepath.Join(out, "rows.jsonl"))
	if err != nil {
		return err
	}
	KeepAltURLs(res.Rows, alts)

	if err := os.MkdirAll(out, 0o755); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(rephilPath), 0o755); err != nil {
		return err
	}
	var rows bytes.Buffer
	for _, r := range res.Rows {
		if err := writeLine(&rows, r); err != nil {
			return err
		}
	}
	res.Rephil = KeepRephil(res.Rephil, kept)
	var rp bytes.Buffer
	for _, r := range res.Rephil {
		if err := writeLine(&rp, r); err != nil {
			return err
		}
	}
	files := []struct {
		path string
		body []byte
	}{
		{filepath.Join(out, "rows.jsonl"), rows.Bytes()},
		{rephilPath, rp.Bytes()},
		{filepath.Join(out, "source.toml"), []byte(res.SourceTOML())},
	}
	if reportPath != "" {
		files = append(files, struct {
			path string
			body []byte
		}{reportPath, []byte(res.Markdown())})
	}
	for _, f := range files {
		if err := os.WriteFile(f.path, f.body, 0o644); err != nil {
			return err
		}
	}
	fmt.Fprint(stdout, res.Summary())
	return nil
}

// writeLine writes v as one JSON line, without HTML escaping.
func writeLine(buf *bytes.Buffer, v any) error {
	enc := json.NewEncoder(buf)
	enc.SetEscapeHTML(false)
	return enc.Encode(v)
}

// RephilRow is a line of data/morning-rephil.jsonl.
//
// Share and NotesFile are written by tools/subsplash-notes browse (the
// episode's Subsplash share link, and the file in the notes directory that
// holds the text its page carries); a regeneration keeps them, and keeps the
// episodes only Subsplash has (no url), see KeepRephil.
type RephilRow struct {
	Number    int    `json:"number"`
	Title     string `json:"title"`
	Date      string `json:"date"`
	URL       string `json:"url,omitempty"`
	Share     string `json:"share,omitempty"`
	NotesFile string `json:"notes_file,omitempty"`
}

// ReadRephil reads the episodes file as it is; a file that is not there has
// none.
func ReadRephil(path string) ([]RephilRow, error) {
	b, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var rows []RephilRow
	for n, l := range strings.Split(string(b), "\n") {
		if strings.TrimSpace(l) == "" {
			continue
		}
		var r RephilRow
		if err := json.Unmarshal([]byte(l), &r); err != nil {
			return nil, fmt.Errorf("%s line %d: %w", path, n+1, err)
		}
		rows = append(rows, r)
	}
	return rows, nil
}

// KeepRephil gives each episode the channel's list made the share link and
// notes file the file already holds for its video (matched on url), and adds
// the episodes the file holds that have no url, which only Subsplash has, in
// date order (an episode keeps its place among those of its own day).
//
// A line with no url whose number is the number of exactly one episode of the
// channel's list that has no share link yet is that episode, which YouTube
// listed after Subsplash did: its share link and notes file move onto the
// YouTube row and the line is not kept twice. Two episodes with the number
// match nothing here: the line stays, as it was.
func KeepRephil(rows, kept []RephilRow) []RephilRow {
	by := map[string]RephilRow{}
	for _, k := range kept {
		if k.URL != "" {
			by[k.URL] = k
		}
	}
	for i, r := range rows {
		if k, ok := by[r.URL]; ok {
			rows[i].Share, rows[i].NotesFile = k.Share, k.NotesFile
		}
	}
	for _, k := range kept {
		if k.URL != "" {
			continue
		}
		at := -1
		for i, r := range rows {
			if r.Number != k.Number {
				continue
			}
			if at >= 0 {
				at = -2
				break
			}
			at = i
		}
		if at >= 0 && rows[at].Share == "" && rows[at].NotesFile == "" {
			rows[at].Share, rows[at].NotesFile = k.Share, k.NotesFile
			continue
		}
		rows = append(rows, k)
	}
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].Date < rows[j].Date })
	return rows
}

// Skip is an entry of the playlist that is not a video that can be listed.
type Skip struct{ ID, Title, Why string }

// Upcoming is a livestream scheduled and not yet begun.
type Upcoming struct{ ID, Title, Scheduled string }

// Bad is a passage a title or description names that the book table refuses.
type Bad struct{ ID, Text string }

// Result is what a channel's playlist became.
type Result struct {
	Handle string
	Units  int // quota units spent

	Seen    int
	Skipped []Skip
	// Upcoming are the streams scheduled and not yet begun, left out of the
	// episodes, the rows and the numbering; UpcomingSermons and
	// UpcomingRephil are how many of them the files held a line of, taken out
	// now (not a deletion: refresh-brookfield.sh's guard is told).
	Upcoming                        []Upcoming
	UpcomingSermons, UpcomingRephil int
	// Of the videos the playlist's answer left in doubt (see Doubts):
	// Unconfirmed are those videos.list still returns as public, whose old row
	// is kept (Retained*) when the files hold one; Deleted* are the held rows
	// dropped because videos.list confirms the video gone.
	Unconfirmed                     []string
	RetainedSermons, RetainedRephil int
	DeletedSermons, DeletedRephil   int
	Rows                            []sources.Row
	Rephil                          []RephilRow
	// Published maps a video id to the instant it was published (RFC 3339).
	Published map[string]string

	WithPreacher, WithPassage, SeriesRows int
	TitleDates                            int      // rows dated by the date their title prints
	NoVideoSundays                        []string // the Sundays of the newest sermon's year, up to it, that no sermon row is dated
	MondayDates                           int      // rows with no printed date, moved from a Monday to the Sunday before
	DescriptionTitles                     int      // descriptions that print a sermon title (not kept)
	BadRefs                               []Bad
	Unnumbered                            []string // RePhil ids with no number in the title
	Counted                               []string // of those, the ids numbered here by date order (Subsplash gave no number)
	RepeatedNumbers                       []int    // RePhil numbers that two videos carry
	First, Last                           string   // the dates of the oldest and the newest video

	// Merge is what the church's list did to Rows; nil when none was given.
	Merge *Merge
}

var (
	privateTitle = regexp.MustCompile(`(?i)^(private|deleted) video$`)
	rephilRE     = regexp.MustCompile(`(?i)morning\s+rephil`)
	rephilNumRE  = regexp.MustCompile(`(?i)morning\s+rephil[^\d]{0,5}(\d+)`)
	titleDateRE  = regexp.MustCompile(`\b(January|February|March|April|May|June|July|August|September|October|November|December)\s+(\d{1,2}),\s+(\d{4})\b`)
	descTitleRE  = regexp.MustCompile(`(?i)\bsermon title:`)
	preacherRE   = regexp.MustCompile(`\((?:Pastor|Pastors|Rev\.?|Reverend|Dr\.?|Elder|Bishop)\s+([A-Z][A-Za-z.'’ -]{1,40})\)`)
)

// Build sorts the playlist's entries into sermons and Morning RePhil
// episodes, oldest first. See BuildWith.
func Build(items []Item) *Result { return BuildWith(items, nil, nil) }

// BuildWith is Build, given the number each video id (a Morning RePhil
// episode's) was given by an earlier run (known; nil for none).
//
// A number a title prints is the episode's. An episode whose title prints
// none takes the number Subsplash gave its video (known), unless a title
// prints that number or another episode has it; otherwise it is counted: the
// next after the highest number of the episodes before it, skipping every
// number a title prints or Subsplash gave, so no two videos share a number.
// A counted number is not kept from run to run: a refresh that moved a date
// had left 486, 487, 485 in date order 12-17, 12-20, 12-21 and 482 to 484
// missing.
//
// A video that is a stream scheduled and not begun (Item.Scheduled and no
// Started: upcoming) is neither an episode nor a sermon row and takes no
// number: it is listed in Result.Upcoming until it has started. An upload has
// neither and is kept.
//
// An episode is dated by the day its title prints, else the day it went
// live (Started), else the day it was published, and kept in that order.
//
// A sermon row is dated by the day its title prints, else the date the file
// already holds for its video id (rowDates; nil for none), else the day it
// was published: publishedAt moves when a video is made public later, and a
// row's date does not move with it.
func BuildWith(items []Item, known map[string]int, rowDates map[string]string) *Result {
	return BuildWithSubsplash(items, known, nil, rowDates)
}

// SubsplashNumbers reads from the episodes file the numbers Subsplash gave:
// those of a line that holds a share link, by video id when the line has a
// url, else (a line only Subsplash has) by the day, as a list of numbers.
// A line with no share holds a number this tool counted, which is not kept.
func SubsplashNumbers(kept []RephilRow) (byVideo map[string]int, byDay map[string][]int) {
	byVideo, byDay = map[string]int{}, map[string][]int{}
	for _, k := range kept {
		if k.Share == "" || k.Number <= 0 {
			continue
		}
		if k.URL != "" {
			byVideo[strings.TrimPrefix(k.URL, watchURL)] = k.Number
		} else if k.Date != "" {
			byDay[k.Date] = append(byDay[k.Date], k.Number)
		}
	}
	return byVideo, byDay
}

// BuildWithSubsplash is BuildWith, given too the numbers Subsplash gave by
// day (see SubsplashNumbers), for an episode whose video has none.
//
// An episode whose title prints no number takes, first, the number Subsplash
// gave its video, else the one Subsplash gave its day when that is the one
// number of the day and the only unnumbered episode of it; only then is it
// counted: the next after the highest number of the episodes before it
// (Result.Counted names those). A counted number is not kept from one run to
// the next: the episodes are counted again in date order.
func BuildWithSubsplash(items []Item, known map[string]int, knownDays map[string][]int, rowDates map[string]string) *Result {
	res := &Result{Seen: len(items), Published: map[string]string{}}
	seen := map[string]bool{}
	var kept []Item
	for _, it := range items {
		switch {
		case it.VideoID == "":
			res.Skipped = append(res.Skipped, Skip{"(none)", it.Title, "no video id"})
		case privateTitle.MatchString(strings.TrimSpace(it.Title)):
			res.Skipped = append(res.Skipped, Skip{it.VideoID, it.Title, "private or deleted: the API gives no title"})
		case seen[it.VideoID]:
			res.Skipped = append(res.Skipped, Skip{it.VideoID, it.Title, "listed twice in the playlist"})
		case it.Upcoming():
			// Scheduled for a later day: no episode, no row and no number
			// until it has started.
			seen[it.VideoID] = true
			res.Upcoming = append(res.Upcoming, Upcoming{it.VideoID, it.Title, it.Scheduled})
		default:
			seen[it.VideoID] = true
			kept = append(kept, it)
		}
	}
	sort.SliceStable(kept, func(i, j int) bool {
		if a, b := kept[i].Went(), kept[j].Went(); a != b {
			return a < b
		}
		return kept[i].VideoID < kept[j].VideoID
	})

	// The numbers no new number may take: those a title prints, and those an
	// unnumbered episode keeps (once, and not one a title prints).
	reserved := map[int]bool{}
	for _, it := range kept {
		if rephilRE.MatchString(it.Title) {
			if m := rephilNumRE.FindStringSubmatch(it.Title); m != nil {
				n, _ := strconv.Atoi(m[1])
				reserved[n] = true
			}
		}
	}
	epDateOf := func(it Item) string {
		d := datePart(it.Published)
		if s := datePart(it.Started); s != "" {
			d = s
		}
		if t := titleDate(it.Title); t != "" {
			d = t
		}
		return d
	}
	unnumberedOn := map[string]int{}
	for _, it := range kept {
		if rephilRE.MatchString(it.Title) && rephilNumRE.FindStringSubmatch(it.Title) == nil {
			unnumberedOn[epDateOf(it)]++
		}
	}
	keeps := map[string]int{}
	for _, it := range kept {
		if !rephilRE.MatchString(it.Title) || rephilNumRE.FindStringSubmatch(it.Title) != nil {
			continue
		}
		n := known[it.VideoID]
		if d := epDateOf(it); n == 0 && len(knownDays[d]) == 1 && unnumberedOn[d] == 1 {
			n = knownDays[d][0]
		}
		if n > 0 && !reserved[n] {
			keeps[it.VideoID] = n
			reserved[n] = true
		}
	}

	var dates []string
	numbers := map[int]int{}
	highest := 0 // the highest number an episode published so far carries
	for _, it := range kept {
		res.Published[it.VideoID] = it.Published
		pubDate := datePart(it.Published)
		if rephilRE.MatchString(it.Title) {
			epDate := epDateOf(it)
			// A title that prints no number takes the number Subsplash gave
			// it, else is counted: the next after the highest number before
			// it; with none before, its place in publish order (1 is the
			// oldest). Never one that is another's.
			var n int
			if m := rephilNumRE.FindStringSubmatch(it.Title); m != nil {
				n, _ = strconv.Atoi(m[1])
			} else {
				res.Unnumbered = append(res.Unnumbered, it.VideoID)
				if n = keeps[it.VideoID]; n == 0 {
					res.Counted = append(res.Counted, it.VideoID)
					n = highest + 1
					if highest == 0 {
						n = len(res.Rephil) + 1
					}
					for reserved[n] || numbers[n] > 0 {
						n++
					}
				}
			}
			if n > highest {
				highest = n
			}
			numbers[n]++
			res.Rephil = append(res.Rephil, RephilRow{Number: n, Title: it.Title, Date: epDate, URL: watchURL + it.VideoID})
			dates = append(dates, epDate)
			continue
		}
		row := sources.Row{ID: it.VideoID, Title: it.Title, URL: watchURL + it.VideoID, Kind: ptr("link")}
		date := pubDate
		if d := rowDates[it.VideoID]; d != "" {
			date = d
		}
		if d := titleDate(it.Title); d != "" {
			date = d
			res.TitleDates++
		} else {
			// The service was Sunday and the video went up on Monday (counted
			// by when it was published, so a re-run counts the same).
			if sundayBeforeMonday(pubDate) != pubDate {
				res.MondayDates++
			}
			date = sundayBeforeMonday(date)
		}
		if date != "" {
			row.Date = ptr(date)
			dates = append(dates, date)
		}
		if descTitleRE.MatchString(it.Description) {
			res.DescriptionTitles++
		}
		var notes []string
		if p := textPreacher(it.Title); p != "" {
			row.Preacher = ptr(p)
			notes = append(notes, "Preacher named in the video's title.")
		} else if p := textPreacher(it.Description); p != "" {
			row.Preacher = ptr(p)
			notes = append(notes, "Preacher named in the video's description.")
		}
		where := "title"
		refs, bad := textPassages(it.Title)
		if len(refs) == 0 {
			where = "description"
			var bad2 []string
			refs, bad2 = textPassages(it.Description)
			bad = append(bad, bad2...)
		}
		for _, b := range bad {
			res.BadRefs = append(res.BadRefs, Bad{it.VideoID, b})
		}
		if len(refs) > 0 {
			setPassage(&row, refs, where, &notes)
			res.WithPassage++
			if row.Series != nil {
				res.SeriesRows++
			}
		}
		if row.Preacher != nil {
			res.WithPreacher++
		}
		if len(notes) > 0 {
			row.Notes = ptr(strings.Join(notes, " "))
		}
		res.Rows = append(res.Rows, row)
	}
	sort.Strings(dates)
	if len(dates) > 0 {
		res.First, res.Last = dates[0], dates[len(dates)-1]
	}
	res.NoVideoSundays = sundaysWithNoRow(res.Rows)
	for n, c := range numbers {
		if c > 1 {
			res.RepeatedNumbers = append(res.RepeatedNumbers, n)
		}
	}
	sort.Ints(res.RepeatedNumbers)
	return res
}

func ptr[T any](v T) *T { return &v }

// churchZone is where the church is: the day a video went up is the day on
// the church's clock, not in UTC (YouTube's instant, 2026-11-21T03:37Z, is
// the evening of the 20th in Connecticut).
var churchZone = mustZone("America/New_York")

func mustZone(name string) *time.Location {
	loc, err := time.LoadLocation(name)
	if err != nil {
		panic(err)
	}
	return loc
}

// datePart is the day of an RFC 3339 instant on the church's clock.
func datePart(rfc3339 string) string {
	if t, err := time.Parse(time.RFC3339, rfc3339); err == nil {
		return t.In(churchZone).Format("2006-01-02")
	}
	return ""
}

// sundayBeforeMonday is the day before a Monday date (the Sunday of the
// service, whose video was made public the next day), and any other date
// as it is.
func sundayBeforeMonday(date string) string {
	t, err := time.Parse("2006-01-02", date)
	if err != nil || t.Weekday() != time.Monday {
		return date
	}
	return t.AddDate(0, 0, -1).Format("2006-01-02")
}

// sundaysWithNoRow lists the Sundays from January 1 of the year of the
// newest sermon row, up to that row, that no sermon row is dated: the
// services the channel has no video of.
func sundaysWithNoRow(rows []sources.Row) []string {
	have := map[string]bool{}
	newest := ""
	for _, r := range rows {
		if r.Date == nil {
			continue
		}
		have[*r.Date] = true
		if *r.Date > newest {
			newest = *r.Date
		}
	}
	last, err := time.Parse("2006-01-02", newest)
	if err != nil {
		return nil
	}
	d := time.Date(last.Year(), 1, 1, 0, 0, 0, 0, time.UTC)
	for d.Weekday() != time.Sunday {
		d = d.AddDate(0, 0, 1)
	}
	var out []string
	for ; !d.After(last); d = d.AddDate(0, 0, 7) {
		if k := d.Format("2006-01-02"); !have[k] {
			out = append(out, k)
		}
	}
	return out
}

// titleDate reads "August 23, 2020" in a title as 2020-08-23: the Sunday the
// service was held, which the video's publish instant (UTC, after midnight)
// can miss by a day.
func titleDate(title string) string {
	m := titleDateRE.FindStringSubmatch(title)
	if m == nil {
		return ""
	}
	t, err := time.Parse("January 2, 2006", fmt.Sprintf("%s %s, %s", m[1], m[2], m[3]))
	if err != nil {
		return ""
	}
	return t.Format("2006-01-02")
}

// setPassage gives the row its first passage as the text (a series, when it
// spans more than 3 chapters, takes its first chapter and no passage of its
// own) and the others as cited.
func setPassage(row *sources.Row, refs []string, where string, notes *[]string) {
	first, err := passage.Parse(refs[0])
	if err != nil {
		return
	}
	text := first.OSIS
	if first.Chapters() > 3 {
		row.Series = ptr(true)
		b := passage.Books()[first.Lo/1000000-1]
		text = fmt.Sprintf("%s.%d", b.OSIS, first.Lo/1000%1000)
		*notes = append(*notes, fmt.Sprintf("Series: the video's %s names %s; ref is its first chapter.", where, first.OSIS))
	} else {
		*notes = append(*notes, fmt.Sprintf("Passage named in the video's %s.", where))
	}
	row.Ref = ptr(text)
	for _, r := range refs[1:] {
		if r != refs[0] {
			row.Cited = append(row.Cited, r)
		}
	}
}

// textPreacher reads a preacher out of "(Pastor Phil Morgan)": the name,
// without the honorific. Anything else in the text is left unread.
func textPreacher(s string) string {
	if m := preacherRE.FindStringSubmatch(s); m != nil {
		return strings.TrimSpace(m[1])
	}
	return ""
}

// passageRE finds a passage in a text: a book as passage.BookOSIS reads it
// (full name, "Psalm", "Song of Songs" or a usual abbreviation, "2 Cor."), a
// chapter, and verses.
var passageRE = regexp.MustCompile(`(?i)\b(` + passage.BookNamePattern() + `)\.?\s+(\d{1,3})(?::(` + passage.NumberPattern + `))?(?:\s*[-–—]\s*(` + passage.NumberPattern + `)(?::(` + passage.NumberPattern + `))?)?\b`)

// placeRef writes a captured place (book, chapter, verse, end, end verse) as
// an OSIS reference the book table accepts, in its canonical form.
func placeRef(book, c1, v1, x, y string) (string, error) {
	ref, err := passage.RangeOSIS(book, c1, v1, x, y)
	if err != nil {
		return "", err
	}
	r, err := passage.Parse(ref)
	if err != nil {
		return "", err
	}
	return r.OSIS, nil
}

// textPassages finds the passages a text names ("Genesis 18:16-33", "Psalm
// 23", "Mark 6:35–44") as OSIS references, in the order they occur, and lists
// separately the ones the book table refuses ("Romans 99:1"). A number with
// no book before it is not read.
func textPassages(s string) (refs, bad []string) {
	for _, m := range passageRE.FindAllStringSubmatch(s, -1) {
		book, _ := passage.BookOSIS(m[1])
		ref, err := placeRef(book, m[2], m[3], m[4], m[5])
		if err != nil {
			bad = append(bad, strings.TrimSpace(m[0]))
			continue
		}
		dup := false
		for _, have := range refs {
			dup = dup || have == ref
		}
		if !dup {
			refs = append(refs, ref)
		}
	}
	return refs, bad
}
