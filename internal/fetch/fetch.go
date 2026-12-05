// Package fetch downloads a file from a URL given by Claude, refusing any
// address that is not on the public internet. Without that check the server
// could be steered into reading the home network (the Proxmox UI, the
// database container, tailnet machines): server-side request forgery.
package fetch

import (
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"path"
	"strings"
	"syscall"
	"time"
)

// ErrBlocked means the URL or one of its redirects points at an address
// that is not public.
var ErrBlocked = errors.New("address is not public")

// Download is a fetched file. Body must be closed.
type Download struct {
	Name        string
	ContentType string
	Body        io.ReadCloser
}

// Fetcher downloads files.
type Fetcher struct {
	Client *http.Client
}

// globalIPv6 is the only IPv6 range in use on the internet (global
// unicast). Anything outside it (loopback, link- and site-local, unique
// local, NAT64, multicast, IPv4-compatible) is refused without a list.
var globalIPv6 = netip.MustParsePrefix("2000::/3")

// nonPublic lists the IPv4 ranges that are not reachable on the public
// internet or belong to this network (private, loopback, link-local, CGNAT,
// which Tailscale uses, documentation, benchmarking, multicast, reserved),
// and the special ranges inside global IPv6: IETF protocol assignments
// (Teredo among them), 6to4 (embeds any IPv4, private ones included) and
// documentation.
var nonPublic = func() []netip.Prefix {
	var out []netip.Prefix
	for _, p := range []string{
		"0.0.0.0/8", "10.0.0.0/8", "100.64.0.0/10", "127.0.0.0/8", "169.254.0.0/16",
		"172.16.0.0/12", "192.0.0.0/24", "192.0.2.0/24", "192.88.99.0/24", "192.168.0.0/16",
		"198.18.0.0/15", "198.51.100.0/24", "203.0.113.0/24", "224.0.0.0/3",
		"2001::/23", "2001:db8::/32", "2002::/16", "3fff::/20",
	} {
		out = append(out, netip.MustParsePrefix(p))
	}
	return out
}()

// IsPublic reports whether ip may be contacted.
func IsPublic(ip netip.Addr) bool {
	ip = ip.Unmap()
	// A zone (fe80::1%eth0) only exists on local links, and Prefix.Contains
	// is false for any zoned address, so it would slip past the list below.
	if !ip.IsValid() || ip.Zone() != "" {
		return false
	}
	if ip.Is6() && !globalIPv6.Contains(ip) {
		return false
	}
	for _, p := range nonPublic {
		if p.Contains(ip) {
			return false
		}
	}
	return true
}

// publicOnly runs for every connection attempt with the address already
// resolved, so a hostname or a redirect cannot smuggle an internal address
// past the check (DNS rebinding included).
func publicOnly(_, address string, _ syscall.RawConn) error {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return err
	}
	ip, err := netip.ParseAddr(host)
	if err != nil || !IsPublic(ip) {
		return fmt.Errorf("%w: %s", ErrBlocked, host)
	}
	return nil
}

// New returns a Fetcher that only reaches public addresses, follows at most
// five redirects and gives up after timeout.
func New(timeout time.Duration) *Fetcher {
	dialer := &net.Dialer{Timeout: 10 * time.Second, Control: publicOnly}
	transport := &http.Transport{
		Proxy:                 nil, // a proxy would hide the real destination
		DialContext:           dialer.DialContext,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: 30 * time.Second,
		MaxIdleConns:          4,
		IdleConnTimeout:       30 * time.Second,
	}
	return &Fetcher{Client: &http.Client{
		Transport: transport,
		Timeout:   timeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return errors.New("too many redirects")
			}
			if req.URL.Scheme != "http" && req.URL.Scheme != "https" {
				return fmt.Errorf("%w: redirect to %s", ErrBlocked, req.URL.Scheme)
			}
			return nil
		},
	}}
}

// Get downloads rawURL. The name comes from Content-Disposition, else from
// the URL path.
func (f *Fetcher) Get(ctx context.Context, rawURL string) (Download, error) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return Download{}, errors.New("a URL precisa começar com http:// ou https://")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), http.NoBody)
	if err != nil {
		return Download{}, err
	}
	req.Header.Set("User-Agent", "trilhas/1.0")
	resp, err := f.Client.Do(req)
	if err != nil {
		if errors.Is(err, ErrBlocked) {
			return Download{}, ErrBlocked
		}
		return Download{}, fmt.Errorf("download: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		_ = resp.Body.Close()
		return Download{}, fmt.Errorf("download: status %d", resp.StatusCode)
	}
	return Download{
		Name:        fileName(resp),
		ContentType: resp.Header.Get("Content-Type"),
		Body:        resp.Body,
	}, nil
}

func fileName(resp *http.Response) string {
	if _, params, err := mime.ParseMediaType(resp.Header.Get("Content-Disposition")); err == nil && params["filename"] != "" {
		return params["filename"]
	}
	if base := path.Base(resp.Request.URL.Path); base != "/" && base != "." {
		if unescaped, err := url.PathUnescape(base); err == nil {
			return unescaped
		}
		return base
	}
	return ""
}
