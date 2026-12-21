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

// The 2026-12-21 file listed and numbered two livestreams that had not
// happened: #482 vz5jGes6Xcc starts 2026-12-25T15:00Z and #483 lqeqmwixWss
// 2026-12-28T15:00Z (both length 0), while a246pqcjWhM went live on the 21st.
// A video whose liveStreamingDetails has a scheduledStartTime and no
// actualStartTime is upcoming: no episode, no number, until it has started.

// liveAPI is a channel's uploads playlist and what videos.list says of each
// video: its live details by id (an id with none is an upload) and its
// privacy status (public unless listed in gone).
type liveAPI struct {
	t        *testing.T
	items    []liveItem
	gone     map[string]bool
	videoReq []string // the part= of each videos.list call
}

type liveItem struct {
	id, title, published string
	scheduled, actual    string // liveStreamingDetails; both empty for an upload
}

func (a *liveAPI) client() *Client {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/youtube/v3/channels":
			w.Write([]byte(`{"items":[{"contentDetails":{"relatedPlaylists":{"uploads":"UUlive"}}}]}`))
		case "/youtube/v3/playlistItems":
			var items []map[string]any
			for _, it := range a.items {
				items = append(items, map[string]any{
					"snippet":        map[string]any{"publishedAt": it.published, "title": it.title, "resourceId": map[string]any{"kind": "youtube#video", "videoId": it.id}},
					"contentDetails": map[string]any{"videoId": it.id, "videoPublishedAt": it.published},
				})
			}
			json.NewEncoder(w).Encode(map[string]any{"items": items})
		case "/youtube/v3/videos":
			part := r.URL.Query().Get("part")
			a.videoReq = append(a.videoReq, part)
			ids := strings.Split(r.URL.Query().Get("id"), ",")
			var out []map[string]any
			for _, it := range a.items {
				if a.gone[it.id] || !contains(ids, it.id) {
					continue
				}
				v := map[string]any{"id": it.id, "status": map[string]any{"privacyStatus": "public"}}
				if part == "liveStreamingDetails" && (it.scheduled != "" || it.actual != "") {
					d := map[string]any{}
					if it.scheduled != "" {
						d["scheduledStartTime"] = it.scheduled
					}
					if it.actual != "" {
						d["actualStartTime"] = it.actual
					}
					v["liveStreamingDetails"] = d
				}
				out = append(out, v)
			}
			json.NewEncoder(w).Encode(map[string]any{"items": out})
		default:
			http.NotFound(w, r)
		}
	}))
	a.t.Cleanup(srv.Close)
	return &Client{Base: srv.URL, Key: testKey, HTTP: srv.Client(), Gap: time.Nanosecond}
}

func contains(ids []string, id string) bool {
	for _, x := range ids {
		if x == id {
			return true
		}
	}
	return false
}

// the channel on 2026-12-21: #481 as it was, #484's video live today, and two
// streams scheduled for the 25th and the 28th, published on the 17th and 20th.
func decemberAPI(t *testing.T) *liveAPI {
	return &liveAPI{t: t, gone: map[string]bool{}, items: []liveItem{
		{id: "a246pqcjWhM", title: "Morning RePhil", published: "2026-12-21T13:00:00Z", scheduled: "2026-12-21T15:00:00Z", actual: "2026-12-21T15:00:08Z"},
		{id: "lqeqmwixWss", title: "Morning RePhil", published: "2026-12-20T13:00:00Z", scheduled: "2026-12-28T15:00:00Z"},
		{id: "vz5jGes6Xcc", title: "Morning RePhil", published: "2026-12-17T13:00:00Z", scheduled: "2026-12-25T15:00:00Z"},
		{id: "MznqGO5oI2U", title: "Morning RePhil #481", published: "2026-11-30T13:00:00Z", actual: "2026-11-30T14:00:00Z"},
	}}
}

type liveRig struct{ out, rephil, report string }

func newLiveRig(t *testing.T) liveRig {
	dir := t.TempDir()
	out := filepath.Join(dir, "sources", "brookfield-first")
	return liveRig{out, filepath.Join(dir, "data", "morning-rephil.jsonl"), filepath.Join(out, "REPORT.md")}
}

