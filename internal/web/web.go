// Package web serves the htmx UI: the dashboard, the track roadmap with the
// YouTube player, and the forms to edit tracks by hand.
package web

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"html/template"
	"io/fs"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/PedroEvaldt/tasks/internal/ai"
	"github.com/PedroEvaldt/tasks/internal/files"
	"github.com/PedroEvaldt/tasks/internal/track"
)

// Options configure the UI.
type Options struct {
	Service       *track.Service
	Password      string
	SessionSecret []byte
	CookieSecure  bool
	Logger        *slog.Logger
	// APIToken enables POST /api/import (used by the CLI) when set.
	APIToken string
	// SyncToken enables the browser extension's /api/udemy endpoints when set.
	SyncToken string
	// PublicURL is the UI's base URL, returned in API answers.
	PublicURL string
	// Files stores uploaded materials; nil turns uploads off.
	Files *files.Store
	// MaxUploadBytes caps each uploaded file.
	MaxUploadBytes int64
	// Location is the user's timezone for times shown on the page.
	Location *time.Location
	// Now defaults to time.Now.
	Now func() time.Time
	// AI writes summaries and practice questions; nil hides those buttons.
	AI ai.Generator
}

// Server holds the handlers' dependencies.
type Server struct {
	svc      *track.Service
	tmpl     map[string]*template.Template
	sessions *sessions
	limiter  *limiter
	logger   *slog.Logger
	loc      *time.Location
	now      func() time.Time
	apiToken [32]byte
	apiOn    bool
	syncTok  [32]byte
	syncOn   bool
	public   string
	files    *files.Store
	maxFile  int64
	ai       ai.Generator
	aiSlots  chan struct{}
}

// New parses the templates and builds the server.
func New(opts Options) (*Server, error) {
	if opts.Service == nil {
		return nil, errors.New("web: Service is required")
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.Logger == nil {
		opts.Logger = slog.New(slog.DiscardHandler)
	}
	if opts.Location == nil {
		opts.Location = time.UTC
	}
	if opts.MaxUploadBytes <= 0 {
		opts.MaxUploadBytes = 50 << 20
	}
	version, err := staticVersion()
	if err != nil {
		return nil, fmt.Errorf("hash static files: %w", err)
	}
	tmpl, err := parseTemplates(templateFuncs(version, opts.Now, opts.Location))
	if err != nil {
		return nil, err
	}
	return &Server{
		svc:      opts.Service,
		tmpl:     tmpl,
		sessions: newSessions(opts.SessionSecret, opts.Password, opts.CookieSecure, opts.Now),
		limiter:  newLimiter(opts.Now),
		logger:   opts.Logger,
		loc:      opts.Location,
		now:      opts.Now,
		apiToken: sha256.Sum256([]byte(opts.APIToken)),
		apiOn:    opts.APIToken != "",
		syncTok:  sha256.Sum256([]byte(opts.SyncToken)),
		syncOn:   opts.SyncToken != "",
		public:   strings.TrimRight(opts.PublicURL, "/"),
		files:    opts.Files,
		maxFile:  opts.MaxUploadBytes,
		ai:       opts.AI,
		aiSlots:  make(chan struct{}, 2),
	}, nil
}

const maxFormBytes = 1 << 20

// Handler returns the UI with its middleware: security headers,
// cross-origin protection for every unsafe method, a body size limit and
// the login wall.
func (s *Server) Handler() http.Handler {
	open := http.NewServeMux()
	open.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	static, _ := fs.Sub(staticFS, "static")
	open.Handle("GET /static/", http.StripPrefix("/static/", cacheFor(http.FileServerFS(static), 24*time.Hour)))
	open.HandleFunc("GET /login", s.loginPage)
	open.HandleFunc("POST /login", s.login)
	if s.apiOn {
		open.HandleFunc("POST /api/import", s.apiImport)
	}
	if s.syncOn {
		open.HandleFunc("GET /api/udemy/ping", s.apiSyncPing)
		open.HandleFunc("POST /api/udemy/sync", s.apiUdemySync)
	}

	private := http.NewServeMux()
	private.HandleFunc("POST /logout", s.logout)
	private.HandleFunc("GET /{$}", s.dashboard)
	private.HandleFunc("GET /t/{slug}", s.trackPage)
	private.HandleFunc("GET /tracks/new", s.newTrackPage)
	private.HandleFunc("GET /import", s.importPage)
	private.HandleFunc("POST /import", s.importTrack)
	private.HandleFunc("POST /tracks", s.createTrack)
	private.HandleFunc("POST /tracks/{id}/edit", s.editTrack)
	private.HandleFunc("POST /tracks/{id}/status", s.trackStatus)
	private.HandleFunc("POST /tracks/{id}/delete", s.deleteTrack)
	private.HandleFunc("POST /tracks/{id}/modules", s.addModule)
	private.HandleFunc("POST /modules/{id}/rename", s.renameModule)
	private.HandleFunc("POST /modules/{id}/move", s.moveModule)
	private.HandleFunc("POST /modules/{id}/delete", s.deleteModule)
	private.HandleFunc("POST /modules/{id}/steps", s.addStep)
	private.HandleFunc("POST /steps/{id}/status", s.stepStatus)
	private.HandleFunc("POST /steps/{id}/edit", s.editStep)
	private.HandleFunc("POST /steps/{id}/notes", s.stepNotes)
	private.HandleFunc("GET /steps/{id}/notes", s.stepNotesView)
	private.HandleFunc("POST /notes/{id}/delete", s.deleteStepNote)
	private.HandleFunc("POST /steps/{id}/move", s.moveStep)
	private.HandleFunc("POST /steps/{id}/delete", s.deleteStep)
	private.HandleFunc("POST /steps/{id}/resources", s.addResource)
	private.HandleFunc("POST /resources/{id}/complete", s.completeResource)
	private.HandleFunc("POST /resources/{id}/note", s.resourceNote)
	private.HandleFunc("POST /resources/{id}/progress", s.videoProgress)
	private.HandleFunc("POST /resources/{id}/move", s.moveResource)
	private.HandleFunc("POST /resources/{id}/delete", s.deleteResource)
	private.HandleFunc("POST /steps/{id}/files", s.uploadFiles)
	private.HandleFunc("GET /files/{id}", s.serveFile)
	private.HandleFunc("GET /resources/{id}/preview", s.previewResource)
	private.HandleFunc("GET /anotacoes", s.notebookPage)
	private.HandleFunc("POST /anotacoes", s.createNote)
	private.HandleFunc("GET /anotacoes/{id}", s.notePage)
	private.HandleFunc("GET /anotacoes/{id}/body", s.noteBodyView)
	private.HandleFunc("POST /anotacoes/{id}/body", s.noteBody)
	private.HandleFunc("POST /anotacoes/{id}/edit", s.editNote)
	private.HandleFunc("POST /anotacoes/{id}/pin", s.pinNote)
	private.HandleFunc("POST /anotacoes/{id}/delete", s.deleteNote)
	private.HandleFunc("POST /steps/{id}/resumo", s.generateSummary)
	private.HandleFunc("POST /steps/{id}/questoes", s.generateQuiz)
	private.HandleFunc("GET /questoes/{id}", s.quizPage)
	private.HandleFunc("POST /questoes/{id}/reset", s.resetQuiz)
	private.HandleFunc("POST /questoes/{id}/delete", s.deleteQuiz)
	private.HandleFunc("POST /perguntas/{id}/responder", s.answerQuestion)
	open.Handle("/", s.requireLogin(private))

	cop := http.NewCrossOriginProtection()
	// The extension posts from its own origin with a Bearer token and no
	// cookie, so a forged cross-site request has nothing to ride on.
	cop.AddInsecureBypassPattern("POST /api/udemy/sync")
	return securityHeaders(cop.Handler(s.limitBody(open)))
}

func (s *Server) requireLogin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.sessions.valid(r) {
			next.ServeHTTP(w, r)
			return
		}
		if r.Method == http.MethodGet && r.Header.Get("HX-Request") == "" {
			http.Redirect(w, r, "/login?next="+urlQueryEscape(r.URL.RequestURI()), http.StatusSeeOther) //nolint:gosec // fixed local path
			return
		}
		http.Error(w, "login necessário", http.StatusUnauthorized)
	})
}

