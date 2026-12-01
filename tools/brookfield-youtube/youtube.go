package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// The YouTube Data API v3. Only three methods are called, both public-metadata
// reads (no OAuth, no video, audio or caption is fetched):
//
//	channels.list       1 unit  (part=contentDetails, forHandle=@BrookfieldFirst)
//	playlistItems.list  1 unit a page of up to 50 (part=snippet,contentDetails)
//	videos.list         1 unit a call of up to 50 ids (part=liveStreamingDetails),
//	                    for the Morning RePhil episodes only
//
// The costs are those of Google's reference pages for the two methods, read
// on 2026-11-09 ("A call to this method has a quota cost of 1 unit").
const (
	apiBase     = "https://www.googleapis.com"
	callCost    = 1
	pageSize    = 50
	keyHeader   = "X-Goog-Api-Key"
	userAgent   = "sermon-index-brookfield-youtube (+https://github.com/Jonathan-A-White/sermon-index)"
	maxErrBytes = 2000
	requestGap  = time.Second // the pause between two requests to the API
)

// Client reads the API, one request at a time with a pause between them. The
// key goes in a request header, never in the address, and any text of an error
// that holds it is made "[key]".
type Client struct {
	Base  string // the API's origin; apiBase when empty
	Key   string
	HTTP  *http.Client
	Gap   time.Duration // the pause between two requests; requestGap when 0
	Units int           // quota units spent so far
	last  time.Time     // when the last request ended
}

// Item is one entry of a playlist: a video as the uploads playlist lists it.
type Item struct {
	VideoID     string
	Kind        string // the resource kind, "youtube#video"
	Title       string
	Description string // read for a preacher and a passage; never written out
	Published   string // RFC 3339, when the video was published
	Started     string // RFC 3339, liveStreamingDetails.actualStartTime; empty for a video that was never live
}

// Went is the instant the video went live: its start as a live stream or
// premiere when it has one, else when it was published. It is what orders
// and dates a Morning RePhil episode, not the playlist's publish date, which
// moves (MznqGO5oI2U was 11-22, then 11-30).
func (it Item) Went() string {
	if _, err := time.Parse(time.RFC3339, it.Started); err == nil {
		return it.Started
	}
	return it.Published
}

func (c *Client) base() string {
	if c.Base != "" {
		return strings.TrimRight(c.Base, "/")
	}
	return apiBase
}

// redact makes every occurrence of the key in s harmless.
func (c *Client) redact(s string) string {
	if c.Key == "" {
		return s
	}
	s = strings.ReplaceAll(s, c.Key, "[key]")
	return strings.ReplaceAll(s, url.QueryEscape(c.Key), "[key]")
}

func (c *Client) fail(format string, a ...any) error {
	return errors.New(c.redact(fmt.Sprintf(format, a...)))
}

