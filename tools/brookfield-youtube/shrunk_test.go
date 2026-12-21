package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// shrinkAPI is a channel of 100 sermons (v000 to v099, one a Sunday) and
// what playlistItems.list and videos.list say about them, for the runs that
// follow. A playlist entry is listed by id, with its title ("Deleted video"
// for the ones the API garbles); public is what videos.list returns by id: an
// id with no entry is a video the API does not return at all.
type shrinkAPI struct {
	t        *testing.T
	listed   []string          // the ids the playlist answers, in order
	garbled  map[string]bool   // listed ids answered as "Deleted video"
	public   map[string]string // videos.list: id -> privacyStatus; no key: not returned
	videoReq []string          // the part= of each videos.list call
	healed   bool              // the garbled entries are right from the second playlistItems call on
	pageReqs int               // playlistItems calls so far
}

func newShrinkAPI(t *testing.T) *shrinkAPI {
	a := &shrinkAPI{t: t, garbled: map[string]bool{}, public: map[string]string{}}
	for i := 0; i < 100; i++ {
		id := fmt.Sprintf("v%03d", i)
		a.listed = append(a.listed, id)
		a.public[id] = "public"
	}
	return a
}

// sermonDay is the day video i went up: a Sunday, 16:00 UTC.
func sermonDay(i int) string {
	return time.Date(2026, 1, 4, 16, 0, 0, 0, time.UTC).AddDate(0, 0, 7*i).Format(time.RFC3339)
}

func (a *shrinkAPI) serve() *Client {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/youtube/v3/channels":
			w.Write([]byte(`{"items":[{"contentDetails":{"relatedPlaylists":{"uploads":"UUshrink"}}}]}`))
		case "/youtube/v3/playlistItems":
			a.pageReqs++
			var items []map[string]any
			for _, id := range a.listed {
				var i int
				fmt.Sscanf(id, "v%d", &i)
				title, pub := fmt.Sprintf("Sermon %d | The Word", i), sermonDay(i)
				if a.garbled[id] && !(a.healed && a.pageReqs > 1) {
					title, pub = "Deleted video", "2026-12-21T16:00:00Z"
				}
				items = append(items, map[string]any{
					"snippet":        map[string]any{"publishedAt": pub, "title": title, "resourceId": map[string]any{"kind": "youtube#video", "videoId": id}},
					"contentDetails": map[string]any{"videoId": id, "videoPublishedAt": pub},
				})
			}
			json.NewEncoder(w).Encode(map[string]any{"items": items})
		case "/youtube/v3/videos":
			a.videoReq = append(a.videoReq, r.URL.Query().Get("part"))
			var items []map[string]any
			for _, id := range strings.Split(r.URL.Query().Get("id"), ",") {
				if st, ok := a.public[id]; ok {
					items = append(items, map[string]any{"id": id, "status": map[string]any{"privacyStatus": st}})
				}
			}
			json.NewEncoder(w).Encode(map[string]any{"items": items})
		default:
			http.NotFound(w, r)
		}
	}))
	a.t.Cleanup(srv.Close)
	return &Client{Base: srv.URL, Key: testKey, HTTP: srv.Client(), Gap: time.Nanosecond}
}

type shrinkRig struct {
	out, rephil, report string
}

func newShrinkRig(t *testing.T) shrinkRig {
	dir := t.TempDir()
	out := filepath.Join(dir, "sources", "brookfield-first")
	return shrinkRig{out, filepath.Join(dir, "data", "morning-rephil.jsonl"), filepath.Join(out, "REPORT.md")}
}

func (g shrinkRig) run(t *testing.T, a *shrinkAPI) (string, error) {
	t.Helper()
	var stdout bytes.Buffer
	err := run(context.Background(), a.serve(), "@BrookfieldFirst", g.out, g.rephil, g.report, "", &stdout)
	return stdout.String(), err
}

func (g shrinkRig) rows(t *testing.T) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(g.out, "rows.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func (g shrinkRig) baseline(t *testing.T) []byte {
	t.Helper()
	if _, err := g.run(t, newShrinkAPI(t)); err != nil {
		t.Fatal(err)
	}
	b := g.rows(t)
	if n := bytes.Count(b, []byte("\n")); n != 100 {
		t.Fatalf("the baseline has %d rows, want 100", n)
	}
	return b
}

// On 2026-12-21 16:00Z the API gave 49 entries of the playlist as "Deleted
// video", the tool skipped them, wrote 311 sermons for 359 and exited 0. When
// the videos are still there (videos.list returns them) and the entries it
// skips are more than 2% of the file's rows, it exits non-zero, says both
// counts, and writes nothing.
func TestRunRefusesAShrunkList(t *testing.T) {
	g := newShrinkRig(t)
	before := g.baseline(t)
	reportBefore, _ := os.ReadFile(g.report)

	a := newShrinkAPI(t)
	for _, id := range a.listed[40:45] { // 5 of 100 rows
		a.garbled[id] = true
	}
	stdout, err := g.run(t, a)
	if err == nil {
		t.Fatalf("exit 0 though 5 of 100 rows were skipped:\n%s", stdout)
	}
	for _, want := range []string{"5", "100"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the error does not give both counts (%s): %v", want, err)
		}
	}
	if !bytes.Equal(g.rows(t), before) {
		t.Error("rows.jsonl was written by a refused run")
	}
	if r, _ := os.ReadFile(g.report); !bytes.Equal(r, reportBefore) {
		t.Error("REPORT.md was written by a refused run")
	}
}

