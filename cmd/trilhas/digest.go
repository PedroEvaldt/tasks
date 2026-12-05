package main

import (
	"errors"
	"fmt"
	"log/slog"
	"os"

	"github.com/spf13/cobra"

	"github.com/PedroEvaldt/tasks/internal/config"
	"github.com/PedroEvaldt/tasks/internal/db"
	"github.com/PedroEvaldt/tasks/internal/notify"
	"github.com/PedroEvaldt/tasks/internal/track"
)

func digestCmd(logger *slog.Logger) *cobra.Command {
	var now bool
	cmd := &cobra.Command{
		Use:   "digest",
		Short: "Print the Discord digest of stale tracks, or send it with --now",
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg, err := config.Load(os.Getenv)
			if err != nil {
				return err
			}
			pool, err := db.NewPool(cmd.Context(), cfg.DatabaseURL)
			if err != nil {
				return err
			}
			defer pool.Close()
			svc := track.NewService(pool, track.Options{StaleAfter: cfg.StaleAfter, Logger: logger})
			d := newDigest(cfg, svc, logger)

			if !now {
				list, err := svc.ListOverviews(cmd.Context())
				if err != nil {
					return err
				}
				msg := d.Message(list)
				if msg == "" {
					msg = "(nenhuma trilha parada: nada seria enviado)"
				}
				fmt.Println(msg)
				return nil
			}
			if cfg.DiscordWebhookURL == "" {
				return errors.New("DISCORD_WEBHOOK_URL is empty")
			}
			n, err := d.SendNow(cmd.Context())
			if err != nil {
				return err
			}
			fmt.Printf("digest sent with %d stale tracks\n", n)
			return nil
		},
	}
	cmd.Flags().BoolVar(&now, "now", false, "send to Discord instead of printing")
	return cmd
}

func newDigest(cfg config.Config, svc *track.Service, logger *slog.Logger) *notify.Digest {
	return notify.New(notify.Options{
		Source:      svc,
		WebhookURL:  cfg.DiscordWebhookURL,
		Hour:        cfg.DigestHour,
		Location:    cfg.Location,
		PublicUIURL: cfg.PublicUIURL,
		StaleDays:   int(cfg.StaleAfter.Hours() / 24),
		Logger:      logger,
	})
}
