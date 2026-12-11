// Command trilhas serves the learning-track tracker and its MCP endpoint.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/spf13/cobra"
	_ "time/tzdata" // the runtime image may not ship a timezone database

	"github.com/PedroEvaldt/tasks/internal/ai"
	"github.com/PedroEvaldt/tasks/internal/config"
	"github.com/PedroEvaldt/tasks/internal/db"
	"github.com/PedroEvaldt/tasks/internal/db/migrations"
	"github.com/PedroEvaldt/tasks/internal/fetch"
	"github.com/PedroEvaldt/tasks/internal/files"
	"github.com/PedroEvaldt/tasks/internal/mcpserver"
	"github.com/PedroEvaldt/tasks/internal/track"
	"github.com/PedroEvaldt/tasks/internal/web"
	"github.com/PedroEvaldt/tasks/internal/youtube"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	root := &cobra.Command{
		Use:           "trilhas",
		Short:         "Self-hosted tracker for learning tracks",
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	root.AddCommand(serveCmd(logger), importCmd(), digestCmd(logger))

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := root.ExecuteContext(ctx)
	stop()
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func serveCmd(logger *slog.Logger) *cobra.Command {
	return &cobra.Command{
		Use:   "serve",
		Short: "Run the web UI and the MCP endpoint",
		RunE: func(cmd *cobra.Command, _ []string) error {
			return serve(cmd.Context(), logger)
		},
	}
}

func serve(ctx context.Context, logger *slog.Logger) error {
	cfg, err := config.Load(os.Getenv)
	if err != nil {
		return err
	}
	pool, err := db.NewPool(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()
	if err := db.Migrate(ctx, pool, migrations.FS, logger); err != nil {
		return err
	}

	opts := track.Options{StaleAfter: cfg.StaleAfter, Logger: logger}
	if cfg.YouTubeCheck {
		opts.Videos = youtube.NewChecker()
	}
	svc := track.NewService(pool, opts)

	store, err := files.NewStore(cfg.FilesDir)
	if err != nil {
		return err
	}
	go sweepFiles(ctx, svc, store, logger)

	var gen ai.Generator
	if cfg.AnthropicAPIKey != "" {
		gen = ai.New(cfg.AnthropicAPIKey, cfg.AIModel)
		logger.Info("Claude summaries and questions on", slog.String("model", cfg.AIModel))
	}

	ui, err := web.New(web.Options{
		Service:        svc,
		Password:       cfg.UIPassword,
		SessionSecret:  cfg.SessionSecret,
		CookieSecure:   cfg.CookieSecure,
		APIToken:       cfg.APIToken,
		SyncToken:      cfg.SyncToken,
		PublicURL:      cfg.PublicUIURL,
		Files:          store,
		MaxUploadBytes: cfg.MaxUploadBytes,
		Location:       cfg.Location,
		Logger:         logger,
		AI:             gen,
	})
	if err != nil {
		return err
	}

	uiSrv := newServer(cfg.HTTPAddr, ui.Handler())
	if gen != nil {
		// A summary or a set of questions may take minutes to write.
		uiSrv.WriteTimeout = web.AITimeout + time.Minute
	}
	servers := []*http.Server{uiSrv}
	if cfg.MCPToken != "" {
		mcpSrv := newServer(cfg.MCPAddr, mcpserver.Handler(mcpserver.Options{
			Service:        svc,
			Token:          cfg.MCPToken,
			PublicUIURL:    cfg.PublicUIURL,
			Files:          store,
			Fetcher:        fetch.New(fetchTimeout),
			MaxUploadBytes: cfg.MaxUploadBytes,
			Logger:         logger,
			Location:       cfg.Location,
		}))
		// add_file may download for up to fetchTimeout before answering.
		mcpSrv.WriteTimeout = fetchTimeout + time.Minute
		servers = append(servers, mcpSrv)
	} else {
		logger.Warn("MCP_TOKEN is empty: the MCP endpoint is disabled")
	}
	if cfg.DiscordWebhookURL != "" {
		go newDigest(cfg, svc, logger).Run(ctx)
	}
	return run(ctx, logger, servers)
}

// fetchTimeout bounds a download made by the MCP tool add_file.
const fetchTimeout = 2 * time.Minute

// Retention of stored files no resource points at.
const (
	// deletedFileRetention keeps the file of a deleted material on disk for a
	// day, so the daily backup (database dump, then files archive) never
	// references a file that is already gone.
	deletedFileRetention = 24 * time.Hour
	// unusedFileRetention reclaims files that were never attached to a
	// resource: uploads that failed half way.
	unusedFileRetention = time.Hour
)

// sweepFiles removes stored files no resource points at any more, at
// startup and every six hours. It is the only place files are deleted.
func sweepFiles(ctx context.Context, svc *track.Service, store *files.Store, logger *slog.Logger) {
	ticker := time.NewTicker(6 * time.Hour)
	defer ticker.Stop()
	for {
		if err := sweepOnce(ctx, svc, store, logger, time.Now()); err != nil && ctx.Err() == nil {
			logger.Error("sweep files", slog.Any("error", err))
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func sweepOnce(ctx context.Context, svc *track.Service, store *files.Store, logger *slog.Logger, now time.Time) error {
	inUse, err := svc.FileKeysInUse(ctx)
	if err != nil {
		return err
	}
	deleted, err := svc.DeletedFiles(ctx)
	if err != nil {
		return err
	}
	n, err := store.Sweep(func(key string, modTime time.Time) bool {
		if inUse[key] {
			return false
		}
		if at, ok := deleted[key]; ok {
			return now.Sub(at) >= deletedFileRetention
		}
		return now.Sub(modTime) >= unusedFileRetention
	}, now)
	if err != nil {
		return err
	}
	if n > 0 {
		logger.Info("removed unused files", slog.Int("count", n))
	}
	return svc.ForgetDeletedFiles(ctx, now.Add(-deletedFileRetention))
}

func newServer(addr string, h http.Handler) *http.Server {
	return &http.Server{
		Addr:              addr,
		Handler:           h,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
}

// run starts every server and shuts all of them down when ctx ends or any
// of them fails.
func run(ctx context.Context, logger *slog.Logger, servers []*http.Server) error {
	errc := make(chan error, len(servers))
	for _, srv := range servers {
		go func() {
			logger.Info("listening", slog.String("addr", srv.Addr))
			if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
				errc <- fmt.Errorf("server %s: %w", srv.Addr, err)
			}
		}()
	}

	var runErr error
	select {
	case <-ctx.Done():
	case runErr = <-errc:
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	for _, srv := range servers {
		if err := srv.Shutdown(shutdownCtx); err != nil {
			logger.Error("shutdown", slog.String("addr", srv.Addr), slog.Any("error", err))
		}
	}
	return runErr
}
