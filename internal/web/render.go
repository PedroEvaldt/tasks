package web

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"html/template"
	"io/fs"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/PedroEvaldt/tasks/internal/files"
	"github.com/PedroEvaldt/tasks/internal/track"
)

//go:embed templates/*.html
var templateFS embed.FS

//go:embed static
var staticFS embed.FS

// pages lists the templates rendered as full pages; each is parsed together
// with the layout and the shared partials.
var pages = []string{"login.html", "dashboard.html", "track.html", "new_track.html", "not_found.html", "import.html", "notebook.html", "note.html", "quiz.html"}

func parseTemplates(funcs template.FuncMap) (map[string]*template.Template, error) {
	out := map[string]*template.Template{}
	for _, page := range pages {
		t, err := template.New(page).Funcs(funcs).ParseFS(templateFS,
			"templates/layout.html", "templates/partials.html", "templates/"+page)
		if err != nil {
			return nil, fmt.Errorf("parse %s: %w", page, err)
		}
		out[page] = t
	}
	return out, nil
}

// staticVersion is a hash of the embedded assets, appended to their URLs so
// browsers fetch them again after a deploy.
func staticVersion() (string, error) {
	h := sha256.New()
	var paths []string
	err := fs.WalkDir(staticFS, "static", func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			paths = append(paths, path)
		}
		return err
	})
	if err != nil {
		return "", err
	}
	sort.Strings(paths)
	for _, p := range paths {
		b, err := staticFS.ReadFile(p)
		if err != nil {
			return "", err
		}
		h.Write([]byte(p))
		h.Write(b)
	}
	return hex.EncodeToString(h.Sum(nil))[:12], nil
}

func templateFuncs(version string, now func() time.Time, loc *time.Location) template.FuncMap {
	return template.FuncMap{
		"static": func(path string) string { return "/static/" + path + "?v=" + version },
		"trackStatus": func(s string) string {
			return map[string]string{
				track.StatusActive: "Ativa", track.StatusPaused: "Pausada",
				track.StatusDone: "Concluída", track.StatusArchived: "Arquivada",
			}[s]
		},
		"stepStatus": func(s string) string {
			return map[string]string{
				track.StepTodo: "A fazer", track.StepDoing: "Em andamento",
				track.StepDone: "Feito", track.StepSkipped: "Pulado",
			}[s]
		},
		"kind": func(s string) string {
			return map[string]string{
				track.KindYouTube: "YouTube", track.KindCourse: "Curso",
				track.KindArticle: "Artigo", track.KindOther: "Link", track.KindFile: "Arquivo",
			}[s]
		},
		"source": func(s string) string {
			return map[string]string{
				track.SourceManual: "criada à mão", track.SourceImport: "importada", track.SourceMCP: "criada pelo Claude",
			}[s]
		},
		"activity": activityLabel,
		"clock":    clock,
		"ago":      func(t time.Time) string { return ago(t, now()) },
		"isTrue":   func(p *bool) bool { return p != nil && *p },
		"ptrIs":    func(p *int, i int) bool { return p != nil && *p == i },
		"letter":   func(i int) string { return string(rune('A' + i%26)) },
		"deref": func(p *int) int {
			if p == nil {
				return 0
			}
			return *p
		},
		"date":          func(t time.Time) string { return t.In(loc).Format("02/01/2006") },
		"icon":          icon,
		"markdown":      markdown,
		"fileURL":       fileURL,
		"humanSize":     humanSize,
		"fileIcon":      fileIcon,
		"fileLabel":     func(mimeType string) string { return files.TypeByMIME(mimeType).Label },
		"canPreview":    func(mimeType string) bool { return files.TypeByMIME(mimeType).Preview != files.PreviewNone },
		"accept":        files.Accept,
		"notesMarkdown": notesMarkdown,
		// dict builds a map so a template can pass several values to another.
		"dict": func(pairs ...any) (map[string]any, error) {
			if len(pairs)%2 != 0 {
				return nil, fmt.Errorf("dict: odd number of arguments")
			}
			m := make(map[string]any, len(pairs)/2)
			for i := 0; i < len(pairs); i += 2 {
				k, ok := pairs[i].(string)
				if !ok {
					return nil, fmt.Errorf("dict: key %v is not a string", pairs[i])
				}
				m[k] = pairs[i+1]
			}
			return m, nil
		},
		"kindIcon":  kindIcon,
		"noteKind":  kindLabel,
		"noteTitle": noteTitle,
		"excerpt":   excerpt,
		"add":       func(a, b int) int { return a + b },
		// pct is a out of b as a whole percentage, 0 when b is 0.
		"pct": func(a, b int) int {
			if b <= 0 {
				return 0
			}
			return a * 100 / b
		},
		"plural": plural,
		"host":   host,
		"kindNoun": func(s string) string {
			return map[string]string{
				track.KindYouTube: "vídeo", track.KindCourse: "curso",
				track.KindArticle: "artigo", track.KindOther: "link", track.KindFile: "arquivo",
			}[s]
		},
		// finished counts the done or skipped steps of a module.
		"finished": func(steps []track.Step) int {
			n := 0
			for _, st := range steps {
				if st.Status == track.StepDone || st.Status == track.StepSkipped {
					n++
				}
			}
			return n
		},
		// firstOpenVideo is the resource whose player loads with the page:
		// the first YouTube video of the step not watched yet.
		"firstOpenVideo": func(res []track.Resource) string {
			for _, r := range res {
				if r.Kind == track.KindYouTube && r.CompletedAt == nil && r.LinkStatus != track.LinkBroken {
					return r.ID.String()
				}
			}
			return ""
		},
	}
}

