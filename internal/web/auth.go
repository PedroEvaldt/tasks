package web

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	sessionCookie = "trilhas_session"
	sessionTTL    = 30 * 24 * time.Hour
)

// sessions signs and checks the login cookie. The signature covers the
// expiry and a hash of the password, so changing UI_PASSWORD logs every
// browser out.
type sessions struct {
	secret       []byte
	passwordHash [32]byte
	secure       bool
	now          func() time.Time
}

func newSessions(secret []byte, password string, secure bool, now func() time.Time) *sessions {
	return &sessions{secret: secret, passwordHash: sha256.Sum256([]byte(password)), secure: secure, now: now}
}

func (s *sessions) sign(expiry int64) string {
	mac := hmac.New(sha256.New, s.secret)
	mac.Write([]byte("session|" + strconv.FormatInt(expiry, 10) + "|"))
	mac.Write(s.passwordHash[:])
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

// checkPassword compares in constant time.
func (s *sessions) checkPassword(candidate string) bool {
	h := sha256.Sum256([]byte(candidate))
	return subtle.ConstantTimeCompare(h[:], s.passwordHash[:]) == 1
}

func (s *sessions) issue(w http.ResponseWriter) {
	expiry := s.now().Add(sessionTTL).Unix()
	http.SetCookie(w, &http.Cookie{ //nolint:gosec // Secure follows COOKIE_SECURE: the UI may be served over plain HTTP on the LAN
		Name:     sessionCookie,
		Value:    strconv.FormatInt(expiry, 10) + "." + s.sign(expiry),
		Path:     "/",
		Expires:  time.Unix(expiry, 0),
		HttpOnly: true,
		Secure:   s.secure,
		SameSite: http.SameSiteStrictMode,
	})
}

func (s *sessions) clear(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{ //nolint:gosec // see issue
		Name: sessionCookie, Value: "", Path: "/", MaxAge: -1,
		HttpOnly: true, Secure: s.secure, SameSite: http.SameSiteStrictMode,
	})
}

func (s *sessions) valid(r *http.Request) bool {
	c, err := r.Cookie(sessionCookie)
	if err != nil {
		return false
	}
	expStr, sig, ok := strings.Cut(c.Value, ".")
	if !ok {
		return false
	}
	expiry, err := strconv.ParseInt(expStr, 10, 64)
	if err != nil || s.now().Unix() >= expiry {
		return false
	}
	return hmac.Equal([]byte(sig), []byte(s.sign(expiry)))
}

// limiter slows down password guessing: each address gets maxFails login
// attempts per window. An attempt is reserved before the password is
// checked, so concurrent requests cannot slip past the limit; a successful
// login clears the address's count.
type limiter struct {
	mu       sync.Mutex
	fails    map[string][]time.Time
	maxFails int
	window   time.Duration
	now      func() time.Time
}

func newLimiter(now func() time.Time) *limiter {
	return &limiter{fails: map[string][]time.Time{}, maxFails: 10, window: 15 * time.Minute, now: now}
}

func (l *limiter) recent(key string) []time.Time {
	cutoff := l.now().Add(-l.window)
	kept := l.fails[key][:0]
	for _, t := range l.fails[key] {
		if t.After(cutoff) {
			kept = append(kept, t)
		}
	}
	if len(kept) == 0 {
		delete(l.fails, key)
		return nil
	}
	l.fails[key] = kept
	return kept
}

// allow reserves an attempt for key, or reports that the limit is reached.
func (l *limiter) allow(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	recent := l.recent(key)
	if len(recent) >= l.maxFails {
		return false
	}
	l.fails[key] = append(recent, l.now())
	return true
}

func (l *limiter) reset(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.fails, key)
}

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// safeNext keeps post-login redirects on this site.
func safeNext(next string) string {
	if !strings.HasPrefix(next, "/") || strings.HasPrefix(next, "//") || strings.ContainsAny(next, "\\\r\n") {
		return "/"
	}
	return next
}
