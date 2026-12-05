package youtube

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestVideoID(t *testing.T) {
	const id = "dQw4w9WgXcQ"
	valid := []string{
		"https://www.youtube.com/watch?v=" + id,
		"https://youtube.com/watch?v=" + id + "&t=42s",
		"https://m.youtube.com/watch?v=" + id + "&list=PL123",
		"https://youtu.be/" + id,
		"https://youtu.be/" + id + "?t=10",
		"https://www.youtube.com/shorts/" + id,
		"https://www.youtube.com/embed/" + id,
		"https://www.youtube-nocookie.com/embed/" + id,
		"https://www.youtube.com/live/" + id,
		"http://www.youtube.com/watch?v=" + id,
		"  https://YouTube.com/watch?v=" + id + "  ",
	}
	for _, raw := range valid {
		got, ok := VideoID(raw)
		if !ok || got != id {
			t.Errorf("VideoID(%q) = %q, %v; want %q", raw, got, ok, id)
		}
	}

	invalid := []string{
		"",
		"not a url",
		"https://www.youtube.com/playlist?list=PL123",
		"https://www.youtube.com/@channel",
		"https://www.youtube.com/watch?v=short",
		"https://www.youtube.com/watch?v=" + id + "x",
		"https://evil.com/watch?v=" + id,
		"https://youtube.com.evil.com/watch?v=" + id,
		"javascript://youtube.com/watch?v=" + id,
		"ftp://youtu.be/" + id,
	}
	for _, raw := range invalid {
		if got, ok := VideoID(raw); ok {
			t.Errorf("VideoID(%q) = %q, want no match", raw, got)
		}
	}
}

func TestIsYouTubeURL(t *testing.T) {
	if !IsYouTubeURL("https://www.youtube.com/playlist?list=PL123") {
		t.Error("playlist should be a YouTube URL")
	}
	if IsYouTubeURL("https://www.udemy.com/course/go") {
		t.Error("udemy is not YouTube")
	}
}

func TestLookup(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Query().Get("url") {
		case WatchURL("aaaaaaaaaaa"):
			_, _ = w.Write([]byte(`{"title":"  Redes em 10 minutos ","author_name":"Canal"}`))
		case WatchURL("bbbbbbbbbbb"):
			w.WriteHeader(http.StatusNotFound)
		case WatchURL("ccccccccccc"):
			w.WriteHeader(http.StatusUnauthorized)
		default:
			w.WriteHeader(http.StatusInternalServerError)
		}
	}))
	defer srv.Close()
	c := &Checker{Client: srv.Client(), Endpoint: srv.URL}
	ctx := context.Background()

	v, err := c.Lookup(ctx, "aaaaaaaaaaa")
	if err != nil || v.Title != "Redes em 10 minutos" || v.Author != "Canal" {
		t.Errorf("found video = %+v, %v", v, err)
	}
	if _, err := c.Lookup(ctx, "bbbbbbbbbbb"); !errors.Is(err, ErrUnavailable) {
		t.Errorf("404 should be ErrUnavailable, got %v", err)
	}
	if _, err := c.Lookup(ctx, "ccccccccccc"); !errors.Is(err, ErrUnavailable) {
		t.Errorf("401 should be ErrUnavailable, got %v", err)
	}
	if _, err := c.Lookup(ctx, "ddddddddddd"); err == nil || errors.Is(err, ErrUnavailable) {
		t.Errorf("500 should be a check failure, got %v", err)
	}
	if _, err := c.Lookup(ctx, "bad id"); !errors.Is(err, ErrUnavailable) {
		t.Errorf("malformed id should be ErrUnavailable, got %v", err)
	}
}
