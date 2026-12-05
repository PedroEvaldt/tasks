package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/PedroEvaldt/tasks/internal/files"
	"github.com/PedroEvaldt/tasks/internal/track"
)

// Tool outputs are plain DTOs: every slice is non-nil (a JSON null would
// fail the SDK's output-schema validation) and times are RFC 3339 strings.

type stepRef struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	Module string `json:"module"`
}

type resourceOut struct {
	ID              string `json:"id"`
	Kind            string `json:"kind"`
	URL             string `json:"url"`
	Title           string `json:"title"`
	LinkStatus      string `json:"link_status" jsonschema:"ok, broken (does not exist or cannot be embedded) or unchecked"`
	PositionSeconds int    `json:"position_seconds,omitempty" jsonschema:"where the user stopped watching"`
	DurationSeconds int    `json:"duration_seconds,omitempty"`
	ProgressNote    string `json:"progress_note,omitempty" jsonschema:"free-form course progress, e.g. module 3/12"`
	Completed       bool   `json:"completed"`
	FileName        string `json:"file_name,omitempty" jsonschema:"for kind file: the stored file's name"`
	FileType        string `json:"file_type,omitempty"`
	FileSize        int64  `json:"file_size,omitempty"`
}

type trackSummary struct {
	ID            string       `json:"id"`
	Slug          string       `json:"slug"`
	Title         string       `json:"title"`
	Status        string       `json:"status"`
	Stale         bool         `json:"stale" jsonschema:"active but without activity for a while: probably forgotten"`
	DaysIdle      int          `json:"days_idle"`
	Percent       int          `json:"percent"`
	FinishedSteps int          `json:"finished_steps"`
	TotalSteps    int          `json:"total_steps"`
	CurrentStep   *stepRef     `json:"current_step,omitempty"`
	NextResource  *resourceOut `json:"next_resource,omitempty"`
	LastActivity  string       `json:"last_activity"`
	URL           string       `json:"url"`
}

type stepOut struct {
	ID          string        `json:"id"`
	Title       string        `json:"title"`
	Description string        `json:"description,omitempty"`
	Status      string        `json:"status"`
	Notes       string        `json:"notes,omitempty" jsonschema:"the user's own notes (read-only for Claude)"`
	ClaudeNotes []noteOut     `json:"claude_notes" jsonschema:"notes Claude added with append_note, oldest first"`
	Current     bool          `json:"current,omitempty"`
	Resources   []resourceOut `json:"resources"`
}

type noteOut struct {
	ID        string `json:"id"`
	Body      string `json:"body"`
	CreatedAt string `json:"created_at"`
}

func (t *tools) toStepOut(st track.Step) stepOut {
	out := stepOut{
		ID: st.ID.String(), Title: st.Title, Description: st.Description, Status: st.Status,
		Notes: st.Notes, Current: st.Current, Resources: []resourceOut{}, ClaudeNotes: []noteOut{},
	}
	for _, r := range st.Resources {
		out.Resources = append(out.Resources, t.toResourceOut(r))
	}
	for _, n := range st.ClaudeNotes {
		out.ClaudeNotes = append(out.ClaudeNotes, noteOut{ID: n.ID.String(), Body: n.Body, CreatedAt: n.CreatedAt.UTC().Format(time.RFC3339)})
	}
	return out
}

type moduleOut struct {
	ID    string    `json:"id"`
	Title string    `json:"title"`
	Steps []stepOut `json:"steps"`
}

type trackOut struct {
	Summary     trackSummary `json:"summary"`
	Goal        string       `json:"goal,omitempty"`
	Description string       `json:"description,omitempty"`
	Modules     []moduleOut  `json:"modules"`
}

func (t *tools) toResourceOut(r track.Resource) resourceOut {
	out := resourceOut{
		ID: r.ID.String(), Kind: r.Kind, URL: r.URL, Title: r.Title, LinkStatus: r.LinkStatus,
		PositionSeconds: r.PositionSeconds, ProgressNote: r.ProgressNote, Completed: r.CompletedAt != nil,
	}
	if r.DurationSeconds != nil {
		out.DurationSeconds = *r.DurationSeconds
	}
	if r.Kind == track.KindFile {
		out.URL = t.ui + "/files/" + r.ID.String()
		out.FileName = r.FileName
		out.FileType = r.FileType
		out.FileSize = r.FileSize
	}
	return out
}

