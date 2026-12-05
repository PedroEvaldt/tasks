// Package track holds the rules of the app: building tracks, recording
// progress and working out where the learner stopped. The web UI, the YAML
// import and the MCP server all go through it.
package track

import (
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
)

// Track statuses.
const (
	StatusActive   = "active"
	StatusPaused   = "paused"
	StatusDone     = "done"
	StatusArchived = "archived"
)

// Step statuses.
const (
	StepTodo    = "todo"
	StepDoing   = "doing"
	StepDone    = "done"
	StepSkipped = "skipped"
)

// Resource kinds.
const (
	KindYouTube = "youtube"
	KindCourse  = "course"
	KindArticle = "article"
	KindOther   = "other"
	// KindFile is an uploaded file; it has no URL and is never imported.
	KindFile = "file"
)

// Where a track came from.
const (
	SourceManual = "manual"
	SourceImport = "import"
	SourceMCP    = "mcp"
)

// Result of checking a link.
const (
	LinkOK        = "ok"
	LinkBroken    = "broken"
	LinkUnchecked = "unchecked"
)

// Input limits. They keep a single request (from Claude or a pasted file)
// from creating an absurd amount of rows.
const (
	maxTitleLen     = 200
	maxTextLen      = 5000
	maxNotesLen     = 20000
	maxURLLen       = 2048
	maxModules      = 50
	maxStepsPerMod  = 100
	maxResPerStep   = 20
	maxVideoSeconds = 48 * 3600
)

// ErrNotFound means the track, module, step or resource does not exist.
var ErrNotFound = errors.New("not found")

// ValidationError lists every problem found in an input, in Portuguese,
// ready to show to the user or to Claude.
type ValidationError struct {
	Problems []string
}

func (e *ValidationError) Error() string {
	return "dados inválidos: " + strings.Join(e.Problems, "; ")
}

// Input describes a whole track to create. The same shape is used by
// the YAML import and by the MCP create_track tool.
type Input struct {
	Title       string        `json:"title" yaml:"title" jsonschema:"short title of the track, e.g. Computer Networks"`
	Description string        `json:"description,omitempty" yaml:"description,omitempty" jsonschema:"what the track covers"`
	Goal        string        `json:"goal,omitempty" yaml:"goal,omitempty" jsonschema:"what the learner wants to be able to do at the end"`
	Modules     []ModuleInput `json:"modules" yaml:"modules" jsonschema:"ordered modules of the track"`
}

// ModuleInput is an ordered group of steps.
type ModuleInput struct {
	Title string      `json:"title" yaml:"title" jsonschema:"module title"`
	Steps []StepInput `json:"steps" yaml:"steps" jsonschema:"ordered steps of the module"`
}

// StepInput is one thing to study.
type StepInput struct {
	Title       string          `json:"title" yaml:"title" jsonschema:"step title"`
	Description string          `json:"description,omitempty" yaml:"description,omitempty" jsonschema:"what to study or do in this step, in Markdown"`
	Resources   []ResourceInput `json:"resources,omitempty" yaml:"resources,omitempty" jsonschema:"links to study this step"`
}

// ResourceInput is a link attached to a step.
type ResourceInput struct {
	Kind  string `json:"kind,omitempty" yaml:"kind,omitempty" jsonschema:"one of youtube, course, article, other; inferred from the URL when empty"`
	URL   string `json:"url" yaml:"url" jsonschema:"http(s) link; for kind youtube a single video link"`
	Title string `json:"title,omitempty" yaml:"title,omitempty" jsonschema:"title shown in the app; filled from YouTube when empty"`
}

// Patch changes the fields that are set.
type Patch struct {
	Title       *string
	Description *string
	Goal        *string
	Status      *string
}

// StepPatch changes the fields that are set. Notes are the user's own; notes
// from Claude are separate records: ClaudeNote adds one in the same
// transaction as the other changes, so either everything applies or nothing.
type StepPatch struct {
	Title       *string
	Description *string
	Notes       *string
	Status      *string
	ClaudeNote  *string
	// NotesOrder, with Notes, drops a save older than one already stored
	// from the same page (autosave requests can arrive out of order).
	NotesOrder *WriteOrder
}

// WriteOrder tags an autosave with the page it came from and an increasing
// number.
type WriteOrder struct {
	Session string
	Seq     int64
}

// stale reports whether this write is older than the stored one.
func (o *WriteOrder) stale(storedSession *string, storedSeq *int64) bool {
	return o != nil && storedSession != nil && storedSeq != nil && *storedSession == o.Session && *storedSeq >= o.Seq
}

