package web

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/PedroEvaldt/tasks/internal/track"
)

var secret = []byte(strings.Repeat("k", 32))

func TestSessionCookie(t *testing.T) {
	now := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }
	s := newSessions(secret, "senha-boa", false, clock)

	rec := httptest.NewRecorder()
	s.issue(rec)
	cookie := rec.Result().Cookies()[0]
	if !cookie.HttpOnly || cookie.SameSite != http.SameSiteStrictMode {
		t.Errorf("cookie flags = %+v", cookie)
	}
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.AddCookie(cookie)
	if !s.valid(req) {
		t.Fatal("fresh cookie should be valid")
	}

	// Tampering with the expiry breaks the signature.
	exp, sig, _ := strings.Cut(cookie.Value, ".")
	forged := httptest.NewRequest(http.MethodGet, "/", nil)
	forged.AddCookie(&http.Cookie{Name: sessionCookie, Value: exp + "9." + sig})
	if s.valid(forged) {
		t.Error("forged expiry accepted")
	}

	// Changing the password logs everyone out.
	other := newSessions(secret, "outra-senha", false, clock)
	if other.valid(req) {
		t.Error("cookie survived a password change")
	}

	// Expired cookies are refused.
	now = now.Add(sessionTTL + time.Second)
	if s.valid(req) {
		t.Error("expired cookie accepted")
	}
}

func TestCheckPassword(t *testing.T) {
	s := newSessions(secret, "senha-boa", false, time.Now)
	if !s.checkPassword("senha-boa") || s.checkPassword("senha-ruim") || s.checkPassword("") {
		t.Error("checkPassword")
	}
}

func TestLimiter(t *testing.T) {
	now := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	l := newLimiter(func() time.Time { return now })
	for range l.maxFails {
		if !l.allow("1.2.3.4") {
			t.Fatal("attempts under the limit must be allowed")
		}
	}
	if l.allow("1.2.3.4") || !l.allow("5.6.7.8") {
		t.Error("blocking is per address")
	}
	now = now.Add(l.window + time.Second)
	if !l.allow("1.2.3.4") {
		t.Error("block should expire with the window")
	}
	l.reset("1.2.3.4")
	if len(l.fails["1.2.3.4"]) != 0 {
		t.Error("a successful login clears the count")
	}
}

func TestLimiterHoldsUnderConcurrency(t *testing.T) {
	l := newLimiter(time.Now)
	var wg sync.WaitGroup
	var mu sync.Mutex
	allowed := 0
	for range 100 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if l.allow("9.9.9.9") {
				mu.Lock()
				allowed++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if allowed != l.maxFails {
		t.Errorf("allowed %d concurrent attempts, want %d", allowed, l.maxFails)
	}
}

func TestSafeNext(t *testing.T) {
	cases := map[string]string{
		"/t/redes?step=1":   "/t/redes?step=1",
		"":                  "/",
		"https://evil.com":  "/",
		"//evil.com":        "/",
		"/\\evil.com":       "/",
		"/ok\r\nSet-Cookie": "/",
	}
	for in, want := range cases {
		if got := safeNext(in); got != want {
			t.Errorf("safeNext(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestClockAndAgo(t *testing.T) {
	if clock(75) != "1:15" || clock(3725) != "1:02:05" || clock(-3) != "0:00" {
		t.Error("clock")
	}
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	cases := map[time.Duration]string{
		time.Hour: "hoje", 25 * time.Hour: "ontem", 5 * 24 * time.Hour: "há 5 dias",
		40 * 24 * time.Hour: "há 1 mês", 100 * 24 * time.Hour: "há 3 meses",
	}
	for d, want := range cases {
		if got := ago(now.Add(-d), now); got != want {
			t.Errorf("ago(%v) = %q, want %q", d, got, want)
		}
	}
}

func newTestServer(t *testing.T) http.Handler {
	t.Helper()
	srv, err := New(Options{Service: track.NewService(nil, track.Options{}), Password: "senha-boa", SessionSecret: secret})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return srv.Handler()
}

func TestPublicRoutesAndLoginWall(t *testing.T) {
	h := newTestServer(t)

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if rec.Code != http.StatusOK {
		t.Errorf("healthz = %d", rec.Code)
	}

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/static/app.css", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Header().Get("Content-Type"), "text/css") {
		t.Errorf("static = %d %s", rec.Code, rec.Header().Get("Content-Type"))
	}
	if csp := rec.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "default-src 'self'") {
		t.Errorf("missing CSP: %q", csp)
	}

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/t/redes?step=1", nil))
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/login?next="+url.QueryEscape("/t/redes?step=1") {
		t.Errorf("GET without session = %d %s", rec.Code, rec.Header().Get("Location"))
	}

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/tracks", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("POST without session = %d", rec.Code)
	}

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/login", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `name="password"`) {
		t.Errorf("login page = %d", rec.Code)
	}
}

func TestLoginFlow(t *testing.T) {
	h := newTestServer(t)

	post := func(password string) *httptest.ResponseRecorder {
		form := url.Values{"password": {password}, "next": {"/t/redes"}}
		req := httptest.NewRequest(http.MethodPost, "/login", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.RemoteAddr = "10.0.0.1:1234"
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	if rec := post("errada"); rec.Code != http.StatusUnauthorized || len(rec.Result().Cookies()) != 0 {
		t.Errorf("wrong password = %d", rec.Code)
	}
	rec := post("senha-boa")
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/t/redes" {
		t.Errorf("good password = %d %s", rec.Code, rec.Header().Get("Location"))
	}
	if len(rec.Result().Cookies()) != 1 {
		t.Error("no session cookie")
	}
}

func TestCrossOriginPostIsRefused(t *testing.T) {
	h := newTestServer(t)
	form := url.Values{"password": {"senha-boa"}}
	req := httptest.NewRequest(http.MethodPost, "/login", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Errorf("cross-site POST = %d", rec.Code)
	}
}

func TestWarningsMessageFitsInACookie(t *testing.T) {
	var warnings []string
	for range 40 {
		warnings = append(warnings, "módulo 1 › passo 2 › recurso 3: vídeo do YouTube não existe ou não pode ser incorporado (https://www.youtube.com/watch?v=aaaaaaaaaaa)")
	}
	msg := warningsMessage(warnings)
	if !strings.Contains(msg, "e mais 35 avisos") {
		t.Errorf("summary missing: %q", msg)
	}
	if len(clip(msg, maxFlashBytes)) > maxFlashBytes {
		t.Error("flash over the limit")
	}

	rec := httptest.NewRecorder()
	srv := &Server{sessions: newSessions(secret, "x", false, time.Now)}
	srv.setFlash(rec, strings.Repeat("ã", 2000))
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.AddCookie(rec.Result().Cookies()[0])
	got := srv.takeFlash(httptest.NewRecorder(), req)
	if got == "" || !strings.HasSuffix(got, "…") || len(got) > maxFlashBytes {
		t.Errorf("long flash should be clipped, not dropped: %d bytes", len(got))
	}
}
