package mcpserver

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/PedroEvaldt/tasks/internal/track"
)

const testToken = "mcp-token-for-tests-0123456789abcdef"

// headerTransport adds the Authorization header the way the claude.ai
// connector does.
type headerTransport struct{ token string }

func (h headerTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+h.token)
	return http.DefaultTransport.RoundTrip(r)
}

func connect(t *testing.T, url, token string) (*mcp.ClientSession, error) {
	t.Helper()
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	return client.Connect(context.Background(), &mcp.StreamableClientTransport{
		Endpoint:   url,
		HTTPClient: &http.Client{Transport: headerTransport{token: token}},
		MaxRetries: -1,
	}, nil)
}

func newHandler() http.Handler {
	return Handler(Options{Service: track.NewService(nil, track.Options{}), Token: testToken, PublicUIURL: "http://trilhas.test"})
}

func TestToolsAreListed(t *testing.T) {
	srv := httptest.NewServer(newHandler())
	defer srv.Close()

	session, err := connect(t, srv.URL+"/mcp", testToken)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer session.Close()
	if got := session.InitializeResult().Instructions; !strings.Contains(got, "list_tracks") {
		t.Errorf("instructions = %q", got)
	}
	res, err := session.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]bool{"list_tracks": false, "get_track": false, "create_track": false, "add_steps": false,
		"add_resource": false, "update_step": false, "update_track": false, "add_file": false, "delete_note": false,
		"list_notebook": false, "get_notebook_note": false, "add_notebook_note": false, "get_study_material": false, "save_quiz": false}
	for _, tool := range res.Tools {
		if _, ok := want[tool.Name]; !ok {
			t.Errorf("unexpected tool %s", tool.Name)
		}
		want[tool.Name] = true
		// The only deletion over MCP is Claude's own notes.
		if strings.Contains(tool.Name, "delete") && tool.Name != "delete_note" {
			t.Errorf("deleting must stay out of MCP: %s", tool.Name)
		}
		a := tool.Annotations
		if a == nil || a.OpenWorldHint == nil || *a.OpenWorldHint != (tool.Name == "add_file") {
			t.Errorf("%s: only add_file reaches the outside world", tool.Name)
		}
		if a != nil && (a.DestructiveHint != nil && *a.DestructiveHint) != (tool.Name == "delete_note") {
			t.Errorf("%s: only delete_note is destructive", tool.Name)
		}
	}
	for name, seen := range want {
		if !seen {
			t.Errorf("missing tool %s", name)
		}
	}
}

func TestAuthAndRoutes(t *testing.T) {
	h := newHandler()
	cases := []struct {
		name, path, auth string
		want             int
	}{
		{"no token", "/mcp", "", http.StatusUnauthorized},
		{"wrong token", "/mcp", "Bearer nope", http.StatusUnauthorized},
		{"basic auth", "/mcp", "Basic " + testToken, http.StatusUnauthorized},
		{"ui is not served here", "/", "Bearer " + testToken, http.StatusNotFound},
		{"import api is not served here", "/api/import", "Bearer " + testToken, http.StatusNotFound},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, c.path, strings.NewReader(`{}`))
			req.Header.Set("Content-Type", "application/json")
			if c.auth != "" {
				req.Header.Set("Authorization", c.auth)
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != c.want {
				t.Errorf("status = %d, want %d", rec.Code, c.want)
			}
		})
	}
}

func TestEmptyTokenRefusesEverything(t *testing.T) {
	h := Handler(Options{Service: track.NewService(nil, track.Options{}), Token: ""})
	req := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(`{}`))
	req.Header.Set("Authorization", "Bearer ")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("status = %d", rec.Code)
	}
}
