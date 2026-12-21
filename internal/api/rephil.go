package api

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strings"
)

// rephilRow is an episode of Morning RePhil, as /v1/rephil lists it. Share
// is the share link an app opens; Video is the YouTube video id alone.
// What is not known is null.
type rephilRow struct {
	Number int     `json:"number"`
	Title  string  `json:"title"`
	Date   string  `json:"date"`
	Share  *string `json:"share"`
	Video  *string `json:"video"`
}

// rephilLine is a line of data/morning-rephil.jsonl; the file's other
// fields (notes_file) are not served.
type rephilLine struct {
	Number int    `json:"number"`
	Title  string `json:"title"`
	Date   string `json:"date"`
	URL    string `json:"url"`
	Share  string `json:"share"`
}

// LegacyFileEnv names the environment variable of the service that holds the
// file of the legacy route.
const LegacyFileEnv = "SERMONS_REPHIL"

// legacyRoutes registers GET /v1/rephil, a route kept only for the installed
// apps that still ask for it (a later story removes it and this function).
func (s *server) legacyRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/rephil", s.rephil)
}

// rephil is GET /v1/rephil, kept only for the installed apps that still ask
// for it (a later story removes it). The episodes' file is gone from the
// index: with no file set (Config.LegacyFile) or a file that does not exist
// it answers 200 and [], and a file that is there is still read on every
// request, so a video id in an answer is never older than the file.
func (s *server) rephil(w http.ResponseWriter, r *http.Request) {
	if s.legacyFile == "" {
		reply(w, r, []rephilRow{})
		return
	}
	f, err := os.Open(s.legacyFile)
	if errors.Is(err, fs.ErrNotExist) {
		reply(w, r, []rephilRow{})
		return
	}
	if err != nil {
		s.errLog.Printf("%s %s: %v", r.Method, r.URL.Path, err)
		fail(w, r, http.StatusServiceUnavailable, "unavailable", "the episodes' file cannot be read; try again shortly")
		return
	}
	defer f.Close()
	rows, err := readRephil(f)
	if err != nil {
		s.errLog.Printf("%s %s: %s: %v", r.Method, r.URL.Path, s.legacyFile, err)
		fail(w, r, http.StatusInternalServerError, "internal", "the episodes' file is not well formed; it is logged")
		return
	}
	reply(w, r, rows)
}

// readRephil reads the JSON lines into one row for each episode number: the
// file may hold an episode on two lines (the channel's video, and Subsplash's
// share link, before a refresh joins them), and the row has what either
// knows. Rows are oldest first, by date and then number; the list is never
// null.
func readRephil(f *os.File) ([]rephilRow, error) {
	byNumber := map[int]*rephilRow{}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64<<10), 1<<20)
	for n := 1; sc.Scan(); n++ {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var l rephilLine
		if err := json.Unmarshal([]byte(line), &l); err != nil {
			return nil, fmt.Errorf("line %d: %w", n, err)
		}
		row := byNumber[l.Number]
		if row == nil {
			row = &rephilRow{Number: l.Number, Title: l.Title, Date: l.Date}
			byNumber[l.Number] = row
		}
		if row.Title == "" {
			row.Title = l.Title
		}
		if row.Date == "" {
			row.Date = l.Date
		}
		if l.Share != "" && row.Share == nil {
			share := l.Share
			row.Share = &share
		}
		if id := videoID(l.URL); id != "" && row.Video == nil {
			row.Video = &id
		}
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	rows := make([]rephilRow, 0, len(byNumber))
	for _, r := range byNumber {
		rows = append(rows, *r)
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].Date != rows[j].Date {
			return rows[i].Date < rows[j].Date
		}
		return rows[i].Number < rows[j].Number
	})
	return rows, nil
}

// videoID is the YouTube video id of a watch link (youtube.com/watch?v=ID
// or youtu.be/ID); empty when u is neither.
func videoID(u string) string {
	if u == "" {
		return ""
	}
	p, err := url.Parse(u)
	if err != nil {
		return ""
	}
	switch strings.TrimPrefix(p.Hostname(), "www.") {
	case "youtube.com", "m.youtube.com":
		return p.Query().Get("v")
	case "youtu.be":
		return strings.Trim(p.Path, "/")
	}
	return ""
}
