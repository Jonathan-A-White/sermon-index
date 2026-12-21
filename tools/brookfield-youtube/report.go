package main

import (
	"fmt"
	"regexp"
	"strings"
)

// Summary is the few lines the tool prints.
func (r *Result) Summary() string {
	return fmt.Sprintf("videos seen %d, sermons %d (%d with a preacher, %d with a passage, %d series), Morning RePhil %d, skipped %d, confirmed deleted %d, kept for lack of confirmation %d, dates %s to %s, quota used %d units\n",
		r.Seen, len(r.Rows), r.WithPreacher, r.WithPassage, r.SeriesRows, len(r.Rephil), len(r.Skipped), r.DeletedSermons+r.DeletedRephil, r.RetainedSermons+r.RetainedRephil, r.First, r.Last, r.Units)
}

// Markdown is REPORT.md: the numbers and what could not be sorted. It holds
// no key and nothing of a video's description.
func (r *Result) Markdown() string {
	var b strings.Builder
	w := func(format string, a ...any) { fmt.Fprintf(&b, format, a...) }
	w("# Brookfield First on YouTube: report\n\n<!-- toc: none -->\n\n")
	w("Written by `go run ./tools/brookfield-youtube` from the YouTube Data API v3 (channel %s); a re-run rewrites it. Only titles, dates, links, and a preacher or a passage where a title or description names one are kept: no video, audio, caption or description text.\n\n", r.Handle)
	w("## Counts\n\n")
	w("- Videos seen: %d (the entries of the channel's uploads playlist)\n", r.Seen)
	w("- Skipped: %d\n", len(r.Skipped))
	w("- Confirmed deleted, sermons dropped: %d\n", r.DeletedSermons)
	w("- Confirmed deleted, Morning RePhil dropped: %d\n", r.DeletedRephil)
	w("- Upcoming, taken out of the file, sermons: %d\n", r.UpcomingSermons)
	w("- Upcoming, taken out of the file, Morning RePhil: %d\n", r.UpcomingRephil)
	w("- Doubted and kept: %d (videos.list still returns them as public, so their old rows stay: sermons %d, Morning RePhil %d)\n", len(r.Unconfirmed), r.RetainedSermons, r.RetainedRephil)
	w("- Sermons: %d (every video that is not a Morning RePhil), in `rows.jsonl`\n", len(r.Rows))
	w("  - with a preacher: %d\n", r.WithPreacher)
	w("  - with a passage: %d (series among them: %d, each a text over more than 3 chapters, kept with its first chapter and matched by no passage)\n", r.WithPassage, r.SeriesRows)
	w("  - with neither: %d\n", r.neither())
	w("- Morning RePhil episodes: %d, in `data/morning-rephil.jsonl`\n", len(r.Rephil))
	w("- Date range: %s to %s\n", r.First, r.Last)
	w("- Quota used: %d units (channels.list, playlistItems.list and videos.list, 1 unit a call; the daily allowance is 10,000)\n\n", r.Units)

	w("## Dates\n\n")
	w("A row's date is the day its title prints (\"August 23, 2020\"), which is the Sunday of the service: %d rows. The others carry the day YouTube published the video on the clock in New York (YouTube gives the instant in UTC, so an evening upload would otherwise be a day late). A sermon with no printed date that was published on a Monday (New York) is dated the Sunday before, the day of the service: %d rows. A Morning RePhil episode is dated by the day its title prints, else the day it went live (its stream's start), else the day it was published.\n\n", r.TitleDates, r.MondayDates)
	if len(r.NoVideoSundays) == 0 {
		w("Every Sunday of the year (to the newest sermon) has a sermon row.\n\n")
	} else {
		w("Sundays of the newest sermon's year with no sermon row, so no video on the channel (the series skipped them): %s.\n\n", strings.Join(r.NoVideoSundays, ", "))
	}

	w("## What was not sorted\n\n")
	w("- **Videos kept with no passage and no preacher: %d.** Most are whole services (\"Online Service | October 25, 2026\") whose title and description name neither. They are listed by title and date, found by search, and matched by no passage.\n", r.neither())
	w("- **Videos with a passage but no preacher: %d; with a preacher but no passage: %d.**\n", r.WithPassage-r.both(), r.WithPreacher-r.both())
	w("- **Descriptions that print a sermon title: %d.** The title of the sermon is not kept (the story keeps only the video's own title, and the licence note keeps description text out); the preacher and the passage beside it are.\n", r.DescriptionTitles)
	w("- **Passages the book table refuses: %d**", len(r.BadRefs))
	if len(r.BadRefs) == 0 {
		w(".\n")
	} else {
		w(" (the video is kept without that passage):\n")
		for _, x := range r.BadRefs {
			w("  - `%s`: %q\n", x.ID, x.Text)
		}
	}
	w("- **Entries skipped: %d**", len(r.Skipped))
	if len(r.Skipped) == 0 {
		w(" (none was private, deleted or listed twice).\n")
	} else {
		w(":\n")
		for _, x := range r.Skipped {
			w("  - `%s` %q: %s\n", x.ID, x.Title, x.Why)
		}
	}
	w("- **Upcoming livestreams left out: %d**", len(r.Upcoming))
	if len(r.Upcoming) == 0 {
		w(".\n")
	} else {
		w(" (scheduled, not begun: no episode, row or number until the stream has started):\n")
		for _, x := range r.Upcoming {
			w("  - `%s` %q: upcoming, scheduled for %s\n", x.ID, x.Title, x.Scheduled)
		}
	}
	w("- **Morning RePhil episodes whose title carries no number: %d**", len(r.Unnumbered))
	if len(r.Unnumbered) == 0 {
		w(".\n")
	} else {
		counted := map[string]bool{}
		for _, id := range r.Counted {
			counted[id] = true
		}
		w(". Each is **counted**: the next after the highest number a title prints among the episodes published before it, Subsplash's own lines (the share link in the file, from the series page `subsplash-notes browse` reads) counted with the rest (or, with none before it, its place in publish order, 1 being the oldest). Only a number a title prints is kept: a counted number is counted again each run, on a line with a share link too, and `browse` counts by the same rule (`internal/rephilnum`), so check it against the series:\n")
		for _, id := range r.Unnumbered {
			n := 0
			for _, x := range r.Rephil {
				if strings.HasSuffix(x.URL, "="+id) {
					n = x.Number
				}
			}
			if counted[id] {
				w("  - `%s`: number %d, counted\n", id, n)
			} else {
				w("  - `%s`: number %d, Subsplash's\n", id, n)
			}
		}
	}
	if gaps := r.missingNumbers(); len(gaps) > 0 {
		w("- **Morning RePhil numbers missing between the lowest and the highest:** %v.\n", gaps)
	}
	if len(r.RepeatedNumbers) > 0 {
		w("- **Morning RePhil numbers carried by two or more videos:** %v.\n", r.RepeatedNumbers)
	}
	r.listMarkdown(w)
	w("\n## Terms\n\nSee `source.toml`: YouTube's API Services Developer Policies let a client keep public API data for 30 calendar days and then require it to be deleted or refreshed, so this list has to be regenerated at least every 30 days.\n")
	return b.String()
}

