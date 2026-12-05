//go:build integration

package mcpserver

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/PedroEvaldt/tasks/internal/files"
	"github.com/PedroEvaldt/tasks/internal/testutil"
	"github.com/PedroEvaldt/tasks/internal/track"
	"github.com/PedroEvaldt/tasks/internal/youtube"
)

type knownVideos map[string]string

func (k knownVideos) Lookup(_ context.Context, id string) (youtube.Video, error) {
	if title, ok := k[id]; ok {
		return youtube.Video{Title: title}, nil
	}
	return youtube.Video{}, youtube.ErrUnavailable
}

func newSession(t *testing.T) *mcp.ClientSession {
	t.Helper()
	pool := testutil.NewPool(t)
	svc := track.NewService(pool, track.Options{Videos: knownVideos{"aaaaaaaaaaa": "Modelo OSI"}})
	day := time.Date(2026, 12, 4, 15, 0, 0, 0, time.UTC)
	store, err := files.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(Handler(Options{
		Service: svc, Token: testToken, PublicUIURL: "http://trilhas.test/", Files: store, Now: func() time.Time { return day },
	}))
	t.Cleanup(srv.Close)
	session, err := connect(t, srv.URL+"/mcp", testToken)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(func() { _ = session.Close() })
	return session
}

// call runs a tool and decodes its structured output into out.
func call(t *testing.T, s *mcp.ClientSession, name string, args map[string]any, out any) *mcp.CallToolResult {
	t.Helper()
	res, err := s.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	if out != nil && !res.IsError {
		raw, _ := json.Marshal(res.StructuredContent)
		if err := json.Unmarshal(raw, out); err != nil {
			t.Fatalf("%s: decode: %v", name, err)
		}
	}
	return res
}

func errorText(res *mcp.CallToolResult) string {
	var b strings.Builder
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			b.WriteString(tc.Text)
		}
	}
	return b.String()
}