// pause waits until Gap has passed since the last request ended; the first
// request does not wait.
func (c *Client) pause(ctx context.Context) error {
	if c.last.IsZero() {
		return nil
	}
	gap := c.Gap
	if gap == 0 {
		gap = requestGap
	}
	select {
	case <-time.After(gap - time.Since(c.last)):
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// get calls one method, after the pause, and decodes the JSON answer into v.
func (c *Client) get(ctx context.Context, method string, q url.Values, v any) error {
	u := c.base() + "/youtube/v3/" + method + "?" + q.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return c.fail("%s: %v", method, err)
	}
	req.Header.Set(keyHeader, c.Key)
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept", "application/json")
	hc := c.HTTP
	if hc == nil {
		hc = http.DefaultClient
	}
	if err := c.pause(ctx); err != nil {
		return c.fail("%s: %v", method, err)
	}
	c.Units += callCost // a request costs at least a unit, even a refused one
	defer func() { c.last = time.Now() }()
	resp, err := hc.Do(req)
	if err != nil {
		return c.fail("%s: %v", method, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return c.fail("%s: %v", method, err)
	}
	if resp.StatusCode != http.StatusOK {
		var e struct {
			Error struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		msg := ""
		if json.Unmarshal(body, &e) == nil {
			msg = e.Error.Message
		}
		return c.fail("%s: %s: %s", method, resp.Status, msg)
	}
	if err := json.Unmarshal(body, v); err != nil {
		return c.fail("%s: answer is not the JSON expected: %v", method, err)
	}
	return nil
}

// UploadsPlaylist resolves a handle ("@BrookfieldFirst") to the id of the
// channel's uploads playlist (channels.list, forHandle).
func (c *Client) UploadsPlaylist(ctx context.Context, handle string) (string, error) {
	var out struct {
		Items []struct {
			ContentDetails struct {
				RelatedPlaylists struct {
					Uploads string `json:"uploads"`
				} `json:"relatedPlaylists"`
			} `json:"contentDetails"`
		} `json:"items"`
	}
	q := url.Values{"part": {"contentDetails"}, "forHandle": {handle}}
	if err := c.get(ctx, "channels", q, &out); err != nil {
		return "", err
	}
	if len(out.Items) == 0 || out.Items[0].ContentDetails.RelatedPlaylists.Uploads == "" {
		return "", c.fail("channels.list: no channel with the handle %s", handle)
	}
	return out.Items[0].ContentDetails.RelatedPlaylists.Uploads, nil
}

// Uploads walks the playlist a page of 50 at a time, by nextPageToken, and
// returns every entry in the order the API gave them.
func (c *Client) Uploads(ctx context.Context, playlist string) ([]Item, error) {
	var items []Item
	token := ""
	for {
		q := url.Values{
			"part":       {"snippet,contentDetails"},
			"maxResults": {fmt.Sprint(pageSize)},
			"playlistId": {playlist},
		}
		if token != "" {
			q.Set("pageToken", token)
		}
		var page struct {
			NextPageToken string `json:"nextPageToken"`
			Items         []struct {
				Snippet struct {
					PublishedAt string `json:"publishedAt"`
					Title       string `json:"title"`
					Description string `json:"description"`
					ResourceID  struct {
						Kind    string `json:"kind"`
						VideoID string `json:"videoId"`
					} `json:"resourceId"`
				} `json:"snippet"`
				ContentDetails struct {
					VideoID          string `json:"videoId"`
					VideoPublishedAt string `json:"videoPublishedAt"`
				} `json:"contentDetails"`
			} `json:"items"`
		}
		if err := c.get(ctx, "playlistItems", q, &page); err != nil {
			return nil, err
		}
		for _, it := range page.Items {
			id := it.ContentDetails.VideoID
			if id == "" {
				id = it.Snippet.ResourceID.VideoID
			}
			pub := it.ContentDetails.VideoPublishedAt
			if pub == "" {
				pub = it.Snippet.PublishedAt
			}
			items = append(items, Item{
				VideoID:     id,
				Kind:        it.Snippet.ResourceID.Kind,
				Title:       it.Snippet.Title,
				Description: it.Snippet.Description,
				Published:   pub,
			})
		}
		if page.NextPageToken == "" {
			return items, nil
		}
		token = page.NextPageToken
	}
}

// LiveStarts asks videos.list for the instant each video went live
// (liveStreamingDetails.actualStartTime, RFC 3339), 50 ids a call, and
// returns it by id. A video that was never live, or is not in the answer, has
// no entry.
func (c *Client) LiveStarts(ctx context.Context, ids []string) (map[string]string, error) {
	out := map[string]string{}
	for len(ids) > 0 {
		n := min(len(ids), pageSize)
		q := url.Values{"part": {"liveStreamingDetails"}, "id": {strings.Join(ids[:n], ",")}, "maxResults": {fmt.Sprint(pageSize)}}
		ids = ids[n:]
		var page struct {
			Items []struct {
				ID                   string `json:"id"`
				LiveStreamingDetails struct {
					ActualStartTime string `json:"actualStartTime"`
				} `json:"liveStreamingDetails"`
			} `json:"items"`
		}
		if err := c.get(ctx, "videos", q, &page); err != nil {
			return nil, err
		}
		for _, it := range page.Items {
			if t := it.LiveStreamingDetails.ActualStartTime; t != "" {
				out[it.ID] = t
			}
		}
	}
	return out, nil
}
