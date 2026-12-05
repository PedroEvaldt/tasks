// Package mcpserver exposes the tracks to Claude as MCP tools over
// Streamable HTTP, behind a static Bearer token (the claude.ai custom
// connector sends it as a fixed header).
package mcpserver

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/PedroEvaldt/tasks/internal/fetch"
	"github.com/PedroEvaldt/tasks/internal/files"
	"github.com/PedroEvaldt/tasks/internal/track"
)

// Instructions tell Claude when and how to use the tools.
const Instructions = `Trilhas keeps the user's learning tracks (study plans) and their progress. The user writes in Portuguese.

- When the user asks for a study plan or learning track, call list_tracks first to avoid duplicates, then create_track with ordered modules, steps and resources.
- Prefer single YouTube video links and courses you are confident exist. YouTube links are checked: any reported in warnings as unavailable must be replaced (add_resource on the same step) or mentioned to the user.
- To answer "onde parei?" / "o que estudar agora?", call list_tracks: each track has its current step and the next resource. Stale tracks are the ones the user forgot; suggest resuming or pausing them.
- When the user reports progress ("terminei", "pulei", "comecei"), call update_step.
- Step descriptions and notes are rendered as Markdown (lists, **bold**, inline code, code blocks, links). Put what to study and how — guides, step-by-step instructions, commands — in the step description (update_step with description, which replaces it; read the current one with get_track first and keep what still matters). Use append_note only for short records of what the user learned or decided: each one is saved as a separate, dated Claude note, and the user's own notes are never changed.
- Never invent ids: take them from list_tracks or get_track. Always give the user the url of the track you touched.
- Materials can also be Markdown documents you write: add_resource with title and content (no url) saves a .md file the user reads on the track page.
- add_file attaches a real file: give the public URL of a PDF, paper, slide deck or image and the server downloads it (only public internet addresses; up to the server's size limit), or send a small file you created as content_base64 with its file_name. Files show up as kind "file".
- delete_note removes one of your own notes (claude_notes). Everything else, including the user's notes, is deleted only in the web UI.`

// Options configure the MCP endpoint.
type Options struct {
	Service *track.Service
	// Token is the Bearer token clients must send.
	Token string
	// PublicUIURL is used to build the links returned to Claude.
	PublicUIURL string
	Logger      *slog.Logger
	// Files stores Markdown materials and files added through MCP.
	Files *files.Store
	// Fetcher downloads files for add_file with a url; nil turns that off.
	Fetcher *fetch.Fetcher
	// MaxUploadBytes caps a downloaded file.
	MaxUploadBytes int64
	// Now defaults to time.Now; used to date appended notes.
	Now      func() time.Time
	Location *time.Location
}

type tools struct {
	svc       *track.Service
	files     *files.Store
	fetcher   *fetch.Fetcher
	maxUpload int64
	ui        string
	now       func() time.Time
	loc       *time.Location
	logs      *slog.Logger
}

