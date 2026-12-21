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

// maxUnconfirmedPct is the share of the file's rows that the playlists'
// answers may leave in doubt before the run is refused: the refresh script's
// REFRESH_MAX_DROP_PCT, which is 2. It is the rule tools/brookfield-youtube
// holds (see its doubts.go): a video the playlists give as "Deleted video" or
// no longer list is asked about by videos.list, dropped when that confirms it
// gone and kept, with its old row, when it is still public.
const maxUnconfirmedPct = 2

// Held is the rows the file holds now, by video id.
type Held map[string]sources.Row

// ReadHeld reads rows.jsonl as it is; a file that is not there holds none and
// a line that cannot be read is an error.
func ReadHeld(path string) (Held, error) {
	h := Held{}
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return h, nil
	}
	if err != nil {
		return nil, err
	}
	for i, line := range bytes.Split(b, []byte("\n")) {
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		var r sources.Row
		if err := json.Unmarshal(line, &r); err != nil {
			return nil, fmt.Errorf("%s:%d: %v (its rows could not be kept)", path, i+1, err)
		}
		if id := strings.TrimPrefix(r.URL, watchURL); r.URL != id && id != "" {
			h[id] = r
		} else if r.ID != "" {
			h[r.ID] = r
		}
	}
	return h, nil
}

// Doubted lists, sorted, the videos the playlists' answers leave in doubt:
// each entry answered as a private or deleted video (the API gives no title),
// and each video the file holds that no playlist lists.
func Doubted(series []SeriesItems, h Held) []string {
	listed := map[string]bool{}
	set := map[string]bool{}
	for _, s := range series {
		for _, it := range s.Items {
			if it.VideoID == "" {
				continue
			}
			listed[it.VideoID] = true
			if privateRE.MatchString(strings.TrimSpace(it.Title)) {
				set[it.VideoID] = true
			}
		}
	}
	// A video with another entry that names it is not in doubt.
	for _, s := range series {
		for _, it := range s.Items {
			if it.VideoID != "" && !privateRE.MatchString(strings.TrimSpace(it.Title)) {
				delete(set, it.VideoID)
			}
		}
	}
	for id := range h {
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
	// Unconfirmed: the videos videos.list still returns as public.
	Unconfirmed []string
	// Retained: the old rows of those, kept as they were.
	Retained []sources.Row
	// Deleted: the held rows dropped because videos.list confirms the video
	// gone (no such video, or a status that is not public).
	Deleted int
}

// Judge asks videos.list about each doubted video.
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
		row, held := h[id]
		if !public[id] {
			if held {
				d.Deleted++
			}
			continue
		}
		d.Unconfirmed = append(d.Unconfirmed, id)
		if held {
			d.Retained = append(d.Retained, row)
		}
	}
	return d, nil
}

// Refusal is the error of a run whose answers leave in doubt more of the
// file's rows than maxUnconfirmedPct percent, or nil, with both counts.
// Confirmed deletions are not in the count.
func (d *Doubts) Refusal(h Held) error {
	n, total := len(d.Unconfirmed), len(h)
	if total == 0 || n*100 <= total*maxUnconfirmedPct {
		return nil
	}
	return fmt.Errorf("refused: the playlists' answers leave %d videos in doubt (private or deleted entries, or videos the file holds that no playlist lists, which videos.list still returns as public), more than %d%% of the %d rows the file holds; nothing was written", n, maxUnconfirmedPct, total)
}

// Apply puts the retained rows among the result's, by date, and sets the
// counts the report gives.
func (d *Doubts) Apply(res *Result) {
	res.Unconfirmed = d.Unconfirmed
	res.Deleted = d.Deleted
	res.Retained = len(d.Retained)
	sort.Slice(d.Retained, func(i, j int) bool { return d.Retained[i].ID < d.Retained[j].ID })
	for _, r := range d.Retained {
		at := len(res.Rows)
		if r.Date != nil {
			for i, x := range res.Rows {
				if x.Date != nil && *x.Date > *r.Date {
					at = i
					break
				}
			}
			if res.First == "" || *r.Date < res.First {
				res.First = *r.Date
			}
			if *r.Date > res.Last {
				res.Last = *r.Date
			}
		}
		res.Rows = append(res.Rows, sources.Row{})
		copy(res.Rows[at+1:], res.Rows[at:])
		res.Rows[at] = r
	}
}
