//go:build integration

package mcpserver

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/PedroEvaldt/tasks/internal/fetch"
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
	// A local "internet" serving a PDF; the real Fetcher would refuse a
	// loopback address, so the test uses a plain client (TestAddFileRefusesLocalURL
	// covers the real one).
	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/apostila.pdf":
			w.Header().Set("Content-Type", "application/pdf")
			_, _ = w.Write([]byte(testPDF))
		case "/download":
			w.Header().Set("Content-Type", "application/pdf")
			_, _ = w.Write([]byte(testPDF))
		case "/page.html":
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte("<html><script>x</script></html>"))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(web.Close)
	fileWebURL = web.URL
	srv := httptest.NewServer(Handler(Options{
		Service: svc, Token: testToken, PublicUIURL: "http://trilhas.test/", Files: store,
		Fetcher: &fetch.Fetcher{Client: web.Client()}, MaxUploadBytes: 1 << 20, Now: func() time.Time { return day },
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
		{"get_track", map[string]any{"track": "nao-existe"}, "trilha não encontrada"},
		{"update_step", map[string]any{"step_id": "abc", "status": "done"}, "step_id inválido"},
		{"update_step", map[string]any{"step_id": "00000000-0000-0000-0000-000000000000", "status": "done"}, "passo não encontrado"},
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

const testPDF = "%PDF-1.4\n1 0 obj << /Type /Catalog >> endobj\n%%EOF\n"

// fileWebURL is the local server newSession starts for add_file downloads.
var fileWebURL string

func firstStep(t *testing.T, s *mcp.ClientSession) string {
	t.Helper()
	var created createOut
	call(t, s, "create_track", map[string]any{"title": "Arquivos", "modules": []any{
		map[string]any{"title": "M", "steps": []any{map[string]any{"title": "S"}}},
	}}, &created)
	var detail trackOut
	call(t, s, "get_track", map[string]any{"track": created.Slug}, &detail)
	return detail.Modules[0].Steps[0].ID
}

func TestAddFile(t *testing.T) {
	s := newSession(t)
	step := firstStep(t, s)

	// From a URL: the name comes from the path.
	var out addFileOut
	res := call(t, s, "add_file", map[string]any{"step_id": step, "url": fileWebURL + "/apostila.pdf", "title": "Apostila"}, &out)
	if res.IsError {
		t.Fatalf("add_file url: %s", errorText(res))
	}
	if out.Resource.Kind != "file" || out.Resource.FileName != "apostila.pdf" || out.Resource.Title != "Apostila" ||
		out.Resource.FileSize != int64(len(testPDF)) || !strings.HasPrefix(out.Resource.URL, "http://trilhas.test/files/") {
		t.Errorf("url file = %+v", out.Resource)
	}
	// No extension in the URL: taken from Content-Type.
	call(t, s, "add_file", map[string]any{"step_id": step, "url": fileWebURL + "/download"}, &out)
	if out.Resource.FileName != "download.pdf" {
		t.Errorf("name from content type = %q", out.Resource.FileName)
	}
	// Inline base64.
	call(t, s, "add_file", map[string]any{"step_id": step, "file_name": "gerado.pdf",
		"content_base64": base64.StdEncoding.EncodeToString([]byte(testPDF))}, &out)
	if out.Resource.FileName != "gerado.pdf" || out.Resource.Title != "gerado" {
		t.Errorf("base64 file = %+v", out.Resource)
	}

	// A real PDF of 1.5 MiB: under the 5 MB base64 cap, over this server's
	// MAX_UPLOAD_MB (1), which applies too.
	big := base64.StdEncoding.EncodeToString([]byte(testPDF + strings.Repeat(" ", 3<<19)))
	res = call(t, s, "add_file", map[string]any{"step_id": step, "file_name": "grande.pdf", "content_base64": big}, nil)
	if !res.IsError || !strings.Contains(errorText(res), "passa de 1 MB") {
		t.Errorf("upload limit ignored for base64: %s", errorText(res))
	}

	for name, args := range map[string]map[string]any{
		"html is refused":     {"url": fileWebURL + "/page.html"},
		"404":                 {"url": fileWebURL + "/nada.pdf"},
		"both inputs":         {"url": fileWebURL + "/apostila.pdf", "content_base64": "eA==", "file_name": "x.pdf"},
		"neither input":       {},
		"base64 without name": {"content_base64": "eA=="},
		"bad base64":          {"content_base64": "%%%", "file_name": "x.pdf"},
		"content not a pdf":   {"content_base64": base64.StdEncoding.EncodeToString([]byte("<html>")), "file_name": "x.pdf"},
		"executable":          {"content_base64": base64.StdEncoding.EncodeToString([]byte("MZ")), "file_name": "x.exe"},
		// 7 MiB of base64 is 5.25 MiB of file: over the cap, still under the request limit.
		"too large for base64": {"content_base64": strings.Repeat("A", 7<<20), "file_name": "x.pdf"},
	} {
		args["step_id"] = step
		if res := call(t, s, "add_file", args, nil); !res.IsError {
			t.Errorf("%s: should fail", name)
		}
	}
}

func TestAddFileRefusesLocalURL(t *testing.T) {
	pool := testutil.NewPool(t)
	store, _ := files.NewStore(t.TempDir())
	internal := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(testPDF))
	}))
	defer internal.Close()
	srv := httptest.NewServer(Handler(Options{
		Service: track.NewService(pool, track.Options{}), Token: testToken, Files: store, Fetcher: fetch.New(5 * time.Second),
	}))
	defer srv.Close()
	s, err := connect(t, srv.URL+"/mcp", testToken)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	step := firstStep(t, s)
	res := call(t, s, "add_file", map[string]any{"step_id": step, "url": internal.URL + "/x.pdf"}, nil)
	if !res.IsError || !strings.Contains(errorText(res), "não é público") {
		t.Errorf("a local URL must be refused: %s", errorText(res))
	}
}

