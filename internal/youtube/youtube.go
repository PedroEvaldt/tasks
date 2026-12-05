// Package youtube recognises YouTube links and checks, through the public
// oEmbed endpoint, that a video exists and can be embedded.
package youtube

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

var videoIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{11}$`)

var hosts = map[string]bool{
	"youtube.com":              true,
	"www.youtube.com":          true,
	"m.youtube.com":            true,
	"music.youtube.com":        true,
	"youtu.be":                 true,
	"www.youtu.be":             true,
	"youtube-nocookie.com":     true,
	"www.youtube-nocookie.com": true,
}

// IsYouTubeURL reports whether raw points at a YouTube host, whether or not it
// names a single video (playlists and channels are YouTube URLs too).
func IsYouTubeURL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return false
	}
	return hosts[strings.ToLower(u.Hostname())]
}

// VideoID extracts the 11-character video ID from the usual YouTube URL
// shapes: watch?v=, youtu.be/, shorts/, embed/, live/ and v/.
func VideoID(raw string) (string, bool) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return "", false
	}
	host := strings.ToLower(u.Hostname())
	if !hosts[host] {
		return "", false
	}

	var id string
	segments := strings.Split(strings.Trim(u.Path, "/"), "/")
	switch {
	case host == "youtu.be" || host == "www.youtu.be":
		id = segments[0]
	case u.Path == "/watch":
		id = u.Query().Get("v")
	case len(segments) == 2 && (segments[0] == "shorts" || segments[0] == "embed" ||
		segments[0] == "live" || segments[0] == "v"):
		id = segments[1]
	}
	if !videoIDPattern.MatchString(id) {
		return "", false
	}
	return id, true
}

// WatchURL is the canonical link for a video ID.
func WatchURL(id string) string {
	return "https://www.youtube.com/watch?v=" + id
}

// ErrUnavailable means YouTube says the video does not exist, is private or
// cannot be embedded. Any other error means the check itself failed.
var ErrUnavailable = errors.New("youtube video unavailable")

// Video is what oEmbed tells about a video.
type Video struct {
	Title  string `json:"title"`
	Author string `json:"author_name"`
}

// Checker looks videos up through oEmbed. It only ever calls Endpoint, never
// the URL it is given, so user input cannot steer the request elsewhere.
type Checker struct {
	Client   *http.Client
	Endpoint string
}

// NewChecker returns a Checker for the real YouTube oEmbed endpoint.
func NewChecker() *Checker {
	return &Checker{
		Client:   &http.Client{Timeout: 5 * time.Second},
		Endpoint: "https://www.youtube.com/oembed",
	}
}

// Lookup returns the video's metadata, ErrUnavailable when YouTube refuses
// it, or another error when YouTube could not be asked.
func (c *Checker) Lookup(ctx context.Context, videoID string) (Video, error) {
	if !videoIDPattern.MatchString(videoID) {
		return Video{}, ErrUnavailable
	}
	q := url.Values{"url": {WatchURL(videoID)}, "format": {"json"}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.Endpoint+"?"+q.Encode(), http.NoBody)
	if err != nil {
		return Video{}, fmt.Errorf("build oembed request: %w", err)
	}
	resp, err := c.Client.Do(req)
	if err != nil {
		return Video{}, fmt.Errorf("oembed request: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusBadRequest, http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound:
		return Video{}, ErrUnavailable
	default:
		return Video{}, fmt.Errorf("oembed: unexpected status %d", resp.StatusCode)
	}

	var v Video
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&v); err != nil {
		return Video{}, fmt.Errorf("decode oembed: %w", err)
	}
	v.Title = strings.TrimSpace(v.Title)
	return v, nil
}
