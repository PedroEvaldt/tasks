package main

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"time"

	"github.com/spf13/cobra"

	"github.com/PedroEvaldt/tasks/internal/importer"
	"github.com/PedroEvaldt/tasks/internal/track"
)

func importCmd() *cobra.Command {
	var server string
	cmd := &cobra.Command{
		Use:   "import <file.yaml | ->",
		Short: "Send a track file to a running server (POST /api/import)",
		Long: "Reads a track in YAML or JSON (a whole chat answer with a ```yaml block works too)\n" +
			"and creates it on the server. The token comes from $TRILHAS_API_TOKEN.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			token := os.Getenv("TRILHAS_API_TOKEN")
			if token == "" {
				return errors.New("set TRILHAS_API_TOKEN to the server's API_TOKEN")
			}
			data, err := readInput(args[0])
			if err != nil {
				return err
			}
			client := &http.Client{Timeout: 60 * time.Second}
			res, err := importer.Upload(cmd.Context(), client, server, token, data)
			var ve *track.ValidationError
			if errors.As(err, &ve) {
				for _, p := range ve.Problems {
					fmt.Fprintln(os.Stderr, "-", p)
				}
				return errors.New("the track was not imported")
			}
			if err != nil {
				return err
			}
			fmt.Println("Trilha criada:", res.URL)
			for _, w := range res.Warnings {
				fmt.Println("atenção:", w)
			}
			return nil
		},
	}
	defaultServer := os.Getenv("TRILHAS_URL")
	if defaultServer == "" {
		defaultServer = "http://localhost:8080"
	}
	cmd.Flags().StringVar(&server, "server", defaultServer, "server base URL (default $TRILHAS_URL)")
	return cmd
}

func readInput(path string) ([]byte, error) {
	var r io.Reader = os.Stdin
	if path != "-" {
		f, err := os.Open(path) //nolint:gosec // the user names the file to send
		if err != nil {
			return nil, err
		}
		defer func() { _ = f.Close() }()
		r = f
	}
	data, err := io.ReadAll(io.LimitReader(r, importer.MaxBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	return data, nil
}