// plural picks the singular or plural noun for n: "1 passo", "3 passos".
func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

// host is the site of a link, without "www.".
func host(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return strings.TrimPrefix(u.Hostname(), "www.")
}

func activityLabel(kind string) string {
	labels := map[string]string{
		"track_created":      "trilha criada",
		"steps_added":        "passos adicionados",
		"step_added":         "passo adicionado",
		"module_added":       "módulo adicionado",
		"resource_added":     "recurso adicionado",
		"resource_completed": "recurso concluído",
		"resource_updated":   "progresso anotado",
		"step_status":        "passo atualizado",
		"track_status":       "status da trilha alterado",
		"notebook_note":      "anotação criada",
		"summary_added":      "resumo criado",
		"quiz_added":         "questões criadas",
	}
	if l, ok := labels[kind]; ok {
		return l
	}
	return kind
}

// clock formats seconds as m:ss or h:mm:ss.
func clock(seconds int) string {
	if seconds < 0 {
		seconds = 0
	}
	h, m, s := seconds/3600, seconds%3600/60, seconds%60
	if h > 0 {
		return fmt.Sprintf("%d:%02d:%02d", h, m, s)
	}
	return fmt.Sprintf("%d:%02d", m, s)
}

// ago describes how long ago t was, in days.
func ago(t, now time.Time) string {
	days := int(now.Sub(t).Hours() / 24)
	switch {
	case days <= 0:
		return "hoje"
	case days == 1:
		return "ontem"
	case days < 30:
		return fmt.Sprintf("há %d dias", days)
	case days < 60:
		return "há 1 mês"
	default:
		return fmt.Sprintf("há %d meses", days/30)
	}
}

// render writes a full page. Templates render into a buffer first so a
// template error never leaves a half-written page.
func (s *Server) render(w http.ResponseWriter, r *http.Request, status int, page string, data any) {
	s.renderTemplate(w, r, status, page, "layout", data)
}

func (s *Server) renderTemplate(w http.ResponseWriter, r *http.Request, status int, page, name string, data any) {
	t, ok := s.tmpl[page]
	if !ok {
		s.serverError(w, r, fmt.Errorf("unknown page %s", page))
		return
	}
	var buf bytes.Buffer
	if err := t.ExecuteTemplate(&buf, name, data); err != nil {
		s.serverError(w, r, fmt.Errorf("render %s/%s: %w", page, name, err))
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_, _ = buf.WriteTo(w)
}

const (
	flashCookie = "trilhas_flash"
	// maxFlashBytes keeps the base64 cookie well under the browsers' 4 KB limit.
	maxFlashBytes = 1500
)

// clip shortens s to at most n bytes without splitting a character.
func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	cut := n - len("…")
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "…"
}

// setFlash stores a one-time message shown on the next page.
func (s *Server) setFlash(w http.ResponseWriter, msg string) {
	msg = clip(msg, maxFlashBytes)
	http.SetCookie(w, &http.Cookie{ //nolint:gosec // Secure follows COOKIE_SECURE: the UI may be served over plain HTTP on the LAN
		Name: flashCookie, Value: base64.RawURLEncoding.EncodeToString([]byte(msg)),
		Path: "/", MaxAge: 60, HttpOnly: true, Secure: s.sessions.secure, SameSite: http.SameSiteStrictMode,
	})
}

// takeFlash reads and clears the one-time message.
func (s *Server) takeFlash(w http.ResponseWriter, r *http.Request) string {
	c, err := r.Cookie(flashCookie)
	if err != nil {
		return ""
	}
	http.SetCookie(w, &http.Cookie{ //nolint:gosec // see setFlash
		Name: flashCookie, Value: "", Path: "/", MaxAge: -1, HttpOnly: true, Secure: s.sessions.secure, SameSite: http.SameSiteStrictMode,
	})
	b, err := base64.RawURLEncoding.DecodeString(c.Value)
	if err != nil || len(b) > maxFlashBytes {
		return ""
	}
	return string(b)
}
