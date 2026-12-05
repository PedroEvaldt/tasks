package web

import (
	"fmt"
	"time"

	"github.com/PedroEvaldt/tasks/internal/track"
)

// activityView is one line of the recent-activity feed, already phrased.
type activityView struct {
	Icon       string
	Text       string
	TrackSlug  string
	TrackTitle string
	At         time.Time
}

func detailString(d map[string]any, key string) string {
	if v, ok := d[key]; ok && v != nil {
		return fmt.Sprint(v)
	}
	return ""
}

// describe phrases an activity event in Portuguese.
func describe(a track.Activity) (iconName, text string) {
	d := a.Detail
	quoted := func(key string) string { return "“" + detailString(d, key) + "”" }
	switch a.Kind {
	case "track_created":
		switch detailString(d, "source") {
		case track.SourceMCP:
			return "spark", "Trilha criada pelo Claude"
		case track.SourceImport:
			return "upload", "Trilha importada"
		default:
			return "plus", "Trilha criada"
		}
	case "steps_added":
		return "layers", fmt.Sprintf("%s passos adicionados em %s", detailString(d, "count"), quoted("module"))
	case "step_added":
		return "plus", "Passo " + quoted("step") + " adicionado"
	case "module_added":
		return "layers", "Módulo " + quoted("module") + " adicionado"
	case "resource_added":
		return "link", "Material adicionado"
	case "resource_completed":
		return "check", "Concluiu " + quoted("title")
	case "note_added":
		return "spark", "Claude anotou em " + quoted("step")
	case "resource_updated":
		return "note", "Anotou o progresso de um material"
	case "step_status":
		switch detailString(d, "to") {
		case track.StepDone:
			return "check", "Concluiu " + quoted("step")
		case track.StepDoing:
			return "play", "Começou " + quoted("step")
		case track.StepSkipped:
			return "skip", "Pulou " + quoted("step")
		default:
			return "refresh", "Reabriu " + quoted("step")
		}
	case "track_status":
		switch detailString(d, "to") {
		case track.StatusPaused:
			return "pause", "Pausou a trilha"
		case track.StatusArchived:
			return "archive", "Arquivou a trilha"
		case track.StatusDone:
			return "flag", "Concluiu a trilha"
		default:
			return "play", "Retomou a trilha"
		}
	}
	return "circle", activityLabel(a.Kind)
}

// activityViews phrases the feed and folds repeated lines (the same thing
// done to the same track in a row) into one.
func activityViews(list []track.Activity, limit int) []activityView {
	out := make([]activityView, 0, limit)
	for _, a := range list {
		iconName, text := describe(a)
		if n := len(out); n > 0 && out[n-1].TrackSlug == a.TrackSlug && out[n-1].Text == text {
			continue
		}
		out = append(out, activityView{Icon: iconName, Text: text, TrackSlug: a.TrackSlug, TrackTitle: a.TrackTitle, At: a.CreatedAt})
		if len(out) == limit {
			break
		}
	}
	return out
}
