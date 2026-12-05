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

	"github.com/PedroEvaldt/tasks/internal/config"
	"github.com/PedroEvaldt/tasks/internal/db"
	"github.com/PedroEvaldt/tasks/internal/db/migrations"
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

	ui, err := web.New(web.Options{
		Service:       svc,
		Password:      cfg.UIPassword,
		SessionSecret: cfg.SessionSecret,
		CookieSecure:  cfg.CookieSecure,
		APIToken:      cfg.APIToken,
		PublicURL:     cfg.PublicUIURL,
		Location:      cfg.Location,
		Logger:        logger,
	})
	if err != nil {
		return err
	}

	servers := []*http.Server{newServer(cfg.HTTPAddr, ui.Handler())}
	if cfg.MCPToken != "" {
		servers = append(servers, newServer(cfg.MCPAddr, mcpserver.Handler(mcpserver.Options{
			Service:     svc,
			Token:       cfg.MCPToken,
			PublicUIURL: cfg.PublicUIURL,
			Logger:      logger,
			Location:    cfg.Location,
		})))
	} else {
		logger.Warn("MCP_TOKEN is empty: the MCP endpoint is disabled")
	}
	if cfg.DiscordWebhookURL != "" {
		go newDigest(cfg, svc, logger).Run(ctx)
	}
	return run(ctx, logger, servers)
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
