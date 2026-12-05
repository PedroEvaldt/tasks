package fetch

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"
	"time"
)

func TestIsPublic(t *testing.T) {
	cases := map[string]bool{
		"8.8.8.8":              true,
		"140.82.112.3":         true,
		"2606:4700::6810:84e5": true,
		"127.0.0.1":            false,
		"10.1.2.3":             false,
		"172.17.0.2":           false, // a Docker container
		"192.168.76.202":       false, // the Proxmox LAN
		"100.101.102.103":      false, // a Tailscale address
		"169.254.169.254":      false, // cloud metadata
		"0.0.0.0":              false,
		"::1":                  false,
		"fd7a:115c:a1e0::1":    false, // Tailscale IPv6
		"fe80::1":              false,
		"::ffff:127.0.0.1":     false, // IPv4-mapped loopback
		"::ffff:192.168.1.1":   false,
		"fe80::1%eth0":         false, // zoned addresses dodge Prefix.Contains
		"2606:4700::1%eth0":    false,
		"2a00:1450:4001::1":    true,
		"fec0::1":              false, // site-local
		"64:ff9b::a00:1":       false, // NAT64 of 10.0.0.1
		"64:ff9b:1::1":         false, // local-use NAT64
		"::a00:1":              false, // IPv4-compatible 10.0.0.1
		"2002:c0a8:101::1":     false, // 6to4 of 192.168.1.1
		"2001::1":              false, // Teredo
		"2001:db8::1":          false,
		"3fff::1":              false,
		"ff02::1":              false,
		"192.88.99.1":          false,
		"240.0.0.1":            false,
		"255.255.255.255":      false,
	}
	for s, want := range cases {
		if got := IsPublic(netip.MustParseAddr(s)); got != want {
			t.Errorf("IsPublic(%s) = %v, want %v", s, got, want)
		}
	}
}

func TestNewRefusesLocalAddresses(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("internal secret"))
	}))
	defer srv.Close()

	_, err := New(5*time.Second).Get(context.Background(), srv.URL+"/x.pdf")
	if !errors.Is(err, ErrBlocked) {
		t.Fatalf("loopback must be blocked, got %v", err)
	}
	for _, raw := range []string{"http://localhost:1/x", "http://[::1]:1/x", "http://[fe80::1%25lo]:1/x", "file:///etc/passwd", "ftp://example.com/x", "http:///x"} {
		if _, err := New(time.Second).Get(context.Background(), raw); err == nil {
			t.Errorf("%s should fail", raw)
		}
	}
}

func TestRedirectToInternalIsBlocked(t *testing.T) {
	// Even when the first hop were allowed, a redirect is dialled again and
	// checked; here the redirect target is loopback.
	internal := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("internal"))
	}))
	defer internal.Close()
	f := New(5 * time.Second)
	if err := f.Client.CheckRedirect(mustRequest(t, "file:///etc/passwd"), nil); !errors.Is(err, ErrBlocked) {
		t.Errorf("redirect to file:// must be refused: %v", err)
	}
	if _, err := f.Get(context.Background(), internal.URL); !errors.Is(err, ErrBlocked) {
		t.Errorf("internal target must be blocked: %v", err)
	}
}

func TestGetNamesTheFile(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/download" {
			w.Header().Set("Content-Disposition", `attachment; filename="Apostila de Redes.pdf"`)
		}
		w.Header().Set("Content-Type", "application/pdf")
		_, _ = w.Write([]byte("%PDF-1.4"))
	}))
	defer srv.Close()
	// The safe dialer would refuse the local test server; use a plain client.
	f := &Fetcher{Client: srv.Client()}

	d, err := f.Get(context.Background(), srv.URL+"/download")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(d.Body)
	_ = d.Body.Close()
	if d.Name != "Apostila de Redes.pdf" || d.ContentType != "application/pdf" || string(body) != "%PDF-1.4" {
		t.Errorf("download = %+v %q", d, body)
	}
	d, err = f.Get(context.Background(), srv.URL+"/papers/attention%20is%20all.pdf")
	if err != nil {
		t.Fatal(err)
	}
	_ = d.Body.Close()
	if d.Name != "attention is all.pdf" {
		t.Errorf("name from path = %q", d.Name)
	}
}

func mustRequest(t *testing.T, s string) *http.Request {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, s, http.NoBody)
	if err != nil {
		t.Fatal(err)
	}
	return req
}