func (g liveRig) run(t *testing.T, a *liveAPI) (string, error) {
	t.Helper()
	var stdout bytes.Buffer
	err := run(context.Background(), a.client(), "@BrookfieldFirst", g.out, g.rephil, g.report, "", &stdout)
	return stdout.String(), err
}

func (g liveRig) read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// numbers is the episodes file as video id -> "number date".
func (g liveRig) numbers(t *testing.T) map[string]string {
	rows, err := ReadRephil(g.rephil)
	if err != nil {
		t.Fatal(err)
	}
	m := map[string]string{}
	for _, r := range rows {
		m[strings.TrimPrefix(r.URL, watchURL)] = fmt.Sprintf("%d %s", r.Number, r.Date)
	}
	return m
}

// AC 1: an episode with a scheduledStartTime and no actualStartTime is not
// in the file, takes no number, and REPORT.md lists it as upcoming with its
// time; once it has started the next run adds it with that day's date and the
// next number.
func TestRunLeavesAnUpcomingEpisodeOutUntilItHasStarted(t *testing.T) {
	g, a := newLiveRig(t), decemberAPI(t)
	if _, err := g.run(t, a); err != nil {
		t.Fatal(err)
	}
	got := g.numbers(t)
	if len(got) != 2 || got["MznqGO5oI2U"] != "481 2026-11-30" || got["a246pqcjWhM"] != "482 2026-12-21" {
		t.Errorf("episodes %v, want only #481 and a246pqcjWhM as 482 (2026-12-21)", got)
	}
	rep := g.read(t, g.report)
	for _, want := range []string{"vz5jGes6Xcc", "2026-12-25T15:00:00Z", "lqeqmwixWss", "2026-12-28T15:00:00Z", "pcoming"} {
		if !strings.Contains(rep, want) {
			t.Errorf("REPORT.md does not hold %q:\n%s", want, rep)
		}
	}
	if strings.Contains(rep, "missing") {
		t.Errorf("REPORT.md reports a gap in the numbers:\n%s", rep)
	}

	// The stream has started: it is an episode now, dated the day it began.
	for i := range a.items {
		if a.items[i].id == "vz5jGes6Xcc" {
			a.items[i].actual = "2026-12-25T15:00:05Z"
		}
	}
	if _, err := g.run(t, a); err != nil {
		t.Fatal(err)
	}
	got = g.numbers(t)
	if got["vz5jGes6Xcc"] != "483 2026-12-25" || got["a246pqcjWhM"] != "482 2026-12-21" || got["lqeqmwixWss"] != "" {
		t.Errorf("after it started: %v, want vz5jGes6Xcc as 483 2026-12-25 and lqeqmwixWss still out", got)
	}
}

// AC 2: an upload (no liveStreamingDetails at all) is still an episode, dated
// by the day it was published, and a sermon upload is still a row.
func TestRunKeepsAnUploadedVideo(t *testing.T) {
	g := newLiveRig(t)
	a := &liveAPI{t: t, gone: map[string]bool{}, items: []liveItem{
		{id: "uploadRephi", title: "Morning RePhil #490", published: "2026-12-14T13:00:00Z"},
		{id: "uploadSermon", title: "Online Service | December 13, 2026", published: "2026-12-14T13:00:00Z"},
	}}
	if _, err := g.run(t, a); err != nil {
		t.Fatal(err)
	}
	if got := g.numbers(t); got["uploadRephi"] != "490 2026-12-14" {
		t.Errorf("episodes %v, want uploadRephi as 490 2026-12-14", got)
	}
	if rows := g.read(t, filepath.Join(g.out, "rows.jsonl")); !strings.Contains(rows, "uploadSermon") {
		t.Errorf("the sermon upload is not a row:\n%s", rows)
	}
}