func (t *tools) summary(tr track.Track, p track.Progress, next *track.Resource) trackSummary {
	s := trackSummary{
		ID: tr.ID.String(), Slug: tr.Slug, Title: tr.Title, Status: tr.Status,
		Stale: p.Stale, DaysIdle: p.DaysIdle, Percent: p.Percent,
		FinishedSteps: p.FinishedSteps, TotalSteps: p.TotalSteps,
		LastActivity: tr.LastActivityAt.UTC().Format(time.RFC3339), URL: t.trackURL(tr.Slug),
	}
	if p.CurrentStep != nil {
		s.CurrentStep = &stepRef{ID: p.CurrentStep.ID.String(), Title: p.CurrentStep.Title, Module: p.CurrentStep.ModuleTitle}
	}
	if next != nil {
		r := t.toResourceOut(*next)
		s.NextResource = &r
	}
	return s
}

// list_tracks

type listIn struct {
	Status string `json:"status,omitempty" jsonschema:"optional filter: active, paused, done, archived, or stale (active tracks without recent activity)"`
}

type listOut struct {
	Tracks []trackSummary `json:"tracks"`
}

func (t *tools) listTracks(ctx context.Context, _ *mcp.CallToolRequest, in listIn) (*mcp.CallToolResult, listOut, error) {
	all, err := t.svc.ListOverviews(ctx)
	if err != nil {
		return nil, listOut{}, t.toolError(err, "trilha")
	}
	filter := strings.ToLower(strings.TrimSpace(in.Status))
	out := listOut{Tracks: []trackSummary{}}
	for _, o := range all {
		switch {
		case filter == "":
		case filter == "stale" && !o.Stale:
			continue
		case filter != "stale" && o.Status != filter:
			continue
		}
		out.Tracks = append(out.Tracks, t.summary(o.Track, o.Progress, o.NextResource))
	}
	return nil, out, nil
}

// get_track

type getIn struct {
	Track string `json:"track" jsonschema:"track slug or id"`
}

func (t *tools) detail(ctx context.Context, ref string) (trackOut, error) {
	d, err := t.svc.GetDetail(ctx, strings.TrimSpace(ref))
	if err != nil {
		return trackOut{}, err
	}
	out := trackOut{Goal: d.Goal, Description: d.Description, Modules: []moduleOut{}}
	var next *track.Resource
	for _, m := range d.Modules {
		mo := moduleOut{ID: m.ID.String(), Title: m.Title, Steps: []stepOut{}}
		for _, st := range m.Steps {
			for _, r := range st.Resources {
				if st.Current && next == nil && r.CompletedAt == nil {
					next = &r
				}
			}
			mo.Steps = append(mo.Steps, t.toStepOut(st))
		}
		out.Modules = append(out.Modules, mo)
	}
	out.Summary = t.summary(d.Track, d.Progress, next)
	return out, nil
}

func (t *tools) getTrack(ctx context.Context, _ *mcp.CallToolRequest, in getIn) (*mcp.CallToolResult, trackOut, error) {
	out, err := t.detail(ctx, in.Track)
	if err != nil {
		return nil, trackOut{}, t.toolError(err, "trilha")
	}
	return nil, out, nil
}

// create_track

type createOut struct {
	ID       string   `json:"id"`
	Slug     string   `json:"slug"`
	URL      string   `json:"url"`
	Warnings []string `json:"warnings,omitempty" jsonschema:"problems that did not stop the import, such as YouTube videos that do not exist"`
}

func (t *tools) createTrack(ctx context.Context, _ *mcp.CallToolRequest, in track.Input) (*mcp.CallToolResult, createOut, error) {
	created, err := t.svc.CreateTrack(ctx, in, track.SourceMCP)
	if err != nil {
		return nil, createOut{}, t.toolError(err, "trilha")
	}
	return nil, createOut{
		ID: created.Track.ID.String(), Slug: created.Track.Slug, URL: t.trackURL(created.Track.Slug), Warnings: created.Warnings,
	}, nil
}

// add_steps