// contentSecurityPolicy allows only this site plus what the YouTube IFrame
// API needs. There are no inline scripts or styles.
const contentSecurityPolicy = "default-src 'self'; " +
	"script-src 'self' https://www.youtube.com https://s.ytimg.com; " +
	"frame-src 'self' https://www.youtube.com https://www.youtube-nocookie.com; " +
	"img-src 'self' https://i.ytimg.com data:; " +
	"style-src 'self'; connect-src 'self'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'"

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", contentSecurityPolicy)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		// YouTube's embedded player refuses to play without a Referer, so
		// cross-origin requests carry the origin (never the path).
		h.Set("Referrer-Policy", "strict-origin-when-cross-origin")
		next.ServeHTTP(w, r)
	})
}

// limitBody caps request bodies at 1 MiB, except uploads, which get room
// for maxUploadFiles files of the configured size.
func (s *Server) limitBody(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		limit := int64(maxFormBytes)
		if r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/steps/") && strings.HasSuffix(r.URL.Path, "/files") {
			limit = s.maxFile*maxUploadFiles + maxFormBytes
		}
		r.Body = http.MaxBytesReader(w, r.Body, limit)
		next.ServeHTTP(w, r)
	})
}

func cacheFor(next http.Handler, d time.Duration) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", fmt.Sprintf("public, max-age=%d", int(d.Seconds())))
		next.ServeHTTP(w, r)
	})
}

// fail maps service errors to responses: validation problems go back to
// the page as a flash message, missing rows are 404, anything else is 500.
func (s *Server) fail(w http.ResponseWriter, r *http.Request, err error, back string) {
	var ve *track.ValidationError
	switch {
	case errors.As(err, &ve):
		if r.Header.Get("HX-Request") != "" {
			http.Error(w, strings.Join(ve.Problems, "; "), http.StatusUnprocessableEntity)
			return
		}
		s.setFlash(w, strings.Join(ve.Problems, "\n"))
		http.Redirect(w, r, back, http.StatusSeeOther) //nolint:gosec // back is always built by the handlers, never read from the request
	case errors.Is(err, track.ErrNotFound):
		s.notFound(w, r)
	default:
		s.serverError(w, r, err)
	}
}

func (s *Server) notFound(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("HX-Request") != "" || r.Method != http.MethodGet {
		http.Error(w, "não encontrado", http.StatusNotFound)
		return
	}
	s.render(w, r, http.StatusNotFound, "not_found.html", base{Title: "Não encontrado", LoggedIn: s.sessions.valid(r)})
}

func (s *Server) serverError(w http.ResponseWriter, r *http.Request, err error) {
	s.logger.Error("request failed", slog.String("method", r.Method), slog.String("path", r.URL.Path), slog.Any("error", err))
	http.Error(w, "erro interno", http.StatusInternalServerError)
}

// pathID reads the {id} path value.
func pathID(r *http.Request) (uuid.UUID, bool) {
	id, err := uuid.Parse(r.PathValue("id"))
	return id, err == nil
}