// Two entries of a hundred rows is under 2%: the run goes on, and each keeps
// its old row because videos.list still returns it.
func TestRunKeepsTheOldRowOfAVideoVideosListStillReturns(t *testing.T) {
	g := newShrinkRig(t)
	before := g.baseline(t)

	a := newShrinkAPI(t)
	a.garbled["v010"] = true                           // answered as "Deleted video"
	a.listed = append(a.listed[:20], a.listed[21:]...) // v020 left the playlist answer
	stdout, err := g.run(t, a)
	if err != nil {
		t.Fatalf("a run with 2 of 100 unconfirmed was refused: %v", err)
	}
	if !bytes.Equal(g.rows(t), before) {
		t.Errorf("the two videos videos.list returns did not keep their old rows:\n%s", stdout)
	}
	if !strings.Contains(stdout, "confirmed deleted 0") {
		t.Errorf("the summary does not say 0 confirmed deletions:\n%s", stdout)
	}
}

// A video videos.list does not return, or returns with a status that is not
// public, is dropped: the Governor's word, "If the video is truly deleted,
// don't we want to drop it?". Confirmed deletions are their own count, are
// not a refusal however many there are, and are in REPORT.md for the refresh
// script.
func TestRunDropsConfirmedDeletionsAndCountsThem(t *testing.T) {
	g := newShrinkRig(t)
	g.baseline(t)

	a := newShrinkAPI(t)
	// 12 of 100 are gone: v000 to v005 are listed as "Deleted video" and
	// videos.list does not return them, v006 to v008 left the playlist and are
	// not returned either, v009 to v011 are listed as "Deleted video" and
	// videos.list returns them with a status that is not public.
	for i := 0; i < 12; i++ {
		id := fmt.Sprintf("v%03d", i)
		switch {
		case i < 6:
			a.garbled[id] = true
			delete(a.public, id)
		case i < 9:
			delete(a.public, id)
		default:
			a.garbled[id] = true
			a.public[id] = "private"
		}
	}
	a.listed = append(append([]string{}, a.listed[:6]...), a.listed[9:]...)
	stdout, err := g.run(t, a)
	if err != nil {
		t.Fatalf("12 confirmed deletions were refused: %v", err)
	}
	if n := bytes.Count(g.rows(t), []byte("\n")); n != 88 {
		t.Errorf("%d rows, want 88 (100 less 12 deleted)", n)
	}
	if !strings.Contains(stdout, "confirmed deleted 12") {
		t.Errorf("the summary does not give the 12 as their own count:\n%s", stdout)
	}
	rep, _ := os.ReadFile(g.report)
	if !strings.Contains(string(rep), "- Confirmed deleted, sermons dropped: 12\n") {
		t.Errorf("REPORT.md does not say 12 confirmed deletions:\n%s", rep)
	}
}

// videos.list is asked about no video of a clean run, so a refresh that has
// nothing to doubt spends no extra unit.
func TestRunAsksVideosListOnlyAboutTheDoubtful(t *testing.T) {
	g := newShrinkRig(t)
	g.baseline(t)
	a := newShrinkAPI(t)
	if _, err := g.run(t, a); err != nil {
		t.Fatal(err)
	}
	for _, p := range a.videoReq {
		if strings.Contains(p, "status") {
			t.Errorf("videos.list asked for %q though no video was in doubt", p)
		}
	}
}

// A page that answers entries as "Deleted video" is asked for once more, and
// when the second answer has them the run is as if the first had never garbled
// them: no refusal, no skip, and no videos.list call about a doubted video
// (part=status; the call for live details is made for every video).
func TestUploadsAsksAgainForAPageWithDeletedVideoEntries(t *testing.T) {
	g := newShrinkRig(t)
	before := g.baseline(t)

	a := newShrinkAPI(t)
	for _, id := range a.listed[40:60] { // 20 of 100: far over 2%
		a.garbled[id] = true
	}
	a.healed = true
	stdout, err := g.run(t, a)
	if err != nil {
		t.Fatalf("a page that was right the second time was refused: %v", err)
	}
	if a.pageReqs != 2 {
		t.Errorf("%d playlistItems calls, want 2 (one, and one again)", a.pageReqs)
	}
	if !bytes.Equal(g.rows(t), before) {
		t.Errorf("the rows changed though the second answer was whole:\n%s", stdout)
	}
	for _, p := range a.videoReq {
		if strings.Contains(p, "status") {
			t.Errorf("videos.list was asked (%v) though the second answer had no doubt", a.videoReq)
		}
	}
}