// listMarkdown is the section on the church's own list: what it set on the
// rows, what it could not match, and the sermons it could not pin down.
func (r *Result) listMarkdown(w func(string, ...any)) {
	m := r.Merge
	if m == nil {
		return
	}
	w("\n## The church's list\n\n")
	w("%s\n\n", listParagraph)
	w("%s", m.countsMarkdown())
	w("- Unsure, left out of the list and never merged: %d", len(m.Unsure))
	if len(m.Unsure) == 0 {
		w(".\n")
	} else {
		w(":\n")
		for _, u := range m.Unsure {
			w("  - %s\n", u)
		}
	}
}

func (r *Result) both() int {
	n := 0
	for _, x := range r.Rows {
		if x.Ref != nil && x.Preacher != nil {
			n++
		}
	}
	return n
}

func (r *Result) neither() int {
	n := 0
	for _, x := range r.Rows {
		if x.Ref == nil && x.Preacher == nil {
			n++
		}
	}
	return n
}

// SourceTOML is source.toml. It is written by the tool, with the counts of
// this run in its comments, so a re-run rewrites it too.
func (r *Result) SourceTOML() string {
	var listComment, listNote string
	if m := r.Merge; m != nil {
		listComment = "\n" + listCommentText(m)
		listNote = "\n" + listNoteText(m)
	}
	return fmt.Sprintf(`# Brookfield First (Brookfield Assembly of God, Brookfield CT), %[1]d sermon
# videos of its YouTube channel %[2]s, written by
#
#   YOUTUBE_API_KEY="$(mw secrets get youtube_api_key)" go run ./tools/brookfield-youtube
#
# from YouTube's official Data API (v3): channels.list, playlistItems.list and videos.list
# (the live details of every video: an upcoming stream is left out), public metadata only, with a key. This file is rewritten by every run; edit
# the tool, not the file. Nothing is downloaded: no video, no audio, no caption.
#
# What the tool counted (REPORT.md lists what it could not sort):
#   %[3]d videos seen, %[1]d sermons, %[4]d with a preacher, %[5]d with a passage
#   (%[6]d of them series, matched by no passage), %[7]d Morning RePhil episodes
#   (in data/morning-rephil.jsonl, not here), dates %[8]s to %[9]s.%[10]s
#
# The licence below was read on 2026-11-09 at the address in terms_url
# (YouTube API Services Developer Policies, section III.E, "Handling YouTube
# Data and Content", the page last updated 2026-11-06 UTC). The same sentences,
# word for word:

id = "brookfield-first"
name = "Brookfield First's sermons (Subsplash)"
kind = "sermons"

licence = """
API Clients may temporarily store limited amounts of Non-Authorized Data for as long as is necessary for the purposes of the API Client but not longer than 30 calendar days. As in section (III.E.4.c) immediately above, this means that after 30 calendar days, the API Client must either delete or refresh the stored data.
Aside from the permissions and rights granted in this section, you and your API Clients have no further permissions or rights to API Data, including to temporarily stored API Data."""

licence_note = """
Read by the official YouTube Data API v3 with a Google API key (the Governor's, restricted to that API), which allows reading a channel's public metadata. The index keeps only titles, dates, the preacher and the passage where a video's title or description names one, and the YouTube watch link; never video, audio, a caption, or description text beyond a preacher's name and a passage. YouTube's terms bind the videos the links open, not these rows.
WATCH THE 30 DAYS: the Developer Policies quoted above allow public API data to be kept for 30 calendar days and then require it to be deleted or refreshed, so this list is to be regenerated by the tool at least every 30 days. A copy that cannot be refreshed (an offline bundle) is the Governor's to decide on. Brookfield First's own site (Subsplash) forbids automated download in its terms and was read by no tool, apart from the Governor's own signed-in account, which tools/subsplash-notes reads through his browser, one page at a time, at a polite pace and at his account's risk, on his word (docs/operations.md).%[11]s"""

credit = "Brookfield First (Brookfield Assembly of God), Brookfield CT"
homepage = "https://subsplash.com/u/brookfieldfirst/media"
terms_url = "https://developers.google.com/youtube/terms/developer-policies"
added = 2026-11-09
on_by_default = false

# These are the sermons of one church, preached at Brookfield First, so a row
# that names no preacher is shown as the church's. Never written into a row's
# preacher.
by = "Brookfield First Assembly of God"
`, len(r.Rows), r.Handle, r.Seen, r.WithPreacher, r.WithPassage, r.SeriesRows, len(r.Rephil), r.First, r.Last, listComment, listNote)
}