// AC 3 (the tool): a file that already holds an upcoming video's line loses
// it on the next run, which is not refused, asks videos.list nothing about
// it, and counts nothing as deleted; REPORT.md says how many lines it took
// out, for scripts/refresh-brookfield.sh.
func TestRunTakesAnUpcomingVideosLineOutWithoutCallingItDeleted(t *testing.T) {
	g, a := newLiveRig(t), decemberAPI(t)
	// Many sermons, so a 2% refusal would show: one of 50 is 2%, two are over.
	for i := 0; i < 48; i++ {
		d := time.Date(2026, 1, 4, 16, 0, 0, 0, time.UTC).AddDate(0, 0, 7*i)
		a.items = append(a.items, liveItem{id: fmt.Sprintf("sermon%05d", i), title: fmt.Sprintf("Sermon %d | The Word", i), published: d.Format(time.RFC3339)})
	}
	a.items = append(a.items,
		liveItem{id: "upcomingSrv", title: "Online Service | December 27, 2026", published: "2026-12-20T13:00:00Z", scheduled: "2026-12-27T15:00:00Z"})
	if err := os.MkdirAll(filepath.Dir(g.rephil), 0o755); err != nil {
		t.Fatal(err)
	}
	// The files as the 12-21 refresh left them: 482 and 483 are the streams.
	old := `{"number":481,"title":"Morning RePhil #481","date":"2026-11-30","url":"https://www.youtube.com/watch?v=MznqGO5oI2U"}
{"number":482,"title":"Morning RePhil","date":"2026-12-17","url":"https://www.youtube.com/watch?v=vz5jGes6Xcc"}
{"number":483,"title":"Morning RePhil","date":"2026-12-20","url":"https://www.youtube.com/watch?v=lqeqmwixWss"}
{"number":484,"title":"Morning RePhil","date":"2026-12-21","url":"https://www.youtube.com/watch?v=a246pqcjWhM"}
`
	if err := os.WriteFile(g.rephil, []byte(old), 0o644); err != nil {
		t.Fatal(err)
	}
	// First run with the upcoming sermon already a row: make the file hold it.
	rowsPath := filepath.Join(g.out, "rows.jsonl")
	if err := os.MkdirAll(g.out, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(rowsPath, []byte(`{"id":"upcomingSrv","title":"Online Service | December 27, 2026","url":"https://www.youtube.com/watch?v=upcomingSrv","kind":"link","date":"2026-12-27"}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := g.run(t, a); err != nil {
		t.Fatalf("the run was refused: %v", err)
	}
	got := g.numbers(t)
	if len(got) != 2 || got["a246pqcjWhM"] != "482 2026-12-21" {
		t.Errorf("episodes %v, want #481 and a246pqcjWhM as 482", got)
	}
	if rows := g.read(t, rowsPath); strings.Contains(rows, "upcomingSrv") {
		t.Errorf("the upcoming sermon's row stays:\n%s", rows)
	}
	rep := g.read(t, g.report)
	for _, want := range []string{
		"- Confirmed deleted, sermons dropped: 0\n",
		"- Confirmed deleted, Morning RePhil dropped: 0\n",
		"- Upcoming, taken out of the file, sermons: 1\n",
		"- Upcoming, taken out of the file, Morning RePhil: 2\n",
	} {
		if !strings.Contains(rep, want) {
			t.Errorf("REPORT.md lacks %q:\n%s", want, rep)
		}
	}
	for _, p := range a.videoReq {
		if p == "status" {
			t.Errorf("videos.list was asked for a status, so a video was doubted: %v", a.videoReq)
		}
	}
}

// An upcoming video never takes a number a later one is given (the first run
// of the story's file: 482 and 483 are for the streams that have begun).
func TestBuildLeavesAnUpcomingVideoOutOfTheNumbering(t *testing.T) {
	res := Build([]Item{
		{VideoID: "MznqGO5oI2U", Title: "Morning RePhil #481", Published: "2026-11-30T13:00:00Z"},
		{VideoID: "vz5jGes6Xcc", Title: "Morning RePhil", Published: "2026-12-17T13:00:00Z", Scheduled: "2026-12-25T15:00:00Z"},
		{VideoID: "a246pqcjWhM", Title: "Morning RePhil", Published: "2026-12-21T13:00:00Z", Started: "2026-12-21T15:00:08Z", Scheduled: "2026-12-21T15:00:00Z"},
	})
	if len(res.Rephil) != 2 || res.Rephil[1].Number != 482 {
		t.Errorf("episodes %+v, want #481 then a246pqcjWhM as 482", res.Rephil)
	}
	if len(res.Upcoming) != 1 || res.Upcoming[0].ID != "vz5jGes6Xcc" || res.Upcoming[0].Scheduled != "2026-12-25T15:00:00Z" {
		t.Errorf("upcoming %+v, want vz5jGes6Xcc", res.Upcoming)
	}
}