type addStepsIn struct {
	Track  string            `json:"track" jsonschema:"track slug or id"`
	Module string            `json:"module" jsonschema:"module title; created at the end of the track when missing"`
	Steps  []track.StepInput `json:"steps" jsonschema:"steps to append, in order"`
}

type addStepsOut struct {
	ModuleID string   `json:"module_id"`
	Module   string   `json:"module"`
	Added    int      `json:"added"`
	URL      string   `json:"url"`
	Warnings []string `json:"warnings,omitempty"`
}

func (t *tools) addSteps(ctx context.Context, _ *mcp.CallToolRequest, in addStepsIn) (*mcp.CallToolResult, addStepsOut, error) {
	added, err := t.svc.AddSteps(ctx, strings.TrimSpace(in.Track), in.Module, in.Steps)
	if err != nil {
		return nil, addStepsOut{}, t.toolError(err, "trilha")
	}
	tr, err := t.svc.GetTrack(ctx, strings.TrimSpace(in.Track))
	if err != nil {
		return nil, addStepsOut{}, t.toolError(err, "trilha")
	}
	return nil, addStepsOut{
		ModuleID: added.Module.ID.String(), Module: added.Module.Title, Added: len(in.Steps),
		URL: t.trackURL(tr.Slug), Warnings: added.Warnings,
	}, nil
}

// add_resource

type addResourceIn struct {
	StepID  string `json:"step_id" jsonschema:"step id from get_track"`
	Kind    string `json:"kind,omitempty" jsonschema:"one of youtube, course, article, other; inferred from the URL when empty"`
	URL     string `json:"url,omitempty" jsonschema:"http(s) link; for youtube a single video. Leave empty when sending content"`
	Title   string `json:"title,omitempty"`
	Content string `json:"content,omitempty" jsonschema:"Markdown text saved as a .md file material instead of a link: summaries, cheat sheets, exercise lists. Send it with a title and without url"`
}

// maxMarkdownBytes caps a Markdown material written by Claude.
const maxMarkdownBytes = 256 << 10

type addResourceOut struct {
	Resource resourceOut `json:"resource"`
	Warnings []string    `json:"warnings,omitempty"`
}

func (t *tools) addResource(ctx context.Context, _ *mcp.CallToolRequest, in addResourceIn) (*mcp.CallToolResult, addResourceOut, error) {
	stepID, err := parseID(in.StepID, "step_id")
	if err != nil {
		return nil, addResourceOut{}, err
	}
	content, url := strings.TrimSpace(in.Content), strings.TrimSpace(in.URL)
	switch {
	case content != "" && url != "":
		return nil, addResourceOut{}, t.toolError(&track.ValidationError{Problems: []string{"envie url ou content, não os dois"}}, "passo")
	case content != "":
		return t.addMarkdown(ctx, stepID, in.Title, content)
	}
	res, warnings, err := t.svc.AddResource(ctx, stepID, track.ResourceInput{Kind: in.Kind, URL: url, Title: in.Title})
	if err != nil {
		return nil, addResourceOut{}, t.toolError(err, "passo")
	}
	return nil, addResourceOut{Resource: t.toResourceOut(res), Warnings: warnings}, nil
}

// addMarkdown stores content as a .md file and attaches it to the step.
func (t *tools) addMarkdown(ctx context.Context, stepID uuid.UUID, title, content string) (*mcp.CallToolResult, addResourceOut, error) {
	if t.files == nil {
		return nil, addResourceOut{}, errors.New("este servidor não guarda arquivos")
	}
	title = strings.TrimSpace(title)
	if title == "" {
		return nil, addResourceOut{}, t.toolError(&track.ValidationError{Problems: []string{"informe um title para o material"}}, "passo")
	}
	saved, err := t.files.SaveMarkdown(content, maxMarkdownBytes)
	switch {
	case errors.Is(err, files.ErrTooLarge):
		return nil, addResourceOut{}, t.toolError(&track.ValidationError{Problems: []string{fmt.Sprintf("content passa de %d KB", maxMarkdownBytes>>10)}}, "passo")
	case err != nil:
		return nil, addResourceOut{}, t.toolError(&track.ValidationError{Problems: []string{"content precisa ser texto UTF-8 não vazio"}}, "passo")
	}
	res, err := t.svc.AddFileResource(ctx, stepID, title, track.FileInput{
		Key: saved.Key, Name: files.CleanName(title) + ".md", Type: saved.Type.MIME, Size: saved.Size,
	})
	if err != nil {
		_ = t.files.Remove(saved.Key)
		return nil, addResourceOut{}, t.toolError(err, "passo")
	}
	return nil, addResourceOut{Resource: t.toResourceOut(res)}, nil
}