func TestClaudeCreatesAndFollowsATrack(t *testing.T) {
	s := newSession(t)

	var created createOut
	res := call(t, s, "create_track", map[string]any{
		"title": "Redes de Computadores",
		"goal":  "Entender TCP/IP",
		"modules": []any{
			map[string]any{"title": "Fundamentos", "steps": []any{
				map[string]any{"title": "Modelo OSI", "resources": []any{
					map[string]any{"kind": "youtube", "url": "https://youtu.be/aaaaaaaaaaa"},
					map[string]any{"kind": "youtube", "url": "https://youtu.be/zzzzzzzzzzz"},
				}},
				map[string]any{"title": "IP"},
			}},
		},
	}, &created)
	if res.IsError {
		t.Fatalf("create_track failed: %s", errorText(res))
	}
	if created.Slug != "redes-de-computadores" || created.URL != "http://trilhas.test/t/redes-de-computadores" {
		t.Errorf("created = %+v", created)
	}
	if len(created.Warnings) != 1 || !strings.Contains(created.Warnings[0], "zzzzzzzzzzz") {
		t.Errorf("warnings = %v", created.Warnings)
	}

	var list listOut
	call(t, s, "list_tracks", map[string]any{}, &list)
	if len(list.Tracks) != 1 || list.Tracks[0].CurrentStep == nil || list.Tracks[0].CurrentStep.Title != "Modelo OSI" {
		t.Fatalf("list = %+v", list)
	}
	if next := list.Tracks[0].NextResource; next == nil || next.Title != "Modelo OSI" || next.LinkStatus != "ok" {
		t.Errorf("next resource = %+v", next)
	}

	var detail trackOut
	call(t, s, "get_track", map[string]any{"track": "redes-de-computadores"}, &detail)
	osi := detail.Modules[0].Steps[0]
	if !osi.Current || len(osi.Resources) != 2 || osi.Resources[1].LinkStatus != "broken" {
		t.Fatalf("detail step = %+v", osi)
	}

	// Replace the broken video.
	var added addResourceOut
	call(t, s, "add_resource", map[string]any{"step_id": osi.ID, "url": "https://www.youtube.com/watch?v=aaaaaaaaaaa", "title": "OSI de novo"}, &added)
	if added.Resource.Kind != "youtube" || added.Resource.LinkStatus != "ok" {
		t.Errorf("added = %+v", added)
	}

	// Report progress with a note, twice: notes accumulate with the date.
	var step updateStepOut
	call(t, s, "update_step", map[string]any{"step_id": osi.ID, "status": "done", "append_note": "Sete camadas."}, &step)
	call(t, s, "update_step", map[string]any{"step_id": osi.ID, "append_note": "Revisar a camada 4."}, &step)
	// Claude's notes are separate records; the user's own notes stay empty.
	if step.Step.Status != "done" || step.Step.Notes != "" || len(step.Step.ClaudeNotes) != 2 ||
		step.Step.ClaudeNotes[0].Body != "Sete camadas." || step.Step.ClaudeNotes[1].Body != "Revisar a camada 4." {
		t.Errorf("step = %+v", step.Step)
	}

	// A guide goes to the description, which it replaces; the notes stay.
	guide := "1. Instale o `wireshark-qt`\n2. Capture na interface de rede"
	call(t, s, "update_step", map[string]any{"step_id": osi.ID, "description": guide}, &step)
	if step.Step.Description != guide || len(step.Step.ClaudeNotes) != 2 {
		t.Errorf("description update = %+v", step.Step)
	}
	if res := call(t, s, "update_step", map[string]any{"step_id": osi.ID}, nil); !res.IsError || !strings.Contains(errorText(res), "description") {
		t.Errorf("an update with nothing to change must fail: %s", errorText(res))
	}

	// Claude writes a Markdown material: it becomes a .md file on the step.
	var mdRes addResourceOut
	res = call(t, s, "add_resource", map[string]any{"step_id": osi.ID, "title": "Resumo do modelo OSI", "content": "<details>\n\n# Camadas\n\n1. Física"}, &mdRes)
	if res.IsError {
		t.Fatalf("markdown material: %s", errorText(res))
	}
	if mdRes.Resource.Kind != "file" || mdRes.Resource.FileName != "Resumo do modelo OSI.md" ||
		!strings.HasPrefix(mdRes.Resource.URL, "http://trilhas.test/files/") {
		t.Errorf("markdown material = %+v", mdRes.Resource)
	}
	if res := call(t, s, "add_resource", map[string]any{"step_id": osi.ID, "title": "x", "content": "a", "url": "https://go.dev"}, nil); !res.IsError {
		t.Error("url and content together must fail")
	}
	if res := call(t, s, "add_resource", map[string]any{"step_id": osi.ID, "content": "sem título"}, nil); !res.IsError {
		t.Error("content without title must fail")
	}

	// Steps appended to a new module.
	var more addStepsOut
	call(t, s, "add_steps", map[string]any{"track": created.ID, "module": "Transporte", "steps": []any{
		map[string]any{"title": "TCP"}, map[string]any{"title": "UDP"},
	}}, &more)
	if more.Added != 2 || more.Module != "Transporte" {
		t.Errorf("add_steps = %+v", more)
	}

	var summary trackSummary
	call(t, s, "update_track", map[string]any{"track": "redes-de-computadores", "status": "paused"}, &summary)
	if summary.Status != "paused" || summary.TotalSteps != 4 || summary.FinishedSteps != 1 {
		t.Errorf("summary = %+v", summary)
	}
	call(t, s, "list_tracks", map[string]any{"status": "active"}, &list)
	if len(list.Tracks) != 0 {
		t.Errorf("filter active = %+v", list.Tracks)
	}
}

func TestToolErrorsAreActionable(t *testing.T) {
	s := newSession(t)
	cases := []struct {
		tool string
		args map[string]any
		want string
	}{
		{"get_track", map[string]any{"track": "nao-existe"}, "não encontrado"},
		{"update_step", map[string]any{"step_id": "abc", "status": "done"}, "step_id inválido"},
		{"update_step", map[string]any{"step_id": "00000000-0000-0000-0000-000000000000", "status": "done"}, "não encontrado"},
		{"create_track", map[string]any{"title": " ", "modules": []any{}}, "título da trilha é obrigatório"},
		{"update_track", map[string]any{"track": "x"}, "nada para alterar"},
	}
	for _, c := range cases {
		res := call(t, s, c.tool, c.args, nil)
		if !res.IsError || !strings.Contains(errorText(res), c.want) {
			t.Errorf("%s: isError=%v text=%q, want %q", c.tool, res.IsError, errorText(res), c.want)
		}
	}
}
