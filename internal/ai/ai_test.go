package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/anthropics/anthropic-sdk-go/v2/option"

	"github.com/PedroEvaldt/tasks/internal/study"
	"github.com/PedroEvaldt/tasks/internal/track"
)

// fakeAPI answers /v1/messages with one streamed message whose text is
// text and whose stop reason is stop. It records the request body.
func fakeAPI(t *testing.T, text, stop string) (*httptest.Server, *map[string]any) {
	t.Helper()
	var got map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/messages" {
			http.NotFound(w, r)
			return
		}
		body, _ := io.ReadAll(r.Body)
		if err := json.Unmarshal(body, &got); err != nil {
			t.Errorf("request body: %v", err)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		send := func(event string, data any) {
			b, _ := json.Marshal(data)
			fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, b)
		}
		send("message_start", map[string]any{"type": "message_start", "message": map[string]any{
			"id": "msg_1", "type": "message", "role": "assistant", "model": "claude-opus-5-5",
			"content": []any{}, "stop_reason": nil, "usage": map[string]any{"input_tokens": 10, "output_tokens": 0},
		}})
		send("content_block_start", map[string]any{"type": "content_block_start", "index": 0, "content_block": map[string]any{"type": "text", "text": ""}})
		// Split the text in two deltas, as the API does.
		half := len(text) / 2
		for _, part := range []string{text[:half], text[half:]} {
			send("content_block_delta", map[string]any{"type": "content_block_delta", "index": 0, "delta": map[string]any{"type": "text_delta", "text": part}})
		}
		send("content_block_stop", map[string]any{"type": "content_block_stop", "index": 0})
		send("message_delta", map[string]any{"type": "message_delta", "delta": map[string]any{"stop_reason": stop}, "usage": map[string]any{"output_tokens": 20}})
		send("message_stop", map[string]any{"type": "message_stop"})
	}))
	t.Cleanup(srv.Close)
	return srv, &got
}

func material() study.Material {
	return study.Material{
		StepTitle: "Autômatos finitos", TrackTitle: "Teoria da Computação", ModuleTitle: "Linguagens regulares",
		Description: "AFD, AFN e a equivalência entre eles.",
		PDFs:        []study.PDF{{Title: "lista.pdf", Data: []byte("%PDF-1.4 fake")}},
	}
}

func TestSummarize(t *testing.T) {
	srv, got := fakeAPI(t, `{"title":"Resumo: autômatos","markdown":"## AFD\n\nUm estado por símbolo."}`, "end_turn")
	c := New("test-key", "", option.WithBaseURL(srv.URL), option.WithMaxRetries(0))

	sum, err := c.Summarize(context.Background(), material())
	if err != nil {
		t.Fatal(err)
	}
	if sum.Title != "Resumo: autômatos" || !strings.Contains(sum.Markdown, "## AFD") {
		t.Fatalf("summary = %+v", sum)
	}

	req := *got
	if req["model"] != DefaultModel {
		t.Errorf("model = %v", req["model"])
	}
	if req["fallbacks"] != "default" {
		t.Errorf("fallbacks = %v, want default for %s", req["fallbacks"], DefaultModel)
	}
	format := req["output_config"].(map[string]any)["format"].(map[string]any)
	if format["type"] != "json_schema" {
		t.Errorf("format = %v", format)
	}
	content := req["messages"].([]any)[0].(map[string]any)["content"].([]any)
	doc := content[0].(map[string]any)
	if doc["type"] != "document" || doc["title"] != "lista.pdf" {
		t.Errorf("first block = %v, want the PDF", doc)
	}
	text := content[1].(map[string]any)["text"].(string)
	if !strings.Contains(text, "AFD, AFN") || !strings.Contains(text, "<material>") {
		t.Errorf("material block = %q", text)
	}
}

func TestQuestions(t *testing.T) {
	answer := `{"title":"Questões: autômatos","questions":[
		{"kind":"choice","prompt":"Quantas transições por símbolo um AFD tem?","options":["Nenhuma","Exatamente uma","Várias"],"correct":1,"answer":"","explanation":"É determinístico."},
		{"kind":"open","prompt":"Explique a construção de subconjuntos.","options":[],"correct":-1,"answer":"Cada estado do AFD é um conjunto de estados do AFN.","explanation":""}
	]}`
	srv, got := fakeAPI(t, answer, "end_turn")
	c := New("test-key", "claude-haiku-5-5", option.WithBaseURL(srv.URL), option.WithMaxRetries(0))

	q, err := c.Questions(context.Background(), material(), 2)
	if err != nil {
		t.Fatal(err)
	}
	if q.Title != "Questões: autômatos" || len(q.Questions) != 2 {
		t.Fatalf("quiz = %+v", q)
	}
	choice, open := q.Questions[0], q.Questions[1]
	if choice.Kind != track.QuestionChoice || choice.Correct == nil || *choice.Correct != 1 || len(choice.Options) != 3 {
		t.Errorf("choice = %+v", choice)
	}
	if open.Kind != track.QuestionOpen || open.Correct != nil || len(open.Options) != 0 || open.Answer == "" {
		t.Errorf("open = %+v", open)
	}
	if _, ok := (*got)["fallbacks"]; ok {
		t.Errorf("fallbacks sent for claude-haiku-5-5, which has none")
	}
	if !strings.Contains(fmt.Sprint((*got)["messages"]), "Escreva 2 questões") {
		t.Errorf("the count is not in the request")
	}
}

func TestErrors(t *testing.T) {
	cases := []struct {
		name, text, stop string
		want             error
	}{
		{"refusal", "", "refusal", ErrRefused},
		{"cut", `{"title":"x","mark`, "max_tokens", ErrTruncated},
		{"not json", "isto não é JSON", "end_turn", ErrBadAnswer},
		{"empty summary", `{"title":"x","markdown":"  "}`, "end_turn", ErrBadAnswer},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv, _ := fakeAPI(t, tc.text, tc.stop)
			c := New("test-key", "", option.WithBaseURL(srv.URL), option.WithMaxRetries(0))
			if _, err := c.Summarize(context.Background(), material()); !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
		})
	}

	t.Run("api error", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = io.WriteString(w, `{"type":"error","error":{"type":"authentication_error","message":"invalid x-api-key"}}`)
		}))
		defer srv.Close()
		c := New("bad", "", option.WithBaseURL(srv.URL), option.WithMaxRetries(0))
		_, err := c.Summarize(context.Background(), material())
		if err == nil || errors.Is(err, ErrBadAnswer) {
			t.Fatalf("err = %v, want the API error", err)
		}
	})
}
