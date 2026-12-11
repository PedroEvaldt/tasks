// Package study gathers what the user has on a step (description, notes,
// Markdown and text materials, PDFs, links) so Claude can summarize it or
// write practice questions about it.
package study

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/PedroEvaldt/tasks/internal/files"
	"github.com/PedroEvaldt/tasks/internal/track"
)

// Doc is a text material (Markdown or plain text) read from the file store.
type Doc struct {
	Title string
	Text  string
	// Cut is true when only the start of the file fit.
	Cut bool
}

// PDF is a PDF material, for models that read documents.
type PDF struct {
	Title string
	Data  []byte
}

// Link is a material that cannot be read here: a video, a course, a page
// or a file of another type.
type Link struct {
	Title string
	Kind  string
	URL   string
	Done  bool
}

// Material is everything the user has on a step.
type Material struct {
	StepID      uuid.UUID
	TrackID     uuid.UUID
	TrackSlug   string
	TrackTitle  string
	ModuleTitle string
	StepTitle   string
	Description string
	UserNotes   string
	ClaudeNotes []string
	// Notes are the notebook notes tied to the step, summaries left out.
	Notes []track.Note
	Docs  []Doc
	PDFs  []PDF
	Links []Link
	// Skipped names materials left out because of a limit.
	Skipped []string
}

// Options bound what Gather reads.
type Options struct {
	// MaxText caps the text of all Markdown and text materials together.
	MaxText int
	// PDFs turns on reading PDF materials, up to MaxPDFBytes in all.
	PDFs        bool
	MaxPDFBytes int64
}

// Defaults for Options.
const (
	DefaultMaxText     = 150_000
	DefaultMaxPDFBytes = 20 << 20
)

// Gather reads a step's material. store may be nil: then no file is read.
func Gather(ctx context.Context, svc *track.Service, store *files.Store, stepID uuid.UUID, opts Options) (Material, error) {
	if opts.MaxText <= 0 {
		opts.MaxText = DefaultMaxText
	}
	if opts.MaxPDFBytes <= 0 {
		opts.MaxPDFBytes = DefaultMaxPDFBytes
	}
	sd, err := svc.GetStep(ctx, stepID)
	if err != nil {
		return Material{}, err
	}
	m := Material{
		StepID: sd.ID, TrackID: sd.TrackID, TrackSlug: sd.TrackSlug, TrackTitle: sd.TrackTitle,
		ModuleTitle: sd.ModuleTitle, StepTitle: sd.Title, Description: sd.Description, UserNotes: sd.Notes,
	}
	for _, n := range sd.ClaudeNotes {
		m.ClaudeNotes = append(m.ClaudeNotes, n.Body)
	}
	notes, err := svc.ListNotes(ctx, track.NoteFilter{StepID: &stepID, Limit: 50})
	if err != nil {
		return Material{}, err
	}
	for _, n := range notes {
		if n.Kind != track.NoteKindSummary && strings.TrimSpace(n.Body) != "" {
			m.Notes = append(m.Notes, n)
		}
	}

	textLeft, pdfLeft := opts.MaxText, opts.MaxPDFBytes
	for _, r := range sd.Resources {
		title := r.Title
		if title == "" {
			title = r.FileName
		}
		if r.Kind != track.KindFile || store == nil || r.FileKey == "" {
			m.Links = append(m.Links, Link{Title: title, Kind: r.Kind, URL: r.URL, Done: r.CompletedAt != nil})
			continue
		}
		switch files.TypeByMIME(r.FileType).Preview {
		case files.PreviewMarkdown, files.PreviewText:
			if textLeft <= 0 {
				m.Skipped = append(m.Skipped, title)
				continue
			}
			text, cut, err := readText(store, r.FileKey, textLeft)
			if err != nil {
				m.Skipped = append(m.Skipped, title)
				continue
			}
			textLeft -= len(text)
			m.Docs = append(m.Docs, Doc{Title: title, Text: text, Cut: cut})
		case files.PreviewPDF:
			if !opts.PDFs {
				m.Links = append(m.Links, Link{Title: title, Kind: "pdf", Done: r.CompletedAt != nil})
				continue
			}
			if r.FileSize > pdfLeft {
				m.Skipped = append(m.Skipped, title)
				continue
			}
			data, err := readAll(store, r.FileKey, pdfLeft)
			if err != nil {
				m.Skipped = append(m.Skipped, title)
				continue
			}
			pdfLeft -= int64(len(data))
			m.PDFs = append(m.PDFs, PDF{Title: title, Data: data})
		default:
			m.Links = append(m.Links, Link{Title: title, Kind: files.TypeByMIME(r.FileType).Label, Done: r.CompletedAt != nil})
		}
	}
	return m, nil
}

