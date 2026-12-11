package config

import (
	"strings"
	"testing"
	"time"
)

func env(overrides map[string]string) func(string) string {
	base := map[string]string{
		"DATABASE_URL":   "postgres://u:p@localhost/db",
		"UI_PASSWORD":    "correct horse",
		"SESSION_SECRET": strings.Repeat("s", 32),
	}
	for k, v := range overrides {
		base[k] = v
	}
	return func(k string) string { return base[k] }
}

func TestLoadDefaults(t *testing.T) {
	cfg, err := Load(env(nil))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.HTTPAddr != ":8080" || cfg.MCPAddr != ":8081" {
		t.Errorf("addrs = %q %q", cfg.HTTPAddr, cfg.MCPAddr)
	}
	if cfg.StaleAfter != 7*24*time.Hour {
		t.Errorf("StaleAfter = %v", cfg.StaleAfter)
	}
	if cfg.DigestHour != 9 || cfg.Location.String() != "America/Sao_Paulo" {
		t.Errorf("digest = %d %v", cfg.DigestHour, cfg.Location)
	}
	if !cfg.YouTubeCheck || cfg.CookieSecure {
		t.Errorf("bools = %v %v", cfg.YouTubeCheck, cfg.CookieSecure)
	}
	if cfg.MCPToken != "" {
		t.Errorf("MCPToken should be empty by default")
	}
	if cfg.FilesDir != "data/files" || cfg.MaxUploadBytes != 50<<20 {
		t.Errorf("files = %q %d", cfg.FilesDir, cfg.MaxUploadBytes)
	}
}

func TestLoadAI(t *testing.T) {
	cfg, err := Load(env(nil))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.AnthropicAPIKey != "" || cfg.AIModel != "claude-opus-5-5" {
		t.Errorf("defaults = %q %q", cfg.AnthropicAPIKey, cfg.AIModel)
	}
	cfg, err = Load(env(map[string]string{"ANTHROPIC_API_KEY": " sk-test ", "AI_MODEL": "claude-haiku-5-5"}))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.AnthropicAPIKey != "sk-test" || cfg.AIModel != "claude-haiku-5-5" {
		t.Errorf("set = %q %q", cfg.AnthropicAPIKey, cfg.AIModel)
	}
}

func TestLoadTrimsPublicURL(t *testing.T) {
	cfg, err := Load(env(map[string]string{"PUBLIC_UI_URL": "http://proxmox:8080/"}))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.PublicUIURL != "http://proxmox:8080" {
		t.Errorf("PublicUIURL = %q", cfg.PublicUIURL)
	}
}

func TestLoadRejectsBadValues(t *testing.T) {
	cases := map[string]map[string]string{
		"missing db":        {"DATABASE_URL": ""},
		"short password":    {"UI_PASSWORD": "short"},
		"short secret":      {"SESSION_SECRET": "abc"},
		"short mcp token":   {"MCP_TOKEN": "abc"},
		"same tokens":       {"MCP_TOKEN": strings.Repeat("t", 32), "API_TOKEN": strings.Repeat("t", 32)},
		"short sync token":  {"SYNC_TOKEN": "curto"},
		"sync token reused": {"API_TOKEN": strings.Repeat("t", 32), "SYNC_TOKEN": strings.Repeat("t", 32)},
		"bad stale days":    {"STALE_DAYS": "0"},
		"bad digest hour":   {"DIGEST_HOUR": "24"},
		"bad timezone":      {"TIMEZONE": "Mars/Base"},
		"http webhook":      {"DISCORD_WEBHOOK_URL": "http://discord.com/api/webhooks/1"},
		"bad public url":    {"PUBLIC_UI_URL": "proxmox:8080"},
		"bad cookie secure": {"COOKIE_SECURE": "maybe"},
		"bad upload size":   {"MAX_UPLOAD_MB": "0"},
	}
	for name, overrides := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := Load(env(overrides)); err == nil {
				t.Fatal("expected an error")
			}
		})
	}
}
