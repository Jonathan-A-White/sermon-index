package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"sort"
	"strings"

	"github.com/Jonathan-A-White/sermon-index/internal/sources"
)

// maxUnconfirmedPct is the share of the file's rows (rows.jsonl and
// morning-rephil.jsonl, as they stand) that the playlist's answer may leave
// in doubt before the run is refused: scripts/refresh-brookfield.sh's
// REFRESH_MAX_DROP_PCT, which is 2.
const maxUnconfirmedPct = 2

// Held is what the files hold now, by video id: the rows a video that goes
// missing from the playlist's answer could keep.
type Held struct {
	Sermons map[string]sources.Row
	Rephil  map[string]RephilRow
}

// Len is the number of rows held.
func (h Held) Len() int { return len(h.Sermons) + len(h.Rephil) }

// videoIDOf is the video a row's watch link names.
func videoIDOf(u string) string {
	if !strings.HasPrefix(u, watchURL) {
		return ""
	}
	return strings.TrimPrefix(u, watchURL)
}

// ReadHeld reads the sermon rows at rowsPath (as they are, every field) and
// takes the Morning RePhil episodes that have a url from kept. A rows file
// that is not there holds none; a line that cannot be read is an error.
func ReadHeld(rowsPath string, kept []RephilRow) (Held, error) {
	h := Held{Sermons: map[string]sources.Row{}, Rephil: map[string]RephilRow{}}
	for _, k := range kept {
		if id := videoIDOf(k.URL); id != "" {
			h.Rephil[id] = k
		}
	}
	b, err := os.ReadFile(rowsPath)
	if errors.Is(err, fs.ErrNotExist) {
		return h, nil
	}
	if err != nil {
		return h, err
	}
	for i, line := range bytes.Split(b, []byte("\n")) {
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		var r sources.Row
		if err := json.Unmarshal(line, &r); err != nil {
			return h, fmt.Errorf("%s:%d: %v (its rows could not be kept)", rowsPath, i+1, err)
		}
		id := videoIDOf(r.URL)
		if id == "" {
			id = r.ID
		}
		if id != "" {
			h.Sermons[id] = r
		}
	}
	return h, nil
}

// Doubted lists, sorted, the videos the playlist's answer leaves in doubt:
// each entry answered as a private or deleted video (the API gives no title),
// and each video the files hold that the answer does not list at all.
func Doubted(items []Item, h Held) []string {
	listed := map[string]bool{}
	set := map[string]bool{}
	for _, it := range items {
		if it.VideoID == "" {
			continue
		}
		listed[it.VideoID] = true
		if privateTitle.MatchString(strings.TrimSpace(it.Title)) {
			set[it.VideoID] = true
		}
	}
	for id := range h.Sermons {
		if !listed[id] {
			set[id] = true
		}
	}
	for id := range h.Rephil {
		if !listed[id] {
			set[id] = true
		}
	}
	ids := make([]string, 0, len(set))
	for id := range set {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

// Doubts is what videos.list said of the doubted videos.
type Doubts struct {
	// Unconfirmed: the videos videos.list still returns as public. A video
	// that has a row in the files keeps it (Retained); one that has none is
	// not in the list this run.
	Unconfirmed []string
	// Retained: the old rows kept, by kind.
	RetainedSermons []sources.Row
	RetainedRephil  []RephilRow
	// Confirmed deletions: the held rows dropped because videos.list returns
	// no such video, or returns it with a status that is not public.
	DeletedSermons, DeletedRephil int
}

// Judge asks videos.list about each doubted video and sorts it: gone (a held
// row is dropped and counted), or still public (a held row is kept).
func Judge(ctx context.Context, c *Client, ids []string, h Held) (*Doubts, error) {
	d := &Doubts{}
	if len(ids) == 0 {
		return d, nil
	}
	public, err := c.PublicIDs(ctx, ids)
	if err != nil {
		return nil, err
	}
	for _, id := range ids {
		sr, isSermon := h.Sermons[id]
		er, isRephil := h.Rephil[id]
		if !public[id] {
			if isSermon {
				d.DeletedSermons++
			}
			if isRephil {
				d.DeletedRephil++
			}
			continue
		}
		d.Unconfirmed = append(d.Unconfirmed, id)
		if isSermon {
			d.RetainedSermons = append(d.RetainedSermons, sr)
		}
		if isRephil {
			d.RetainedRephil = append(d.RetainedRephil, er)
		}
	}
	return d, nil
}

// Refusal is the error of a run whose playlist answer leaves in doubt more of
// the file's rows than maxUnconfirmedPct percent, or nil. It gives both
// counts. The check is the tool's own because it exits 0 on a short answer
// otherwise: on 2026-12-21 16:00Z 49 videos that were there came back as
// "Deleted video", 311 sermons were written for 359 and the refresh committed
// them. Confirmed deletions are not in the count: a channel may delete as
// many videos as it likes.
func (d *Doubts) Refusal(h Held) error {
	n, total := len(d.Unconfirmed), h.Len()
	if total == 0 || n*100 <= total*maxUnconfirmedPct {
		return nil
	}
	return fmt.Errorf("refused: the playlist's answer leaves %d videos in doubt (private or deleted entries, or videos the files hold that it does not list, which videos.list still returns as public), more than %d%% of the %d rows the files hold; nothing was written", n, maxUnconfirmedPct, total)
}

// Apply puts the retained rows into the result: a sermon row among those of
// its date, a Morning RePhil episode at the end (KeepRephil sorts them), and
// sets the counts the result keeps.
func (d *Doubts) Apply(res *Result) {
	res.Unconfirmed = d.Unconfirmed
	res.DeletedSermons, res.DeletedRephil = d.DeletedSermons, d.DeletedRephil
	res.RetainedSermons, res.RetainedRephil = len(d.RetainedSermons), len(d.RetainedRephil)
	sort.Slice(d.RetainedSermons, func(i, j int) bool { return d.RetainedSermons[i].ID < d.RetainedSermons[j].ID })
	for _, r := range d.RetainedSermons {
		at := len(res.Rows)
		if r.Date != nil {
			for i, x := range res.Rows {
				if x.Date != nil && *x.Date > *r.Date {
					at = i
					break
				}
			}
		}
		res.Rows = append(res.Rows, sources.Row{})
		copy(res.Rows[at+1:], res.Rows[at:])
		res.Rows[at] = r
	}
	res.Rephil = append(res.Rephil, d.RetainedRephil...)
	if len(d.RetainedSermons)+len(d.RetainedRephil) == 0 {
		return
	}
	res.recount()
	res.NoVideoSundays = sundaysWithNoRow(res.Rows)
	for _, r := range d.RetainedSermons {
		res.widen(r.Date)
	}
	for _, r := range d.RetainedRephil {
		res.widen(&r.Date)
	}
}

// widen moves First and Last out to include a date.
func (r *Result) widen(date *string) {
	if date == nil || *date == "" {
		return
	}
	if r.First == "" || *date < r.First {
		r.First = *date
	}
	if *date > r.Last {
		r.Last = *date
	}
}

// DropUpcoming counts the upcoming streams the files held a line of (a sermon
// row by its id, an episode by its url): the line is not written again, which
// is not a deletion, so it is counted apart from the confirmed ones.
func (r *Result) DropUpcoming(h Held) {
	for _, u := range r.Upcoming {
		if _, ok := h.Rephil[u.ID]; ok {
			r.UpcomingRephil++
		}
		if _, ok := h.Sermons[u.ID]; ok {
			r.UpcomingSermons++
		}
	}
}
