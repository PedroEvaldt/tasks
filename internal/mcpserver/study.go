package mcpserver

import (
	"context"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/PedroEvaldt/tasks/internal/study"
	"github.com/PedroEvaldt/tasks/internal/track"
)

func (t *tools) noteURL(id uuid.UUID) string { return t.ui + "/anotacoes/" + id.String() }
func (t *tools) quizURL(id uuid.UUID) string { return t.ui + "/questoes/" + id.String() }

// trackID resolves a track id or slug.
func (t *tools) trackID(ctx context.Context, ref string) (uuid.UUID, error) {
	d, err := t.svc.GetTrack(ctx, strings.TrimSpace(ref))
	if err != nil {
		return uuid.Nil, t.toolError(err, "trilha não encontrada")
	}
	return d.ID, nil
}

// list_notebook

type listNotebookIn struct {
	Track  string `json:"track,omitempty" jsonschema:"track id or slug; omit for notes of every track and the general ones"`
	StepID string `json:"step_id,omitempty" jsonschema:"only the notes tied to this step"`
	Kind   string `json:"kind,omitempty" jsonschema:"note, draft or summary; omit for all"`
	Search string `json:"search,omitempty" jsonschema:"words to find in the title or the text"`
}

type notebookNoteOut struct {
	ID        string    `json:"id"`
	Kind      string    `json:"kind"`
	Author    string    `json:"author"`
	Title     string    `json:"title"`
	Track     string    `json:"track,omitempty"`
	StepID    string    `json:"step_id,omitempty"`
	Step      string    `json:"step,omitempty"`
	Pinned    bool      `json:"pinned"`
	UpdatedAt time.Time `json:"updated_at"`
	// Excerpt is the start of the text; get_notebook_note returns all of it.
	Excerpt string `json:"excerpt,omitempty"`
	Body    string `json:"body,omitempty"`
	URL     string `json:"url"`
}

type listNotebookOut struct {
	Notes []notebookNoteOut `json:"notes"`
}

const notebookListLimit = 100

func (t *tools) toNoteOut(n track.Note, full bool) notebookNoteOut {
	out := notebookNoteOut{
		ID: n.ID.String(), Kind: n.Kind, Author: n.Author, Title: n.Title, Track: n.TrackTitle,
		Step: n.StepTitle, Pinned: n.Pinned, UpdatedAt: n.UpdatedAt, URL: t.noteURL(n.ID),
	}
	if n.StepID != nil {
		out.StepID = n.StepID.String()
	}
	if full {
		out.Body = n.Body
	} else {
		out.Excerpt = excerpt(n.Body, 300)
	}
	return out
}

