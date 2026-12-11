//go:build integration

package web_test

import (
	"bytes"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/PedroEvaldt/tasks/internal/files"
	"github.com/PedroEvaldt/tasks/internal/testutil"
	"github.com/PedroEvaldt/tasks/internal/track"
	"github.com/PedroEvaldt/tasks/internal/web"
)

const apiToken = "api-token-for-tests-0123456789abcdef"

// testMaxUpload is small so the size limit is cheap to hit.
const testMaxUpload = 64 << 10

type client struct {
	t    *testing.T
	base string
	http *http.Client
}

func newClient(t *testing.T) (*client, *track.Service) {
	t.Helper()
	return newClientWith(t, nil)
}

// newClientWith lets a test change the options, e.g. to plug in a fake AI.
func newClientWith(t *testing.T, change func(*web.Options)) (*client, *track.Service) {
	t.Helper()
	pool := testutil.NewPool(t)
	svc := track.NewService(pool, track.Options{})
	store, err := files.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	opts := web.Options{
		Service: svc, Password: "senha-boa", SessionSecret: []byte(strings.Repeat("k", 32)),
		APIToken: apiToken, PublicURL: "http://trilhas.test",
		Files: store, MaxUploadBytes: testMaxUpload,
	}
	if change != nil {
		change(&opts)
	}
	srv, err := web.New(opts)
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	jar, _ := cookiejar.New(nil)
	c := &client{t: t, base: ts.URL, http: &http.Client{
		Jar: jar,
		// Stop at redirects so tests can check where they point.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
	if res := c.post("/login", url.Values{"password": {"senha-boa"}}); res.StatusCode != http.StatusSeeOther {
		t.Fatalf("login = %d", res.StatusCode)
	}
	return c, svc
}

func (c *client) get(path string) (int, string) {
	c.t.Helper()
	res, err := c.http.Get(c.base + path)
	if err != nil {
		c.t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(b)
}

func (c *client) post(path string, form url.Values) *http.Response {
	c.t.Helper()
	req, _ := http.NewRequest(http.MethodPost, c.base+path, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	res, err := c.http.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	res.Body.Close()
	return res
}

func TestManualTrackFlow(t *testing.T) {
	c, svc := newClient(t)

	code, body := c.get("/")
	if code != http.StatusOK || !strings.Contains(body, "Nenhuma trilha ainda") {
		t.Fatalf("empty dashboard = %d", code)
	}

	res := c.post("/tracks", url.Values{"title": {"Sistemas Operacionais"}, "goal": {"Entender processos"}, "module": {"Processos"}})
	if res.StatusCode != http.StatusSeeOther || res.Header.Get("Location") != "/t/sistemas-operacionais" {
		t.Fatalf("create = %d %s", res.StatusCode, res.Header.Get("Location"))
	}
	d, err := svc.GetDetail(t.Context(), "sistemas-operacionais")
	if err != nil {
		t.Fatal(err)
	}
	mod := d.Modules[0]

	res = c.post("/modules/"+mod.ID.String()+"/steps", url.Values{"title": {"Escalonamento"}, "url": {"https://www.udemy.com/course/so"}})
	if res.StatusCode != http.StatusSeeOther || !strings.Contains(res.Header.Get("Location"), "?step=") {
		t.Fatalf("add step = %d %s", res.StatusCode, res.Header.Get("Location"))
	}
	d, _ = svc.GetDetail(t.Context(), "sistemas-operacionais")
	step := d.Modules[0].Steps[0]

	code, body = c.get("/t/sistemas-operacionais")
	if code != http.StatusOK || !strings.Contains(body, "Escalonamento") || !strings.Contains(body, "você está aqui") {
		t.Fatalf("track page = %d", code)
	}

	// Add a video, mark the step as studying, autosave notes and progress.
	res = c.post("/steps/"+step.ID.String()+"/resources", url.Values{"url": {"https://youtu.be/aaaaaaaaaaa"}})
	if res.StatusCode != http.StatusSeeOther {
		t.Fatalf("add resource = %d", res.StatusCode)
	}
	if res := c.post("/steps/"+step.ID.String()+"/status", url.Values{"status": {"doing"}}); res.StatusCode != http.StatusSeeOther {
		t.Fatalf("status = %d", res.StatusCode)
	}
	if res := c.post("/steps/"+step.ID.String()+"/notes", url.Values{"notes": {"round robin"}}); res.StatusCode != http.StatusOK {
		t.Fatalf("notes = %d", res.StatusCode)
	}
	sd, _ := svc.GetStep(t.Context(), step.ID)
	if sd.Status != track.StepDoing || sd.Notes != "round robin" || len(sd.Resources) != 2 {
		t.Fatalf("step = %+v", sd)
	}
	video := sd.Resources[1]
	if res := c.post("/resources/"+video.ID.String()+"/progress", url.Values{"position": {"95"}, "duration": {"100"}}); res.StatusCode != http.StatusOK {
		t.Fatalf("progress = %d", res.StatusCode)
	}
	if res := c.post("/resources/"+sd.Resources[0].ID.String()+"/note", url.Values{"progress_note": {"aula 4"}}); res.StatusCode != http.StatusOK {
		t.Fatalf("course note = %d", res.StatusCode)
	}

	code, body = c.get("/t/sistemas-operacionais?step=" + step.ID.String())
	for _, want := range []string{"✓ assistido", "aula 4", "round robin", `data-video-id="aaaaaaaaaaa"`} {
		if !strings.Contains(body, want) {
			t.Errorf("track page misses %q", want)
		}
	}
	if code != http.StatusOK {
		t.Errorf("track page = %d", code)
	}

	// The dashboard card points at the step in progress.
	_, body = c.get("/")
	if !strings.Contains(body, "Continuar de onde parei") || !strings.Contains(body, "Escalonamento") {
		t.Error("dashboard should list the track under Continuar")
	}

	// Invalid input comes back as a flash message, not an error page.
	res = c.post("/steps/"+step.ID.String()+"/resources", url.Values{"url": {"ftp://x"}})
	if res.StatusCode != http.StatusSeeOther {
		t.Fatalf("invalid resource = %d", res.StatusCode)
	}
	_, body = c.get(res.Header.Get("Location"))
	if !strings.Contains(body, "URL precisa começar com http") {
		t.Error("flash message missing")
	}

	// Pausing from the dashboard and deleting the track.
	if res := c.post("/tracks/"+d.ID.String()+"/status", url.Values{"status": {"paused"}, "back": {"dashboard"}}); res.Header.Get("Location") != "/" {
		t.Errorf("pause redirect = %s", res.Header.Get("Location"))
	}
	if res := c.post("/tracks/"+d.ID.String()+"/delete", nil); res.Header.Get("Location") != "/" {
		t.Errorf("delete redirect = %s", res.Header.Get("Location"))
	}
	if code, _ := c.get("/t/sistemas-operacionais"); code != http.StatusNotFound {
		t.Errorf("deleted track = %d", code)
	}
}

func TestBadIDsAre404(t *testing.T) {
	c, _ := newClient(t)
	for _, path := range []string{"/steps/not-a-uuid/status", "/resources/00000000-0000-0000-0000-000000000000/progress"} {
		res := c.post(path, url.Values{"status": {"done"}, "position": {"1"}, "duration": {"2"}})
		if res.StatusCode != http.StatusNotFound {
			t.Errorf("%s = %d", path, res.StatusCode)
		}
	}
	if code, _ := c.get("/t/nao-existe"); code != http.StatusNotFound {
		t.Errorf("unknown track = %d", code)
	}
}

const importYAML = "Segue a trilha:\n```yaml\ntitle: Algoritmos\nmodules:\n  - title: Ordenação\n    steps:\n      - title: Quicksort\n        resources:\n          - kind: course\n            url: https://example.com/quicksort\n```\n"

func TestImportPageFlow(t *testing.T) {
	c, svc := newClient(t)

	if code, body := c.get("/import"); code != http.StatusOK || !strings.Contains(body, "Monte uma trilha de estudos") {
		t.Fatalf("import page = %d", code)
	}

	// Preview does not store anything.
	req, _ := http.NewRequest(http.MethodPost, c.base+"/import", strings.NewReader(url.Values{"yaml": {importYAML}}.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, err := c.http.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != http.StatusOK || !strings.Contains(string(body), "Prévia: Algoritmos") || !strings.Contains(string(body), "1 módulo") || !strings.Contains(string(body), "1 material") {
		t.Fatalf("preview = %d", res.StatusCode)
	}
	if list, _ := svc.ListOverviews(t.Context()); len(list) != 0 {
		t.Fatal("preview must not store the track")
	}

	// Saving creates it and opens it.
	res = c.post("/import", url.Values{"yaml": {importYAML}, "action": {"save"}})
	if res.StatusCode != http.StatusSeeOther || res.Header.Get("Location") != "/t/algoritmos" {
		t.Fatalf("save = %d %s", res.StatusCode, res.Header.Get("Location"))
	}
	tr, err := svc.GetTrack(t.Context(), "algoritmos")
	if err != nil || tr.Source != track.SourceImport {
		t.Fatalf("imported track = %+v, %v", tr, err)
	}

	// Errors are shown on the page with the YAML kept.
	req, _ = http.NewRequest(http.MethodPost, c.base+"/import", strings.NewReader(url.Values{"yaml": {"titel: x"}}.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, _ = c.http.Do(req)
	body, _ = io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != http.StatusUnprocessableEntity || !strings.Contains(string(body), "YAML inválido") || !strings.Contains(string(body), "titel: x") {
		t.Errorf("invalid import = %d", res.StatusCode)
	}
}

func TestImportAPI(t *testing.T) {
	c, _ := newClient(t)
	call := func(token, payload string) (int, string) {
		req, _ := http.NewRequest(http.MethodPost, c.base+"/api/import", strings.NewReader(payload))
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		res, err := http.DefaultClient.Do(req) // no cookies: the API relies on the token only
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(b)
	}

	if code, _ := call("", importYAML); code != http.StatusUnauthorized {
		t.Errorf("no token = %d", code)
	}
	if code, _ := call("wrong-token", importYAML); code != http.StatusUnauthorized {
		t.Errorf("wrong token = %d", code)
	}
	if code, body := call(apiToken, importYAML); code != http.StatusCreated || !strings.Contains(body, `"url":"http://trilhas.test/t/algoritmos"`) {
		t.Errorf("import = %d %s", code, body)
	}
	if code, body := call(apiToken, "title: ''"); code != http.StatusBadRequest || !strings.Contains(body, "obrigatório") {
		t.Errorf("invalid = %d %s", code, body)
	}
}

func TestNotesBeaconAsMultipart(t *testing.T) {
	c, svc := newClient(t)
	created, err := svc.CreateTrack(t.Context(), track.Input{
		Title: "Notas", Modules: []track.ModuleInput{{Title: "M", Steps: []track.StepInput{{Title: "S"}}}},
	}, track.SourceManual)
	if err != nil {
		t.Fatal(err)
	}
	d, _ := svc.GetDetail(t.Context(), created.Track.Slug)
	stepID := d.Modules[0].Steps[0].ID.String()

	send := func(notes, seq string) int {
		var buf strings.Builder
		mw := multipart.NewWriter(&buf)
		_ = mw.WriteField("notes", notes)
		_ = mw.WriteField("session", "pagina1")
		_ = mw.WriteField("seq", seq)
		_ = mw.Close()
		req, _ := http.NewRequest(http.MethodPost, c.base+"/steps/"+stepID+"/notes", strings.NewReader(buf.String()))
		req.Header.Set("Content-Type", mw.FormDataContentType())
		req.Header.Set("Sec-Fetch-Site", "same-origin")
		res, err := c.http.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		return res.StatusCode
	}
	long := strings.Repeat("ação ", 3000)
	if code := send(long, "7"); code != http.StatusOK {
		t.Fatalf("multipart notes = %d", code)
	}
	if code := send("antigo", "6"); code != http.StatusOK {
		t.Fatalf("older notes = %d", code)
	}
	st, _ := svc.GetStep(t.Context(), d.Modules[0].Steps[0].ID)
	if st.Notes != strings.TrimSpace(long) && st.Notes != long {
		t.Errorf("notes = %d chars, want the newest save", len(st.Notes))
	}
}

func TestNotesAreRenderedAsMarkdown(t *testing.T) {
	c, svc := newClient(t)
	created, err := svc.CreateTrack(t.Context(), track.Input{
		Title: "Markdown", Modules: []track.ModuleInput{{Title: "M", Steps: []track.StepInput{{
			Title: "S", Description: "Use `ip neigh` para ver a tabela ARP",
		}}}},
	}, track.SourceManual)
	if err != nil {
		t.Fatal(err)
	}
	d, _ := svc.GetDetail(t.Context(), created.Track.Slug)
	stepID := d.Modules[0].Steps[0].ID
	notes := "**importante**\n\n05/12/2026 (Claude): resumo\n<script>alert(1)</script>"
	if _, err := svc.UpdateStep(t.Context(), stepID, track.StepPatch{Notes: &notes}); err != nil {
		t.Fatal(err)
	}

	code, body := c.get("/t/" + created.Track.Slug + "?step=" + stepID.String())
	if code != http.StatusOK {
		t.Fatalf("track page = %d", code)
	}
	for _, want := range []string{"<code>ip neigh</code>", "<strong>importante</strong>", "<h3>05/12/2026 · Claude</h3>", "is-reading"} {
		if !strings.Contains(body, want) {
			t.Errorf("track page misses %q", want)
		}
	}
	if strings.Contains(body, "<script>alert") {
		t.Error("raw HTML from notes reached the page")
	}

	code, raw := c.get("/steps/" + stepID.String() + "/notes")
	var view struct{ HTML, Notes string }
	if err := json.Unmarshal([]byte(raw), &view); err != nil || code != http.StatusOK {
		t.Fatalf("notes view = %d %q (%v)", code, raw, err)
	}
	if !strings.Contains(view.HTML, "<strong>importante</strong>") || strings.Contains(view.HTML, "<script>alert") || view.Notes != notes {
		t.Errorf("notes view = %+v", view)
	}
}

func TestClaudeNotesShowAsCards(t *testing.T) {
	c, svc := newClient(t)
	created, _ := svc.CreateTrack(t.Context(), track.Input{
		Title: "Cards", Modules: []track.ModuleInput{{Title: "M", Steps: []track.StepInput{{Title: "S"}}}},
	}, track.SourceMCP)
	d, _ := svc.GetDetail(t.Context(), created.Track.Slug)
	stepID := d.Modules[0].Steps[0].ID
	note, err := svc.AddStepNote(t.Context(), stepID, "Use `arp -a` e <MAC>")
	if err != nil {
		t.Fatal(err)
	}

	_, body := c.get("/t/" + created.Track.Slug + "?step=" + stepID.String())
	for _, want := range []string{"Notas do Claude", "claude-note", "<code>arp -a</code>", "&lt;MAC&gt;", "/notes/" + note.ID.String() + "/delete"} {
		if !strings.Contains(body, want) {
			t.Errorf("page misses %q", want)
		}
	}
	res := c.post("/notes/"+note.ID.String()+"/delete", nil)
	if res.StatusCode != http.StatusSeeOther || !strings.Contains(res.Header.Get("Location"), stepID.String()) {
		t.Fatalf("delete = %d %s", res.StatusCode, res.Header.Get("Location"))
	}
	if _, body = c.get("/t/" + created.Track.Slug + "?step=" + stepID.String()); strings.Contains(body, "Notas do Claude") {
		t.Error("note still shown after delete")
	}
}

type upload struct{ name, content string }

// postFiles sends the "Arquivo" form.
func (c *client) postFiles(stepID, title string, ups ...upload) *http.Response {
	c.t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	_ = mw.WriteField("title", title)
	for _, u := range ups {
		fw, _ := mw.CreateFormFile("file", u.name)
		_, _ = fw.Write([]byte(u.content))
	}
	_ = mw.Close()
	req, _ := http.NewRequest(http.MethodPost, c.base+"/steps/"+stepID+"/files", &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	res, err := c.http.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	res.Body.Close()
	return res
}

func (c *client) getRaw(path string) *http.Response {
	c.t.Helper()
	res, err := c.http.Get(c.base + path)
	if err != nil {
		c.t.Fatal(err)
	}
	return res
}

const pdfBytes = "%PDF-1.7\n1 0 obj << /Type /Catalog >> endobj\n%%EOF\n"

func TestFileMaterials(t *testing.T) {
	c, svc := newClient(t)
	created, _ := svc.CreateTrack(t.Context(), track.Input{
		Title: "Arquivos", Modules: []track.ModuleInput{{Title: "M", Steps: []track.StepInput{{Title: "S"}}}},
	}, track.SourceManual)
	d, _ := svc.GetDetail(t.Context(), created.Track.Slug)
	step := d.Modules[0].Steps[0].ID.String()

	// A PDF with a title, then several files at once (one of them refused).
	if res := c.postFiles(step, "Apostila de redes", upload{"apostila.pdf", pdfBytes}); res.StatusCode != http.StatusSeeOther {
		t.Fatalf("upload pdf = %d", res.StatusCode)
	}
	res := c.postFiles(step, "ignorado", upload{"resumo.md", "# Resumo\n\n- `ip a`"}, upload{"x.svg", "<svg/>"}, upload{"grande.txt", strings.Repeat("a", testMaxUpload+1)})
	if res.StatusCode != http.StatusSeeOther {
		t.Fatalf("multi upload = %d", res.StatusCode)
	}
	_, body := c.get(res.Header.Get("Location"))
	for _, want := range []string{"x.svg: tipo de arquivo não aceito", "grande.txt: passa de 0 MB"} {
		if !strings.Contains(body, want) {
			t.Errorf("flash misses %q", want)
		}
	}

	sd, _ := svc.GetStep(t.Context(), d.Modules[0].Steps[0].ID)
	if len(sd.Resources) != 2 {
		t.Fatalf("want 2 materials, got %+v", sd.Resources)
	}
	pdf, md := sd.Resources[0], sd.Resources[1]
	if pdf.Kind != track.KindFile || pdf.Title != "Apostila de redes" || pdf.FileName != "apostila.pdf" || pdf.FileSize != int64(len(pdfBytes)) {
		t.Errorf("pdf = %+v", pdf)
	}
	if md.Title != "resumo" {
		t.Errorf("with several files the title comes from the name: %+v", md)
	}

	// The track page shows the cards; the files are served with safe headers.
	_, page := c.get("/t/" + created.Track.Slug + "?step=" + step)
	for _, want := range []string{"Apostila de redes", "PDF · ", "/files/" + pdf.ID.String(), `hx-get="/resources/` + pdf.ID.String() + `/preview"`} {
		if !strings.Contains(page, want) {
			t.Errorf("page misses %q", want)
		}
	}
	r := c.getRaw("/files/" + pdf.ID.String())
	got, _ := io.ReadAll(r.Body)
	r.Body.Close()
	if r.StatusCode != http.StatusOK || string(got) != pdfBytes || r.Header.Get("Content-Type") != "application/pdf" ||
		!strings.HasPrefix(r.Header.Get("Content-Disposition"), "inline") || r.Header.Get("X-Frame-Options") != "SAMEORIGIN" {
		t.Errorf("serve pdf = %d %v", r.StatusCode, r.Header)
	}
	r = c.getRaw("/files/" + md.ID.String() + "?download=1")
	r.Body.Close()
	if !strings.HasPrefix(r.Header.Get("Content-Disposition"), "attachment") || !strings.Contains(r.Header.Get("Content-Security-Policy"), "sandbox") {
		t.Errorf("download md headers = %v", r.Header)
	}

	// Previews: Markdown rendered, PDF framed.
	if _, prev := c.get("/resources/" + md.ID.String() + "/preview"); !strings.Contains(prev, "<code>ip a</code>") {
		t.Errorf("md preview = %q", prev)
	}
	if _, prev := c.get("/resources/" + pdf.ID.String() + "/preview"); !strings.Contains(prev, `<iframe class="pdf-frame" src="/files/`+pdf.ID.String()) {
		t.Errorf("pdf preview = %q", prev)
	}
	// A link resource has no file.
	if code, _ := c.get("/files/00000000-0000-0000-0000-000000000000"); code != http.StatusNotFound {
		t.Errorf("unknown file = %d", code)
	}

	// Deleting the material takes the file off the site at once; the bytes
	// are reclaimed by the periodic sweep (see files.Store.Sweep).
	if res := c.post("/resources/"+pdf.ID.String()+"/delete", nil); res.StatusCode != http.StatusSeeOther {
		t.Fatalf("delete = %d", res.StatusCode)
	}
	if code, _ := c.get("/files/" + pdf.ID.String()); code != http.StatusNotFound {
		t.Errorf("deleted file still served: %d", code)
	}
	inUse, _ := svc.FileKeysInUse(t.Context())
	if len(inUse) != 1 {
		t.Errorf("files in use = %v", inUse)
	}
}

func TestNotebookPages(t *testing.T) {
	c, svc := newClient(t)
	ctx := t.Context()
	created, err := svc.CreateTrack(ctx, track.Input{Title: "Teoria da Computação", Modules: []track.ModuleInput{
		{Title: "Autômatos", Steps: []track.StepInput{{Title: "AFD"}}},
	}}, track.SourceManual)
	if err != nil {
		t.Fatal(err)
	}
	d, err := svc.GetDetail(ctx, created.Track.Slug)
	if err != nil {
		t.Fatal(err)
	}
	step := d.Modules[0].Steps[0]

	// A note created from a step opens its own page.
	res := c.post("/anotacoes", url.Values{"title": {"Dúvidas de AFD"}, "kind": {"draft"}, "track": {created.Track.ID.String()}, "step": {step.ID.String()}})
	loc := res.Header.Get("Location")
	if res.StatusCode != http.StatusSeeOther || !strings.HasPrefix(loc, "/anotacoes/") {
		t.Fatalf("create = %d %q", res.StatusCode, loc)
	}
	if code, body := c.get(loc); code != http.StatusOK || !strings.Contains(body, "Dúvidas de AFD") || !strings.Contains(body, "Rascunho") {
		t.Fatalf("note page = %d", code)
	}
	// Autosave, then the JSON view the editor reads.
	if res := c.post(loc+"/body", url.Values{"body": {"**estado** inicial"}, "session": {"s1"}, "seq": {"1"}}); res.StatusCode != http.StatusOK {
		t.Fatalf("autosave = %d", res.StatusCode)
	}
	code, body := c.get(loc + "/body")
	var view struct{ Notes, HTML string }
	if code != http.StatusOK || json.Unmarshal([]byte(body), &view) != nil || view.Notes != "**estado** inicial" || !strings.Contains(view.HTML, "<strong>estado</strong>") {
		t.Fatalf("body view = %d %s", code, body)
	}
	// A general note.
	c.post("/anotacoes", url.Values{"title": {"Lista de provas"}, "track": {"geral"}})

	_, body = c.get("/anotacoes")
	if !strings.Contains(body, "Dúvidas de AFD") || !strings.Contains(body, "Lista de provas") {
		t.Error("general page misses a note")
	}
	_, body = c.get("/anotacoes?trilha=geral")
	if strings.Contains(body, "Dúvidas de AFD") || !strings.Contains(body, "Lista de provas") {
		t.Error("general filter")
	}
	_, body = c.get("/anotacoes?q=estado")
	if !strings.Contains(body, "Dúvidas de AFD") || strings.Contains(body, "Lista de provas") {
		t.Error("search")
	}
	// The track's tab and the step panel show the step's note.
	_, body = c.get("/t/" + created.Track.Slug + "?tab=anotacoes")
	if !strings.Contains(body, "Dúvidas de AFD") || strings.Contains(body, "Lista de provas") {
		t.Error("track tab")
	}
	_, body = c.get("/t/" + created.Track.Slug + "?step=" + step.ID.String())
	if !strings.Contains(body, "Anotações deste passo") || !strings.Contains(body, "Dúvidas de AFD") {
		t.Error("step panel")
	}

	// Moving it out of the track, then deleting it.
	if res := c.post(loc+"/edit", url.Values{"title": {"AFD"}, "kind": {"note"}, "track": {""}}); res.StatusCode != http.StatusSeeOther {
		t.Fatalf("edit = %d", res.StatusCode)
	}
	_, body = c.get("/anotacoes?trilha=geral")
	if !strings.Contains(body, "AFD") {
		t.Error("moved note not general")
	}
	if res := c.post(loc+"/pin", url.Values{"pinned": {"true"}, "back": {"https://evil.example/"}}); res.Header.Get("Location") != loc {
		t.Errorf("pin back = %q", res.Header.Get("Location"))
	}
	if res := c.post(loc+"/delete", nil); res.StatusCode != http.StatusSeeOther {
		t.Fatalf("delete = %d", res.StatusCode)
	}
	if code, _ := c.get(loc); code != http.StatusNotFound {
		t.Errorf("deleted note page = %d", code)
	}
}