// ResourcePatch changes the fields that are set.
type ResourcePatch struct {
	Title        *string
	ProgressNote *string
	Completed    *bool
	// NoteOrder works like StepPatch.NotesOrder, for ProgressNote.
	NoteOrder *WriteOrder
}

// Track is a track without its tree.
type Track struct {
	ID             uuid.UUID `json:"id"`
	Slug           string    `json:"slug"`
	Title          string    `json:"title"`
	Description    string    `json:"description"`
	Goal           string    `json:"goal"`
	Status         string    `json:"status"`
	Source         string    `json:"source"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
	LastActivityAt time.Time `json:"last_activity_at"`
}

// StepRef points at a step from a summary.
type StepRef struct {
	ID          uuid.UUID `json:"id"`
	Title       string    `json:"title"`
	ModuleTitle string    `json:"module_title"`
}

// Progress is how far along a track is and whether it was forgotten.
type Progress struct {
	TotalSteps    int      `json:"total_steps"`
	FinishedSteps int      `json:"finished_steps"`
	Percent       int      `json:"percent"`
	CurrentStep   *StepRef `json:"current_step,omitempty"`
	DaysIdle      int      `json:"days_idle"`
	Stale         bool     `json:"stale"`
}

// Overview is one dashboard card: the track, its progress and what to open next.
type Overview struct {
	Track
	Progress
	NextResource *Resource `json:"next_resource,omitempty"`
}

// Detail is a track with its whole tree.
type Detail struct {
	Track
	Progress
	Modules []Module `json:"modules"`
}

// Module is an ordered group of steps.
type Module struct {
	ID       uuid.UUID `json:"id"`
	Position int       `json:"position"`
	Title    string    `json:"title"`
	Steps    []Step    `json:"steps"`
}

// Step is one thing to study.
type Step struct {
	ID          uuid.UUID  `json:"id"`
	ModuleID    uuid.UUID  `json:"module_id"`
	Position    int        `json:"position"`
	Title       string     `json:"title"`
	Description string     `json:"description"`
	Status      string     `json:"status"`
	Notes       string     `json:"notes"`
	CompletedAt *time.Time `json:"completed_at,omitempty"`
	Current     bool       `json:"current,omitempty"`
	Resources   []Resource `json:"resources"`
	// ClaudeNotes are the notes Claude added, oldest first.
	ClaudeNotes []StepNote `json:"claude_notes"`
}

// StepNote is a note Claude added to a step. It is kept apart from the
// user's notes so that saving the notes box can never overwrite it.
type StepNote struct {
	ID        uuid.UUID `json:"id"`
	Body      string    `json:"body"`
	CreatedAt time.Time `json:"created_at"`
}

// StepDetail is a step with the names of its track and module.
type StepDetail struct {
	Step
	TrackID     uuid.UUID `json:"track_id"`
	TrackSlug   string    `json:"track_slug"`
	TrackTitle  string    `json:"track_title"`
	ModuleTitle string    `json:"module_title"`
}

// Resource is a link attached to a step, with its watch or course progress.
type Resource struct {
	ID              uuid.UUID  `json:"id"`
	StepID          uuid.UUID  `json:"step_id"`
	Position        int        `json:"position"`
	Kind            string     `json:"kind"`
	URL             string     `json:"url"`
	Title           string     `json:"title"`
	YouTubeID       string     `json:"youtube_id,omitempty"`
	DurationSeconds *int       `json:"duration_seconds,omitempty"`
	PositionSeconds int        `json:"position_seconds"`
	ProgressNote    string     `json:"progress_note,omitempty"`
	LinkStatus      string     `json:"link_status"`
	CompletedAt     *time.Time `json:"completed_at,omitempty"`
	// Set only for kind file. FileKey names the bytes on disk.
	FileKey  string `json:"-"`
	FileName string `json:"file_name,omitempty"`
	FileType string `json:"file_type,omitempty"`
	FileSize int64  `json:"file_size,omitempty"`
}

// FileInput describes a file already written to the file store.
type FileInput struct {
	Key  string
	Name string
	Type string
	Size int64
}

// Activity is an entry of the recent-activity feed.
type Activity struct {
	Kind       string         `json:"kind"`
	Detail     map[string]any `json:"detail"`
	CreatedAt  time.Time      `json:"created_at"`
	TrackSlug  string         `json:"track_slug"`
	TrackTitle string         `json:"track_title"`
}

// Created is the result of creating a track.
type Created struct {
	Track    Track    `json:"track"`
	Warnings []string `json:"warnings,omitempty"`
}

// AddedSteps is the result of appending steps to a track.
type AddedSteps struct {
	Module   Module   `json:"module"`
	Warnings []string `json:"warnings,omitempty"`
}

// Direction for reordering.
type Direction int

// Reordering directions.
const (
	Up Direction = iota
	Down
)