func excerpt(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

func (t *tools) listNotebook(ctx context.Context, _ *mcp.CallToolRequest, in listNotebookIn) (*mcp.CallToolResult, listNotebookOut, error) {
	f := track.NoteFilter{Kind: strings.TrimSpace(in.Kind), Search: in.Search, Limit: notebookListLimit}
	if in.Track != "" {
		id, err := t.trackID(ctx, in.Track)
		if err != nil {
			return nil, listNotebookOut{}, err
		}
		f.TrackID = &id
	}
	if in.StepID != "" {
		id, err := parseID(in.StepID, "step_id")
		if err != nil {
			return nil, listNotebookOut{}, err
		}
		f.StepID = &id
	}
	notes, err := t.svc.ListNotes(ctx, f)
	if err != nil {
		return nil, listNotebookOut{}, t.toolError(err, "passo não encontrado")
	}
	out := listNotebookOut{Notes: make([]notebookNoteOut, 0, len(notes))}
	for _, n := range notes {
		out.Notes = append(out.Notes, t.toNoteOut(n, false))
	}
	return nil, out, nil
}

// get_notebook_note

type getNotebookNoteIn struct {
	NoteID string `json:"note_id" jsonschema:"id from list_notebook"`
}

func (t *tools) getNotebookNote(ctx context.Context, _ *mcp.CallToolRequest, in getNotebookNoteIn) (*mcp.CallToolResult, notebookNoteOut, error) {
	id, err := parseID(in.NoteID, "note_id")
	if err != nil {
		return nil, notebookNoteOut{}, err
	}
	n, err := t.svc.GetNote(ctx, id)
	if err != nil {
		return nil, notebookNoteOut{}, t.toolError(err, "anotação não encontrada")
	}
	return nil, t.toNoteOut(n, true), nil
}

// add_notebook_note

type addNotebookNoteIn struct {
	Title   string `json:"title" jsonschema:"short title"`
	Content string `json:"content" jsonschema:"the text, Markdown"`
	Kind    string `json:"kind,omitempty" jsonschema:"summary (default), note or draft"`
	Track   string `json:"track,omitempty" jsonschema:"track id or slug; omit (and omit step_id) for a general note"`
	StepID  string `json:"step_id,omitempty" jsonschema:"step the note is about; its track is used"`
}

func (t *tools) addNotebookNote(ctx context.Context, _ *mcp.CallToolRequest, in addNotebookNoteIn) (*mcp.CallToolResult, notebookNoteOut, error) {
	nin := track.NoteInput{Track: strings.TrimSpace(in.Track), Kind: strings.TrimSpace(in.Kind), Author: track.AuthorClaude, Title: in.Title, Body: in.Content}
	if nin.Kind == "" {
		nin.Kind = track.NoteKindSummary
	}
	if in.StepID != "" {
		id, err := parseID(in.StepID, "step_id")
		if err != nil {
			return nil, notebookNoteOut{}, err
		}
		nin.StepID = &id
	}
	n, err := t.svc.CreateNote(ctx, nin)
	if err != nil {
		return nil, notebookNoteOut{}, t.toolError(err, "trilha ou passo não encontrado")
	}
	return nil, t.toNoteOut(n, false), nil
}

// get_study_material

type studyMaterialIn struct {
	StepID string `json:"step_id" jsonschema:"step id from get_track"`
}

type studyMaterialOut struct {
	StepID   string `json:"step_id"`
	Step     string `json:"step"`
	Track    string `json:"track"`
	Material string `json:"material" jsonschema:"the step's description, notes, notebook notes and text materials as Markdown"`
	URL      string `json:"url"`
}

func (t *tools) studyMaterial(ctx context.Context, _ *mcp.CallToolRequest, in studyMaterialIn) (*mcp.CallToolResult, studyMaterialOut, error) {
	id, err := parseID(in.StepID, "step_id")
	if err != nil {
		return nil, studyMaterialOut{}, err
	}
	m, err := study.Gather(ctx, t.svc, t.files, id, study.Options{})
	if err != nil {
		return nil, studyMaterialOut{}, t.toolError(err, "passo não encontrado")
	}
	return nil, studyMaterialOut{
		StepID: id.String(), Step: m.StepTitle, Track: m.TrackTitle, Material: m.Text(),
		URL: t.trackURL(m.TrackSlug) + "?step=" + id.String() + "#panel",
	}, nil
}

// save_quiz

type saveQuizIn struct {
	StepID    string                `json:"step_id" jsonschema:"step the questions are about"`
	Title     string                `json:"title,omitempty" jsonschema:"short title; defaults to the step's"`
	Questions []track.QuestionInput `json:"questions" jsonschema:"1 to 30 questions, easiest first"`
}

type saveQuizOut struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	Questions int    `json:"questions"`
	URL       string `json:"url"`
}

func (t *tools) saveQuiz(ctx context.Context, _ *mcp.CallToolRequest, in saveQuizIn) (*mcp.CallToolResult, saveQuizOut, error) {
	id, err := parseID(in.StepID, "step_id")
	if err != nil {
		return nil, saveQuizOut{}, err
	}
	q, err := t.svc.CreateQuiz(ctx, track.QuizInput{StepID: id, Title: in.Title, Questions: in.Questions})
	if err != nil {
		return nil, saveQuizOut{}, t.toolError(err, "passo não encontrado")
	}
	return nil, saveQuizOut{ID: q.ID.String(), Title: q.Title, Questions: len(q.Questions), URL: t.quizURL(q.ID)}, nil
}