// The sentences about the church's list that source.toml carries, and
// REPORT.md's counts, are written here so that MergeRowsFile can bring them to
// the new counts without a run of the API.

func listCommentText(m *Merge) string {
	return fmt.Sprintf("#   %d of them carry the title, preacher and passage of the church's own list\n#   (passages.tsv, merged by date; see REPORT.md).", m.Merged)
}

func listNoteText(m *Merge) string {
	notes := ""
	if m.FromNotes > 0 {
		notes = fmt.Sprintf(" The title and passage of %d of them are those of the sermon notes the church's app mailed the Governor (tools/subsplash-notes), written to the list by tools/subsplash-links --read-notes.", m.FromNotes)
	}
	terms := "No tool read the app, so Subsplash's terms on automated reading are not engaged."
	if m.FromBrowse > 0 {
		notes += fmt.Sprintf(" The title, preacher or passage of %d of them were read from the app through the Governor's own signed-in browser, at a polite pace, on his word and at his account's risk (tools/subsplash-notes inventory), and written to the list by inventory-fill.", m.FromBrowse)
		terms = "Apart from those read through his browser, no tool read the app."
	}
	return fmt.Sprintf("The title, preacher and passage of %d rows come instead from the church's own list of its sermons, sources/brookfield-first/passages.tsv, matched to the videos by date: %d typed by hand from screenshots of the church's app that the Governor took, and %d from messages the Governor sent, each read by him in the church's app (these are sermons that have no notes)."+notes+" "+terms+" The Governor shows the list to the pastor and removes it on an objection. It holds no YouTube data, so the 30 days do not bind it.", m.Merged, m.Merged-m.FromMessages-m.FromNotes-m.FromBrowse, m.FromMessages)
}