var errTooBig = errors.New("file larger than the limit")

func readAll(store *files.Store, key string, limit int64) ([]byte, error) {
	f, err := store.Open(key)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, errTooBig
	}
	return data, nil
}

// readText reads at most limit bytes of a text file, cut at a rune boundary.
func readText(store *files.Store, key string, limit int) (string, bool, error) {
	f, err := store.Open(key)
	if err != nil {
		return "", false, err
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, int64(limit)+1))
	if err != nil {
		return "", false, err
	}
	cut := len(data) > limit
	if cut {
		data = data[:limit]
		for len(data) > 0 && !utf8.Valid(data) {
			data = data[:len(data)-1]
		}
	}
	return string(data), cut, nil
}

// Empty is true when there is nothing to study from but the step's title.
func (m Material) Empty() bool {
	return strings.TrimSpace(m.Description) == "" && strings.TrimSpace(m.UserNotes) == "" &&
		len(m.ClaudeNotes) == 0 && len(m.Notes) == 0 && len(m.Docs) == 0 && len(m.PDFs) == 0
}

// Text is the material as Markdown, PDFs aside (they are sent as
// documents, or listed when they cannot be).
func (m Material) Text() string {
	var b strings.Builder
	fmt.Fprintf(&b, "# %s\n\nTrilha: %s · Módulo: %s\n", m.StepTitle, m.TrackTitle, m.ModuleTitle)
	section := func(title, body string) {
		if strings.TrimSpace(body) == "" {
			return
		}
		fmt.Fprintf(&b, "\n## %s\n\n%s\n", title, strings.TrimSpace(body))
	}
	section("Descrição do passo", m.Description)
	section("Notas do usuário", m.UserNotes)
	for i, n := range m.ClaudeNotes {
		section(fmt.Sprintf("Nota do Claude %d", i+1), n)
	}
	for _, n := range m.Notes {
		title := n.Title
		if title == "" {
			title = "sem título"
		}
		who := "do usuário"
		if n.Author == track.AuthorClaude {
			who = "do Claude"
		}
		section(fmt.Sprintf("Anotação %s: %s", who, title), n.Body)
	}
	for _, d := range m.Docs {
		body := d.Text
		if d.Cut {
			body += "\n\n[o arquivo continua, mas só o começo coube aqui]"
		}
		section("Material: "+d.Title, body)
	}
	if len(m.PDFs) > 0 {
		b.WriteString("\n## PDFs anexados\n\n")
		for _, p := range m.PDFs {
			fmt.Fprintf(&b, "- %s (enviado como documento)\n", p.Title)
		}
	}
	if len(m.Links) > 0 {
		b.WriteString("\n## Outros materiais (não lidos aqui)\n\n")
		for _, l := range m.Links {
			done := ""
			if l.Done {
				done = " · concluído"
			}
			if l.URL != "" {
				fmt.Fprintf(&b, "- %s (%s%s): %s\n", l.Title, l.Kind, done, l.URL)
			} else {
				fmt.Fprintf(&b, "- %s (%s%s)\n", l.Title, l.Kind, done)
			}
		}
	}
	if len(m.Skipped) > 0 {
		fmt.Fprintf(&b, "\n## Deixados de fora por tamanho\n\n- %s\n", strings.Join(m.Skipped, "\n- "))
	}
	return b.String()
}