// update_step

type updateStepIn struct {
	StepID      string `json:"step_id" jsonschema:"step id from get_track"`
	Status      string `json:"status,omitempty" jsonschema:"todo, doing, done or skipped"`
	Description string `json:"description,omitempty" jsonschema:"new step description in Markdown: what to study and how (guides, commands). Replaces the current one"`
	AppendNote  string `json:"append_note,omitempty" jsonschema:"short Markdown note saved as a separate, dated Claude note; the user's own notes are never changed"`
}

type updateStepOut struct {
	Step        stepOut `json:"step"`
	TrackStatus string  `json:"track_status"`
	URL         string  `json:"url"`
}

const maxNoteLen = 2000

func (t *tools) updateStep(ctx context.Context, _ *mcp.CallToolRequest, in updateStepIn) (*mcp.CallToolResult, updateStepOut, error) {
	stepID, err := parseID(in.StepID, "step_id")
	if err != nil {
		return nil, updateStepOut{}, err
	}
	var patch track.StepPatch
	if s := strings.TrimSpace(in.Status); s != "" {
		patch.Status = &s
	}
	note := strings.TrimSpace(in.AppendNote)
	if utf8.RuneCountInString(note) > maxNoteLen {
		return nil, updateStepOut{}, t.toolError(&track.ValidationError{Problems: []string{"append_note passa de 2000 caracteres"}}, "passo")
	}
	if d := strings.TrimSpace(in.Description); d != "" {
		patch.Description = &d
	}
	if note != "" {
		patch.ClaudeNote = &note
	}
	if patch.Status == nil && patch.Description == nil && patch.ClaudeNote == nil {
		return nil, updateStepOut{}, t.toolError(&track.ValidationError{Problems: []string{"informe status, description ou append_note"}}, "passo")
	}
	// One transaction: status, description and note apply together or not at all.
	if _, err := t.svc.UpdateStep(ctx, stepID, patch); err != nil {
		return nil, updateStepOut{}, t.toolError(err, "passo")
	}
	sd, err := t.svc.GetStep(ctx, stepID)
	if err != nil {
		return nil, updateStepOut{}, t.toolError(err, "passo")
	}
	tr, err := t.svc.GetTrack(ctx, sd.TrackID.String())
	if err != nil {
		return nil, updateStepOut{}, t.toolError(err, "trilha")
	}
	return nil, updateStepOut{Step: t.toStepOut(sd.Step), TrackStatus: tr.Status, URL: t.trackURL(tr.Slug)}, nil
}

// update_track

type updateTrackIn struct {
	Track       string `json:"track" jsonschema:"track slug or id"`
	Status      string `json:"status,omitempty" jsonschema:"active, paused, done or archived"`
	Title       string `json:"title,omitempty"`
	Goal        string `json:"goal,omitempty"`
	Description string `json:"description,omitempty"`
}

func (t *tools) updateTrack(ctx context.Context, _ *mcp.CallToolRequest, in updateTrackIn) (*mcp.CallToolResult, trackSummary, error) {
	opt := func(s string) *string {
		if strings.TrimSpace(s) == "" {
			return nil
		}
		return &s
	}
	patch := track.Patch{Status: opt(in.Status), Title: opt(in.Title), Goal: opt(in.Goal), Description: opt(in.Description)}
	if patch.Status == nil && patch.Title == nil && patch.Goal == nil && patch.Description == nil {
		return nil, trackSummary{}, t.toolError(&track.ValidationError{Problems: []string{"nada para alterar"}}, "trilha")
	}
	tr, err := t.svc.UpdateTrack(ctx, strings.TrimSpace(in.Track), patch)
	if err != nil {
		return nil, trackSummary{}, t.toolError(err, "trilha")
	}
	d, err := t.detail(ctx, tr.ID.String())
	if err != nil {
		return nil, trackSummary{}, t.toolError(err, "trilha")
	}
	return nil, d.Summary, nil
}
