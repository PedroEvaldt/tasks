// Package importer reads a track written in YAML (or JSON), as Claude
// writes it in a chat, and uploads it to a running server.
package importer

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/PedroEvaldt/tasks/internal/track"
)

// MaxBytes is the largest file accepted.
const MaxBytes = 1 << 20

// fenced finds the first Markdown code block, so a whole chat answer
// ("Aqui está:\n```yaml\n...\n```") can be pasted as is.
var fenced = regexp.MustCompile("(?s)```[A-Za-z]*[ \t]*\r?\n(.*?)\r?\n[ \t]*```")

func invalid(msg string) error {
	return &track.ValidationError{Problems: []string{msg}}
}

// Parse decodes one track. Unknown keys are errors, so a typo such as
// "titel" is reported instead of silently dropped.
func Parse(data []byte) (track.Input, error) {
	if len(data) > MaxBytes {
		return track.Input{}, invalid(fmt.Sprintf("arquivo passa de %d KB", MaxBytes>>10))
	}
	text := string(data)
	if m := fenced.FindStringSubmatch(text); m != nil {
		text = m[1]
	}
	if strings.TrimSpace(text) == "" {
		return track.Input{}, invalid("arquivo vazio")
	}

	dec := yaml.NewDecoder(strings.NewReader(text))
	dec.KnownFields(true)
	var in track.Input
	if err := dec.Decode(&in); err != nil {
		return track.Input{}, invalid("YAML inválido: " + strings.TrimPrefix(err.Error(), "yaml: "))
	}
	var extra any
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		return track.Input{}, invalid("envie uma trilha por arquivo (há mais de um documento YAML)")
	}
	return in, nil
}

// Prompt is what to ask Claude for when the MCP connector is not at hand.
const Prompt = `Monte uma trilha de estudos sobre <TEMA> e me devolva SOMENTE um bloco YAML neste formato:

title: Título curto da trilha
goal: O que vou conseguir fazer no fim
description: Uma ou duas frases sobre a trilha
modules:
  - title: Nome do módulo
    steps:
      - title: Nome do passo
        description: O que estudar neste passo
        resources:
          - kind: youtube   # youtube, course, article ou other
            url: https://www.youtube.com/watch?v=...
            title: Título do vídeo

Regras:
- Coloque só vídeos e cursos que você tem certeza de que existem. No YouTube, use links de vídeos individuais, não de playlists.
- Organize em 3 a 8 módulos, com passos curtos e na ordem em que devo estudar.
- Não escreva nada fora do bloco YAML.`

// Result is the server's answer to an upload.
type Result struct {
	Slug     string   `json:"slug"`
	URL      string   `json:"url"`
	Warnings []string `json:"warnings,omitempty"`
	Errors   []string `json:"errors,omitempty"`
}

// Upload sends a track file to POST {server}/api/import.
func Upload(ctx context.Context, client *http.Client, server, token string, data []byte) (Result, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(server, "/")+"/api/import", bytes.NewReader(data))
	if err != nil {
		return Result{}, fmt.Errorf("build request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/yaml")
	resp, err := client.Do(req)
	if err != nil {
		return Result{}, fmt.Errorf("upload: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	var res Result
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return Result{}, fmt.Errorf("read response: %w", err)
	}
	if err := json.Unmarshal(body, &res); err != nil && resp.StatusCode == http.StatusCreated {
		return Result{}, fmt.Errorf("decode response: %w", err)
	}
	switch {
	case resp.StatusCode == http.StatusCreated:
		return res, nil
	case len(res.Errors) > 0:
		return res, &track.ValidationError{Problems: res.Errors}
	default:
		return res, fmt.Errorf("server answered %s: %s", resp.Status, strings.TrimSpace(string(body)))
	}
}