// NewServer builds the MCP server with every tool registered.
func NewServer(opts Options) *mcp.Server {
	t := &tools{svc: opts.Service, files: opts.Files, fetcher: opts.Fetcher, maxUpload: opts.MaxUploadBytes, ui: strings.TrimRight(opts.PublicUIURL, "/"), now: opts.Now, loc: opts.Location, logs: opts.Logger}
	if t.now == nil {
		t.now = time.Now
	}
	if t.loc == nil {
		t.loc = time.UTC
	}
	if t.maxUpload <= 0 {
		t.maxUpload = 50 << 20
	}
	if t.logs == nil {
		t.logs = slog.New(slog.DiscardHandler)
	}
	s := mcp.NewServer(&mcp.Implementation{Name: "trilhas", Title: "Trilhas de estudo", Version: "1.0.0"},
		&mcp.ServerOptions{Instructions: Instructions})

	closed, open, destructive := false, true, true
	readOnly := &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed}
	// Write tools add or change rows but never delete anything.
	write := &mcp.ToolAnnotations{DestructiveHint: &closed, OpenWorldHint: &closed}
	mcp.AddTool(s, &mcp.Tool{
		Name:        "list_tracks",
		Description: "List the learning tracks with progress, the current step, the next resource to open and whether the track is stale (forgotten). Use it to answer where the user stopped.",
		Annotations: readOnly,
	}, t.listTracks)
	mcp.AddTool(s, &mcp.Tool{
		Name:        "get_track",
		Description: "Get one track with all its modules, steps (with ids and status) and resources (with watch progress).",
		Annotations: readOnly,
	}, t.getTrack)
	mcp.AddTool(s, &mcp.Tool{
		Name:        "create_track",
		Description: "Create a learning track with its modules, steps and resources in one call. Returns the track url and warnings about links that do not work.",
		Annotations: write,
	}, t.createTrack)
	mcp.AddTool(s, &mcp.Tool{
		Name:        "add_steps",
		Description: "Append steps to a track. They go into the module with the given title, which is created at the end when it does not exist.",
		Annotations: write,
	}, t.addSteps)
	mcp.AddTool(s, &mcp.Tool{
		Name:        "add_resource",
		Description: "Attach a material to a step: a link (YouTube video, course, article), e.g. to replace a broken video, or Markdown content saved as a .md file (summary, cheat sheet, exercises).",
		Annotations: write,
	}, t.addResource)
	mcp.AddTool(s, &mcp.Tool{
		Name:        "update_step",
		Description: "Update a step: change its status, replace its Markdown description (guides, how-tos), and/or append a short dated note.",
		Annotations: write,
	}, t.updateStep)
	mcp.AddTool(s, &mcp.Tool{
		Name:        "update_track",
		Description: "Change a track's status (active, paused, done, archived) or its title, goal or description.",
		Annotations: write,
	}, t.updateTrack)
	mcp.AddTool(s, &mcp.Tool{
		Name:        "add_file",
		Description: "Attach a file to a step: download it from a public URL (a PDF, paper, slides, image) or send a small file you created as base64. PDFs, Markdown, text and images open in the app; Word, PowerPoint, sheets, EPUB and ZIP download.",
		// Downloads from the internet: an open-world tool.
		Annotations: &mcp.ToolAnnotations{DestructiveHint: &closed, OpenWorldHint: &open},
	}, t.addFile)
	mcp.AddTool(s, &mcp.Tool{
		Name:        "delete_note",
		Description: "Delete one of Claude's notes on a step (claude_notes in get_track). The user's own notes cannot be deleted through MCP.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: &destructive, OpenWorldHint: &closed},
	}, t.deleteNote)
	return s
}

// Handler serves only /mcp, behind the Bearer token. Every other path is 404.
func Handler(opts Options) http.Handler {
	server := NewServer(opts)
	streamable := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, &mcp.StreamableHTTPOptions{
		// No session state: every POST is self-contained, which suits a
		// reverse proxy and the newer protocol versions.
		Stateless:    true,
		JSONResponse: true,
		Logger:       opts.Logger,
		// add_file may carry a base64 file of up to 5 MB (about 6.7 MB of
		// text); the SDK's default limit is 4 MiB.
		MaxRequestBodyBytes: 8 << 20,
		// Behind Tailscale Funnel requests reach a local address with the
		// public ts.net Host. DNS rebinding cannot forge the Bearer token,
		// so the SDK's localhost check would only get in the way.
		DisableLocalhostProtection: true,
	})
	want := sha256.Sum256([]byte(opts.Token))
	verify := func(_ context.Context, token string, _ *http.Request) (*auth.TokenInfo, error) {
		got := sha256.Sum256([]byte(token))
		if opts.Token == "" || subtle.ConstantTimeCompare(got[:], want[:]) != 1 {
			return nil, auth.ErrInvalidToken
		}
		return &auth.TokenInfo{UserID: "owner"}, nil
	}
	requireToken := auth.RequireBearerToken(verify, &auth.RequireBearerTokenOptions{
		// A static token has no expiry; rotating MCP_TOKEN revokes it.
		AllowMissingExpiration: true,
	})

	mux := http.NewServeMux()
	mux.Handle("/mcp", requireToken(streamable))
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	return mux
}

// toolError turns service errors into messages Claude can act on; internal
// errors are logged and not shown.
// toolError turns a service error into the message Claude sees; notFound
// is the phrase for a missing id, e.g. "trilha não encontrada".
func (t *tools) toolError(err error, notFound string) error {
	var ve *track.ValidationError
	switch {
	case errors.As(err, &ve):
		return fmt.Errorf("dados inválidos: %s", strings.Join(ve.Problems, "; "))
	case errors.Is(err, track.ErrNotFound):
		return fmt.Errorf("%s; use list_tracks ou get_track para obter ids válidos", notFound)
	default:
		t.logs.Error("mcp tool failed", slog.Any("error", err))
		return errors.New("erro interno no servidor de trilhas")
	}
}

func (t *tools) trackURL(slug string) string {
	return t.ui + "/t/" + url.PathEscape(slug)
}

func parseID(s, what string) (uuid.UUID, error) {
	id, err := uuid.Parse(strings.TrimSpace(s))
	if err != nil {
		return uuid.Nil, fmt.Errorf("%s inválido: use um id de list_tracks ou get_track", what)
	}
	return id, nil
}
