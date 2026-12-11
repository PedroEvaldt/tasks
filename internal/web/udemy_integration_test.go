//go:build integration

package web_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/PedroEvaldt/tasks/internal/track"
	"github.com/PedroEvaldt/tasks/internal/web"
)

const syncToken = "sync-token-for-tests-0123456789abcdef"

func syncRequest(t *testing.T, c *client, method, path, token, body string) (*http.Response, map[string]any) {
	t.Helper()
	req, _ := http.NewRequest(method, c.base+path, strings.NewReader(body))
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	// What the extension's service worker sends.
	req.Header.Set("Origin", "chrome-extension://abcdefghijklmnop")
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	req.Header.Set("Content-Type", "application/json")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var out map[string]any
	_ = json.NewDecoder(res.Body).Decode(&out)
	return res, out
}

func TestUdemySyncAPI(t *testing.T) {
	c, svc := newClientWith(t, func(o *web.Options) { o.SyncToken = syncToken })
	body := `{"course_id":2301254,"course_slug":"certified-kubernetes-administrator-with-practice-tests",
		"items":[{"type":"lecture","id":1,"title":"Pods","section":"Core Concepts","completed":true}]}`

	if res, _ := syncRequest(t, c, http.MethodPost, "/api/udemy/sync", "wrong", body); res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("wrong token = %d", res.StatusCode)
	}
	if res, _ := syncRequest(t, c, http.MethodPost, "/api/udemy/sync", apiToken, body); res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("import token = %d, want 401", res.StatusCode)
	}
	if res, _ := syncRequest(t, c, http.MethodGet, "/api/udemy/ping", syncToken, ""); res.StatusCode != http.StatusOK {
		t.Fatalf("ping = %d", res.StatusCode)
	}
	if res, out := syncRequest(t, c, http.MethodPost, "/api/udemy/sync", syncToken, body); res.StatusCode != http.StatusNotFound {
		t.Fatalf("no track = %d %v", res.StatusCode, out)
	}

	_, err := svc.CreateTrack(context.Background(), track.Input{Title: "CKA", Modules: []track.ModuleInput{
		{Title: "Core Concepts", Steps: []track.StepInput{{Title: "Pods", Resources: []track.ResourceInput{
			{URL: "https://www.udemy.com/course/certified-kubernetes-administrator-with-practice-tests/", Kind: "course"}}}}},
	}}, track.SourceMCP)
	if err != nil {
		t.Fatal(err)
	}
	res, out := syncRequest(t, c, http.MethodPost, "/api/udemy/sync", syncToken, body)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("sync = %d %v", res.StatusCode, out)
	}
	if done, _ := out["done"].([]any); len(done) != 1 || out["url"] != "http://trilhas.test/t/cka" {
		t.Fatalf("answer = %v", out)
	}
	if res, _ := syncRequest(t, c, http.MethodPost, "/api/udemy/sync", syncToken, "{"); res.StatusCode != http.StatusBadRequest {
		t.Fatalf("bad json = %d", res.StatusCode)
	}
}

func TestUdemySyncOffWithoutToken(t *testing.T) {
	c, _ := newClient(t)
	if res, _ := syncRequest(t, c, http.MethodPost, "/api/udemy/sync", "", "{}"); res.StatusCode == http.StatusOK {
		t.Fatal("sync answered without a configured token")
	}
}
