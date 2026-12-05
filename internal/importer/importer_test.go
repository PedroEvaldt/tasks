package importer

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/PedroEvaldt/tasks/internal/track"
)

const sample = `title: Redes
goal: Entender TCP/IP
modules:
  - title: Fundamentos
    steps:
      - title: Modelo OSI
        resources:
          - kind: youtube
            url: https://youtu.be/dQw4w9WgXcQ
`

func TestParse(t *testing.T) {
	in, err := Parse([]byte(sample))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if in.Title != "Redes" || len(in.Modules) != 1 || in.Modules[0].Steps[0].Resources[0].Kind != "youtube" {
		t.Errorf("parsed = %+v", in)
	}
}

func TestParseFencedChatAnswer(t *testing.T) {
	answer := "Claro! Aqui está a trilha:\n\n```yaml\n" + sample + "```\n\nBons estudos!"
	in, err := Parse([]byte(answer))
	if err != nil || in.Title != "Redes" {
		t.Fatalf("fenced answer: %+v, %v", in, err)
	}
}

func TestParseJSON(t *testing.T) {
	in, err := Parse([]byte(`{"title": "Go", "modules": [{"title": "Base", "steps": [{"title": "Sintaxe"}]}]}`))
	if err != nil || in.Title != "Go" || in.Modules[0].Steps[0].Title != "Sintaxe" {
		t.Fatalf("json: %+v, %v", in, err)
	}
}

func TestParseErrors(t *testing.T) {
	cases := map[string]string{
		"empty":        "  \n",
		"unknown key":  "titel: Redes\n",
		"bad yaml":     "title: [unclosed\n",
		"two docs":     "title: A\n---\ntitle: B\n",
		"wrong type":   "title: Redes\nmodules: nope\n",
		"too large":    strings.Repeat("a", MaxBytes+1),
		"empty fenced": "```yaml\n\n```",
	}
	for name, input := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := Parse([]byte(input))
			var ve *track.ValidationError
			if !errors.As(err, &ve) {
				t.Fatalf("want ValidationError, got %v", err)
			}
		})
	}
}

func TestExampleFileIsValid(t *testing.T) {
	data, err := os.ReadFile("../../docs/example-track.yaml")
	if err != nil {
		t.Fatal(err)
	}
	in, err := Parse(data)
	if err != nil {
		t.Fatalf("example: %v", err)
	}
	if _, err := track.Validate(in); err != nil {
		t.Fatalf("example does not validate: %v", err)
	}
}

func TestUpload(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/import" || r.Header.Get("Authorization") != "Bearer tok" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"slug":"redes","url":"http://x/t/redes","warnings":["w"]}`))
	}))
	defer srv.Close()

	res, err := Upload(context.Background(), srv.Client(), srv.URL+"/", "tok", []byte(sample))
	if err != nil || res.Slug != "redes" || len(res.Warnings) != 1 {
		t.Fatalf("upload = %+v, %v", res, err)
	}
	if _, err := Upload(context.Background(), srv.Client(), srv.URL, "wrong", []byte(sample)); err == nil {
		t.Error("401 should be an error")
	}
	// Validation errors come back as a ValidationError the CLI can print.
	invalidSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"errors":["título da trilha é obrigatório"]}`))
	}))
	defer invalidSrv.Close()
	var ve *track.ValidationError
	if _, err := Upload(context.Background(), invalidSrv.Client(), invalidSrv.URL, "tok", []byte(sample)); !errors.As(err, &ve) {
		t.Errorf("400 with errors should be a ValidationError, got %v", err)
	}
}