func TestDeleteNote(t *testing.T) {
	s := newSession(t)
	step := firstStep(t, s)
	var upd updateStepOut
	call(t, s, "update_step", map[string]any{"step_id": step, "append_note": "Primeira."}, &upd)
	call(t, s, "update_step", map[string]any{"step_id": step, "append_note": "Segunda."}, &upd)
	if len(upd.Step.ClaudeNotes) != 2 {
		t.Fatalf("notes = %+v", upd.Step.ClaudeNotes)
	}

	var out deleteNoteOut
	res := call(t, s, "delete_note", map[string]any{"note_id": upd.Step.ClaudeNotes[0].ID}, &out)
	if res.IsError || !out.Deleted || out.StepID != step || out.URL == "" {
		t.Fatalf("delete_note = %+v %s", out, errorText(res))
	}
	var detail trackOut
	call(t, s, "get_track", map[string]any{"track": "arquivos"}, &detail)
	if notes := detail.Modules[0].Steps[0].ClaudeNotes; len(notes) != 1 || notes[0].Body != "Segunda." {
		t.Errorf("remaining notes = %+v", notes)
	}
	if res := call(t, s, "delete_note", map[string]any{"note_id": upd.Step.ClaudeNotes[0].ID}, nil); !res.IsError || !strings.Contains(errorText(res), "nota não encontrada") {
		t.Errorf("second delete: %s", errorText(res))
	}
	if res := call(t, s, "delete_note", map[string]any{"note_id": "x"}, nil); !res.IsError {
		t.Error("bad id must fail")
	}
}

func TestStudyTools(t *testing.T) {
	s := newSession(t)
	step := firstStep(t, s)
	call(t, s, "update_step", map[string]any{"step_id": step, "description": "Leia sobre **inodes**."}, nil)
	call(t, s, "add_resource", map[string]any{"step_id": step, "title": "Cola de inodes", "content": "Um inode guarda os metadados."}, nil)

	var mat studyMaterialOut
	res := call(t, s, "get_study_material", map[string]any{"step_id": step}, &mat)
	if res.IsError || !strings.Contains(mat.Material, "inodes") || !strings.Contains(mat.Material, "Um inode guarda os metadados.") || !strings.Contains(mat.URL, step) {
		t.Fatalf("get_study_material = %+v %s", mat, errorText(res))
	}

	var note notebookNoteOut
	res = call(t, s, "add_notebook_note", map[string]any{"step_id": step, "title": "Resumo de inodes", "content": "## Inodes\n\nMetadados do arquivo."}, &note)
	if res.IsError || note.Kind != "summary" || note.Author != "claude" || !strings.HasPrefix(note.URL, "http://trilhas.test/anotacoes/") {
		t.Fatalf("add_notebook_note = %+v %s", note, errorText(res))
	}
	call(t, s, "add_notebook_note", map[string]any{"title": "Ideias gerais", "content": "Revisar tudo", "kind": "note"}, nil)

	var list listNotebookOut
	call(t, s, "list_notebook", map[string]any{"track": "arquivos"}, &list)
	if len(list.Notes) != 1 || list.Notes[0].ID != note.ID || list.Notes[0].Excerpt == "" || list.Notes[0].Body != "" {
		t.Errorf("list by track = %+v", list.Notes)
	}
	call(t, s, "list_notebook", map[string]any{"search": "revisar"}, &list)
	if len(list.Notes) != 1 || list.Notes[0].Title != "Ideias gerais" {
		t.Errorf("search = %+v", list.Notes)
	}
	var full notebookNoteOut
	call(t, s, "get_notebook_note", map[string]any{"note_id": note.ID}, &full)
	if full.Body != "## Inodes\n\nMetadados do arquivo." || full.StepID != step {
		t.Errorf("get_notebook_note = %+v", full)
	}
	// The summary is not fed back as material.
	call(t, s, "get_study_material", map[string]any{"step_id": step}, &mat)
	if strings.Contains(mat.Material, "Metadados do arquivo.") {
		t.Error("the summary shows up in the material")
	}

	var quiz saveQuizOut
	res = call(t, s, "save_quiz", map[string]any{"step_id": step, "questions": []any{
		map[string]any{"kind": "choice", "prompt": "O que um inode guarda?", "options": []any{"O nome", "Os metadados"}, "correct": 1, "explanation": "O nome fica no diretório."},
		map[string]any{"kind": "open", "prompt": "O que é um hard link?", "answer": "Outro nome para o mesmo inode."},
	}}, &quiz)
	if res.IsError || quiz.Questions != 2 || !strings.HasPrefix(quiz.URL, "http://trilhas.test/questoes/") || quiz.Title != "Questões: S" {
		t.Fatalf("save_quiz = %+v %s", quiz, errorText(res))
	}
	res = call(t, s, "save_quiz", map[string]any{"step_id": step, "questions": []any{
		map[string]any{"kind": "choice", "prompt": "?", "options": []any{"a", "b"}, "correct": 5},
	}}, nil)
	if !res.IsError || !strings.Contains(errorText(res), "dados inválidos") {
		t.Errorf("bad quiz: %s", errorText(res))
	}
	if res := call(t, s, "get_notebook_note", map[string]any{"note_id": "00000000-0000-0000-0000-000000000000"}, nil); !res.IsError || !strings.Contains(errorText(res), "anotação não encontrada") {
		t.Errorf("missing note: %s", errorText(res))
	}
}
