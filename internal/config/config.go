// Package config reads the server configuration from environment variables.
package config

import (
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Config is the validated server configuration.
type Config struct {
	DatabaseURL string
	// HTTPAddr serves the web UI and the import API (LAN or tailnet only).
	HTTPAddr string
	// MCPAddr serves only /mcp. This is the port published to the internet.
	MCPAddr string
	// PublicUIURL is the base URL used in links sent to Claude and Discord.
	PublicUIURL string

	UIPassword    string
	SessionSecret []byte
	CookieSecure  bool

	// MCPToken enables the MCP listener when set.
	MCPToken string
	// APIToken enables POST /api/import when set.
	APIToken string
	// SyncToken enables POST /api/udemy/sync (the browser extension) when set.
	SyncToken string

	StaleAfter time.Duration

	DiscordWebhookURL string
	DigestHour        int
	Location          *time.Location

	// YouTubeCheck turns the oEmbed lookup of YouTube links on or off.
	YouTubeCheck bool

	// FilesDir holds uploaded files; MaxUploadBytes caps each one.
	FilesDir       string
	MaxUploadBytes int64

	// AnthropicAPIKey turns on the summary and question buttons when set.
	AnthropicAPIKey string
	// AIModel is the Claude model those buttons use.
	AIModel string
}

const minSecretLen = 32

// Load builds a Config from getenv (os.Getenv in production) and reports
// every problem it finds at once.
func Load(getenv func(string) string) (Config, error) {
	get := func(key, def string) string {
		if v := strings.TrimSpace(getenv(key)); v != "" {
			return v
		}
		return def
	}

	var problems []string
	cfg := Config{
		DatabaseURL:       get("DATABASE_URL", ""),
		HTTPAddr:          get("HTTP_ADDR", ":8080"),
		MCPAddr:           get("MCP_ADDR", ":8081"),
		PublicUIURL:       strings.TrimRight(get("PUBLIC_UI_URL", "http://localhost:8080"), "/"),
		UIPassword:        getenv("UI_PASSWORD"),
		SessionSecret:     []byte(getenv("SESSION_SECRET")),
		MCPToken:          getenv("MCP_TOKEN"),
		APIToken:          getenv("API_TOKEN"),
		SyncToken:         getenv("SYNC_TOKEN"),
		DiscordWebhookURL: get("DISCORD_WEBHOOK_URL", ""),
		FilesDir:          get("FILES_DIR", "data/files"),
		AnthropicAPIKey:   strings.TrimSpace(getenv("ANTHROPIC_API_KEY")),
		AIModel:           get("AI_MODEL", "claude-opus-5-5"),
	}

	if cfg.DatabaseURL == "" {
		problems = append(problems, "DATABASE_URL is required")
	}
	if len(cfg.UIPassword) < 8 {
		problems = append(problems, "UI_PASSWORD must have at least 8 characters")
	}
	if len(cfg.SessionSecret) < minSecretLen {
		problems = append(problems, fmt.Sprintf("SESSION_SECRET must have at least %d characters", minSecretLen))
	}
	if cfg.MCPToken != "" && len(cfg.MCPToken) < minSecretLen {
		problems = append(problems, fmt.Sprintf("MCP_TOKEN must have at least %d characters", minSecretLen))
	}
	if cfg.APIToken != "" && len(cfg.APIToken) < minSecretLen {
		problems = append(problems, fmt.Sprintf("API_TOKEN must have at least %d characters", minSecretLen))
	}
	if cfg.MCPToken != "" && cfg.MCPToken == cfg.APIToken {
		problems = append(problems, "MCP_TOKEN and API_TOKEN must be different")
	}
	if cfg.SyncToken != "" && len(cfg.SyncToken) < minSecretLen {
		problems = append(problems, fmt.Sprintf("SYNC_TOKEN must have at least %d characters", minSecretLen))
	}
	if cfg.SyncToken != "" && (cfg.SyncToken == cfg.MCPToken || cfg.SyncToken == cfg.APIToken) {
		problems = append(problems, "SYNC_TOKEN must differ from MCP_TOKEN and API_TOKEN")
	}
	if u, err := url.Parse(cfg.PublicUIURL); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		problems = append(problems, "PUBLIC_UI_URL must be an http(s) URL")
	}
	if cfg.DiscordWebhookURL != "" {
		if u, err := url.Parse(cfg.DiscordWebhookURL); err != nil || u.Scheme != "https" || u.Host == "" {
			problems = append(problems, "DISCORD_WEBHOOK_URL must be an https URL")
		}
	}

	var err error
	if cfg.CookieSecure, err = parseBool(get("COOKIE_SECURE", "false")); err != nil {
		problems = append(problems, "COOKIE_SECURE: "+err.Error())
	}
	if cfg.YouTubeCheck, err = parseBool(get("YOUTUBE_CHECK", "true")); err != nil {
		problems = append(problems, "YOUTUBE_CHECK: "+err.Error())
	}

	staleDays, err := strconv.Atoi(get("STALE_DAYS", "7"))
	if err != nil || staleDays < 1 || staleDays > 365 {
		problems = append(problems, "STALE_DAYS must be a number between 1 and 365")
	}
	cfg.StaleAfter = time.Duration(staleDays) * 24 * time.Hour

	uploadMB, err := strconv.Atoi(get("MAX_UPLOAD_MB", "50"))
	if err != nil || uploadMB < 1 || uploadMB > 1024 {
		problems = append(problems, "MAX_UPLOAD_MB must be a number between 1 and 1024")
	}
	cfg.MaxUploadBytes = int64(uploadMB) << 20

	cfg.DigestHour, err = strconv.Atoi(get("DIGEST_HOUR", "9"))
	if err != nil || cfg.DigestHour < 0 || cfg.DigestHour > 23 {
		problems = append(problems, "DIGEST_HOUR must be a number between 0 and 23")
	}

	cfg.Location, err = time.LoadLocation(get("TIMEZONE", "America/Sao_Paulo"))
	if err != nil {
		problems = append(problems, "TIMEZONE: "+err.Error())
	}

	if len(problems) > 0 {
		return Config{}, errors.New("invalid configuration: " + strings.Join(problems, "; "))
	}
	return cfg, nil
}

func parseBool(s string) (bool, error) {
	b, err := strconv.ParseBool(s)
	if err != nil {
		return false, fmt.Errorf("%q is not a boolean", s)
	}
	return b, nil
}