// countsMarkdown is the counts of REPORT.md's section on the list, up to the
// line on the unsure sermons.
func (m *Merge) countsMarkdown() string {
	var b strings.Builder
	w := func(f string, a ...any) { fmt.Fprintf(&b, f, a...) }
	w("- Entries in the list: %d\n", m.Entries)
	w("- Merged into a row: %d\n", m.Merged)
	w("- Of them from the Governor's messages: %d\n", m.FromMessages)
	if m.FromNotes > 0 {
		w("- Of them from the notes mails: %d\n", m.FromNotes)
	}
	if m.FromBrowse > 0 {
		w("- Of them from the church's app, through the Governor's browser: %d\n", m.FromBrowse)
	}
	if m.Counted {
		w("- Rows with a preacher: %d of %d. The mails name no speaker and the YouTube titles and descriptions name none beyond those already read, so the other %d have none; nothing is guessed from who usually preaches:\n", m.RowsPreacher, m.RowsPreacher+len(m.NoPreacher), len(m.NoPreacher))
		for _, x := range m.NoPreacher {
			w("  - %s\n", x)
		}
	}
	w("- Not merged: %d", len(m.Problems))
	if len(m.Problems) == 0 {
		w(".\n")
	} else {
		w(":\n")
		for _, p := range m.Problems {
			w("  - %s %q (%s, %s): %s\n", p.Entry.Date, p.Entry.Title, p.Entry.Speaker, p.Entry.Passage, p.Why)
		}
	}
	return b.String()
}

var (
	commentRE    = regexp.MustCompile(`#   \d+ of them carry the title, preacher and passage of the church's own list\n#   \(passages\.tsv, merged by date; see REPORT\.md\)\.`)
	noteRE       = regexp.MustCompile(`(?s)The title, preacher and passage of \d+ rows come instead from the church's own list.*?the 30 days do not bind it\.`)
	headCountsRE = regexp.MustCompile(`(sermons, )\d+ with a preacher, \d+ with a passage\n#   \(\d+ of them series`)
	repCountsRE  = regexp.MustCompile(`(  - with a preacher: )\d+(\n  - with a passage: )\d+( \(series among them: )\d+((?s:.*?\n  - with neither: ))\d+`)
	repNeitherRE = regexp.MustCompile(`(no passage and no preacher: )\d+(\.\*\*)`)
	repSplitRE   = regexp.MustCompile(`(with a passage but no preacher: )\d+(; with a preacher but no passage: )\d+(\.)`)
	countsRE     = regexp.MustCompile(`(?s)- Entries in the list: \d+\n.*?(- Unsure, left out)`)
)

// renewSourceTOML sets the two sentences about the list in source.toml to the
// counts of m.
func renewSourceTOML(s string, m *Merge) string {
	if m.Counted {
		s = headCountsRE.ReplaceAllString(s, fmt.Sprintf("${1}%d with a preacher, %d with a passage\n#   (%d of them series", m.RowsPreacher, m.RowsPassage, m.RowsSeries))
	}
	s = commentRE.ReplaceAllLiteralString(s, listCommentText(m))
	return noteRE.ReplaceAllLiteralString(s, listNoteText(m))
}

// renewReport sets the counts of REPORT.md's section on the list to m's.
func renewReport(s string, m *Merge) string {
	s = paragraphRE.ReplaceAllLiteralString(s, listParagraph)
	if m.Counted {
		s = repCountsRE.ReplaceAllString(s, fmt.Sprintf("${1}%d${2}%d${3}%d${4}%d", m.RowsPreacher, m.RowsPassage, m.RowsSeries, m.RowsNeither))
		s = repNeitherRE.ReplaceAllString(s, fmt.Sprintf("${1}%d${2}", m.RowsNeither))
		s = repSplitRE.ReplaceAllString(s, fmt.Sprintf("${1}%d${2}%d${3}", m.RowsPassage-m.RowsBoth, m.RowsPreacher-m.RowsBoth))
	}
	return countsRE.ReplaceAllString(s, strings.ReplaceAll(m.countsMarkdown(), "$", "$$")+"$1")
}

// listParagraph opens REPORT.md's section on the church's list.
const listParagraph = "`passages.tsv` is the church's own list of its sermons (series, Sunday, title, speaker, passage), typed by hand from screenshots of the church's app that the Governor took, or (the lines with a `row`) copied from a message in which he gave a sermon's title, date, preacher and passage as he read them in the app, for a sermon that has no notes; no tool reads the app. Each entry is matched to the one YouTube row of its date (a line with a `row` to that row, which tools/subsplash-links found within a day of the date), and that row takes the sermon's title, its preacher and its passage and keeps its watch link. An entry that cannot be matched to exactly one row, or whose passage the book table refuses, is named here and changes nothing; nothing is guessed."

var paragraphRE = regexp.MustCompile("(?s)`passages\\.tsv` is the church's own list of its sermons.*?nothing is guessed\\.")

// missingNumbers are the numbers between the lowest and the highest of the
// episodes that no episode carries.
func (r *Result) missingNumbers() []int {
	have := map[int]bool{}
	lo, hi := 0, 0
	for _, x := range r.Rephil {
		have[x.Number] = true
		if lo == 0 || x.Number < lo {
			lo = x.Number
		}
		if x.Number > hi {
			hi = x.Number
		}
	}
	var out []int
	for n := lo; n <= hi; n++ {
		if lo > 0 && !have[n] {
			out = append(out, n)
		}
	}
	return out
}
