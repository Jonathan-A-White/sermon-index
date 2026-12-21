package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Jonathan-A-White/sermon-index/internal/sources"
)

// garbling answers as the fixtures' API does, except that each playlist entry
// of a video in garble is given as "Deleted video" (the 2026-12-21 fault of
// tools/brookfield-youtube's refresh), and that videos.list (part=status)
// returns the ids in public with the status "public" and no other.
type garbling struct {
	garble, public map[string]bool
	videoCalls     int
	itemCalls      int
	healed         bool // the garbled entries are right from the second call of a playlist's page on
	asked          map[string]int
	live           map[string]Live // videos.list part=liveStreamingDetails: id -> details; none for an upload
}

func (g *garbling) client(t *testing.T) *Client {
	var reqs []*http.Request
	fixtures := fakeAPI(t, &reqs)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/youtube/v3/videos":
			var items []map[string]any
			if r.URL.Query().Get("part") == "liveStreamingDetails" {
				for _, id := range strings.Split(r.URL.Query().Get("id"), ",") {
					if l, ok := g.live[id]; ok {
						d := map[string]any{}
						if l.Scheduled != "" {
							d["scheduledStartTime"] = l.Scheduled
						}
						if l.Actual != "" {
							d["actualStartTime"] = l.Actual
						}
						items = append(items, map[string]any{"id": id, "liveStreamingDetails": d})
					}
				}
				json.NewEncoder(w).Encode(map[string]any{"items": items})
				return
			}
			g.videoCalls++
			for _, id := range strings.Split(r.URL.Query().Get("id"), ",") {
				if g.public[id] {
					items = append(items, map[string]any{"id": id, "status": map[string]any{"privacyStatus": "public"}})
				}
			}
			json.NewEncoder(w).Encode(map[string]any{"items": items})
		case "/youtube/v3/playlistItems":
			g.itemCalls++
			if g.asked == nil {
				g.asked = map[string]int{}
			}
			g.asked[r.URL.RawQuery]++
			again := g.asked[r.URL.RawQuery] > 1
			req, _ := http.NewRequest(http.MethodGet, fixtures.URL+r.URL.RequestURI(), nil)
			req.Header.Set("X-Goog-Api-Key", testKey)
			resp, err := fixtures.Client().Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			b, _ := io.ReadAll(resp.Body)
			if resp.StatusCode != 200 {
				w.WriteHeader(resp.StatusCode)
				w.Write(b)
				return
			}
			var page map[string]any
			if err := json.Unmarshal(b, &page); err != nil {
				t.Fatal(err)
			}
			items, _ := page["items"].([]any)
			for _, x := range items {
				sn := x.(map[string]any)["snippet"].(map[string]any)
				id, _ := sn["resourceId"].(map[string]any)["videoId"].(string)
				if g.garble[id] && !(g.healed && again) {
					sn["title"] = "Deleted video"
					sn["description"] = ""
				}
			}
			json.NewEncoder(w).Encode(page)
		default:
			req, _ := http.NewRequest(r.Method, fixtures.URL+r.URL.RequestURI(), nil)
			req.Header.Set("X-Goog-Api-Key", testKey)
			resp, err := fixtures.Client().Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			w.WriteHeader(resp.StatusCode)
			io.Copy(w, resp.Body)
		}
	}))
	t.Cleanup(srv.Close)
	return newClient(srv)
}

func runAllen(t *testing.T, g *garbling, out string) (string, error) {
	t.Helper()
	var stdout bytes.Buffer
	err := run(context.Background(), g.client(t), testChannel, out, "", &stdout)
	return stdout.String(), err
}

// idsOfRows is the ids of the rows a first, honest run writes.
func idsOfRows(t *testing.T, out string) []string {
	t.Helper()
	var ids []string
	b, err := os.ReadFile(filepath.Join(out, "rows.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		var r sources.Row
		if err := json.Unmarshal([]byte(line), &r); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, r.ID)
	}
	return ids
}

// Entries the playlists give as "Deleted video" for videos that videos.list
// still returns are more than 2% of the file's rows: the tool exits non-zero
// with both counts and writes nothing.
func TestRunRefusesAShrunkList(t *testing.T) {
	out := t.TempDir()
	if _, err := runAllen(t, &garbling{}, out); err != nil {
		t.Fatal(err)
	}
	ids := idsOfRows(t, out)
	before, _ := os.ReadFile(filepath.Join(out, "rows.jsonl"))
	report, _ := os.ReadFile(filepath.Join(out, "REPORT.md"))

	g := &garbling{garble: map[string]bool{ids[3]: true, ids[4]: true}, public: map[string]bool{ids[3]: true, ids[4]: true}}
	stdout, err := runAllen(t, g, out)
	if err == nil {
		t.Fatalf("exit 0 though 2 of %d rows were skipped:\n%s", len(ids), stdout)
	}
	if !strings.Contains(err.Error(), "2 videos in doubt") || !strings.Contains(err.Error(), "18 rows") {
		t.Errorf("the error does not give both counts: %v", err)
	}
	if got, _ := os.ReadFile(filepath.Join(out, "rows.jsonl")); !bytes.Equal(got, before) {
		t.Error("rows.jsonl was written by a refused run")
	}
	if got, _ := os.ReadFile(filepath.Join(out, "REPORT.md")); !bytes.Equal(got, report) {
		t.Error("REPORT.md was written by a refused run")
	}
}

// A video videos.list does not return is dropped however many there are, and
// is its own count, in the summary and in REPORT.md (the refresh script reads
// the report).
func TestRunDropsConfirmedDeletionsAndCountsThem(t *testing.T) {
	out := t.TempDir()
	if _, err := runAllen(t, &garbling{}, out); err != nil {
		t.Fatal(err)
	}
	ids := idsOfRows(t, out)
	g := &garbling{garble: map[string]bool{ids[0]: true, ids[1]: true, ids[2]: true, ids[3]: true}}
	stdout, err := runAllen(t, g, out)
	if err != nil {
		t.Fatalf("4 confirmed deletions of 18 rows were refused: %v", err)
	}
	if got := idsOfRows(t, out); len(got) != 14 {
		t.Errorf("%d rows, want 14", len(got))
	}
	if !strings.Contains(stdout, "confirmed deleted 4") {
		t.Errorf("the summary does not give the 4 as their own count:\n%s", stdout)
	}
	rep, _ := os.ReadFile(filepath.Join(out, "REPORT.md"))
	if !strings.Contains(string(rep), "- Confirmed deleted, dropped: 4\n") {
		t.Errorf("REPORT.md does not say 4 confirmed deletions:\n%s", rep)
	}
}

// A page asked for again that comes back whole is taken: nothing is in doubt.
func TestPlaylistItemsAsksAgainForAPageWithDeletedVideoEntries(t *testing.T) {
	out := t.TempDir()
	if _, err := runAllen(t, &garbling{}, out); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(filepath.Join(out, "rows.jsonl"))
	ids := idsOfRows(t, out)
	g := &garbling{garble: map[string]bool{ids[0]: true, ids[1]: true}, healed: true}
	// Each page that has a garbled entry is asked for again, and is right then.
	if _, err := runAllen(t, g, out); err != nil {
		t.Fatalf("pages that were right the second time were refused: %v", err)
	}
	if got, _ := os.ReadFile(filepath.Join(out, "rows.jsonl")); !bytes.Equal(got, before) {
		t.Error("the rows changed though the second answers were whole")
	}
	// The fixtures list one private video of their own: that is the one call.
	if g.videoCalls != 1 {
		t.Errorf("videos.list was asked %d times, want 1 (the fixtures' private video alone)", g.videoCalls)
	}
}

// A doubted video videos.list still returns as public keeps its old row, and
// it is a "doubted and kept" count that is no deletion.
func TestJudgeKeepsTheOldRowOfAVideoThatIsStillPublic(t *testing.T) {
	mk := func(id, date string) sources.Row {
		return sources.Row{ID: id, Title: id, URL: watchURL + id, Date: &date}
	}
	h := Held{"keep": mk("keep", "2021-02-02"), "gone": mk("gone", "2021-03-03"), "other": mk("other", "2021-01-01")}
	g := &garbling{public: map[string]bool{"keep": true}}
	d, err := Judge(context.Background(), g.client(t), []string{"gone", "keep"}, h)
	if err != nil {
		t.Fatal(err)
	}
	if d.Deleted != 1 || len(d.Retained) != 1 || d.Retained[0].ID != "keep" || len(d.Unconfirmed) != 1 {
		t.Fatalf("judged %+v", d)
	}
	res := &Result{Rows: []sources.Row{mk("other", "2021-01-01"), mk("late", "2022-01-01")}}
	d.Apply(res)
	if len(res.Rows) != 3 || res.Rows[1].ID != "keep" {
		t.Errorf("rows after Apply: %+v", res.Rows)
	}
	if res.Deleted != 1 || res.Retained != 1 {
		t.Errorf("counts %d deleted, %d retained", res.Deleted, res.Retained)
	}
}

// A video of a playlist that is scheduled and has not begun (a
// scheduledStartTime and no actualStartTime) is no row until it has started;
// an upload with no liveStreamingDetails is. A file that holds its line loses
// it, and that is no deletion: videos.list is not asked about it (status) and
// REPORT.md counts it apart, for scripts/refresh-brookfield.sh.
func TestRunLeavesAnUpcomingStreamOutAndTakesItsOldLineOut(t *testing.T) {
	out := t.TempDir()
	if _, err := runAllen(t, &garbling{}, out); err != nil {
		t.Fatal(err)
	}
	ids := idsOfRows(t, out)
	if len(ids) < 3 {
		t.Fatalf("%d rows in the fixtures' run", len(ids))
	}
	up, started := ids[0], ids[1]
	g := &garbling{live: map[string]Live{
		up:      {Scheduled: "2026-12-30T01:00:00Z"},
		started: {Scheduled: "2026-12-16T01:00:00Z", Actual: "2026-12-16T01:00:09Z"},
	}}
	stdout, err := runAllen(t, g, out)
	if err != nil {
		t.Fatalf("the run was refused: %v", err)
	}
	got := idsOfRows(t, out)
	if len(got) != len(ids)-1 {
		t.Errorf("%d rows, want %d (the upcoming stream's line gone)", len(got), len(ids)-1)
	}
	for _, id := range got {
		if id == up {
			t.Errorf("the upcoming stream %s is a row", up)
		}
	}
	has := false
	for _, id := range got {
		has = has || id == started
	}
	if !has {
		t.Errorf("%s, which has started, is not a row", started)
	}
	rep, _ := os.ReadFile(filepath.Join(out, "REPORT.md"))
	for _, want := range []string{"- Confirmed deleted, dropped: 0\n", "- Upcoming, taken out of the file: 1\n", up, "2026-12-30T01:00:00Z"} {
		if !strings.Contains(string(rep), want) {
			t.Errorf("REPORT.md lacks %q:\n%s", want, rep)
		}
	}
	if !strings.Contains(stdout, "confirmed deleted 0") {
		t.Errorf("the summary:\n%s", stdout)
	}
	if g.videoCalls != 1 {
		t.Errorf("videos.list (status) was asked %d times, want 1 (the fixtures' private video alone)", g.videoCalls)
	}
}
