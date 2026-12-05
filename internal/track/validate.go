package track

import (
	"fmt"
	"net/url"
	"strings"
	"unicode/utf8"

	"github.com/PedroEvaldt/tasks/internal/youtube"
)

// The plan types are the normalised, validated form of the inputs. Nothing
// reaches the database without going through them.
type planTrack struct {
	title, description, goal string
	modules                  []planModule
}

type planModule struct {
	title string
	steps []planStep
}

type planStep struct {
	title, description string
	resources          []planResource
}

type planResource struct {
	kind, url, title, youtubeID, linkStatus string
	// label locates the resource in warnings ("módulo 1 › passo 2 › recurso 1").
	label string
}

// problems collects validation messages.
type problems []string

func (p *problems) add(label, format string, args ...any) {
	*p = append(*p, labeled(label, fmt.Sprintf(format, args...)))
}

// labeled prefixes msg with where the problem is, when known.
func labeled(label, msg string) string {
	if label == "" {
		return msg
	}
	return label + ": " + msg
}

func (p problems) err() error {
	if len(p) == 0 {
		return nil
	}
	return &ValidationError{Problems: p}
}

func join(parts ...string) string {
	var out []string
	for _, s := range parts {
		if s != "" {
			out = append(out, s)
		}
	}
	return strings.Join(out, " › ")
}

func checkText(p *problems, label, field, value string, required bool, maxLen int) string {
	value = strings.TrimSpace(value)
	switch {
	case required && value == "":
		p.add(label, "%s é obrigatório", field)
	case utf8.RuneCountInString(value) > maxLen:
		p.add(label, "%s passa de %d caracteres", field, maxLen)
	}
	return value
}

// Validate checks an input without storing it and returns the warnings that
// CreateTrack would add, except the YouTube lookups.
func Validate(in Input) ([]string, error) {
	_, warnings, err := planFromTrack(in)
	return warnings, err
}

// planFromTrack validates a whole track. Warnings are notes that do not stop
// the import, such as a playlist saved as a course.
func planFromTrack(in Input) (planTrack, []string, error) {
	var p problems
	var warnings []string
	pt := planTrack{
		title:       checkText(&p, "", "título da trilha", in.Title, true, maxTitleLen),
		description: checkText(&p, "", "descrição", in.Description, false, maxTextLen),
		goal:        checkText(&p, "", "objetivo", in.Goal, false, maxTextLen),
	}
	if len(in.Modules) > maxModules {
		p.add("", "no máximo %d módulos por trilha", maxModules)
		return pt, nil, p.err()
	}
	for i, m := range in.Modules {
		pm, w := planFromModule(&p, fmt.Sprintf("módulo %d", i+1), m)
		pt.modules = append(pt.modules, pm)
		warnings = append(warnings, w...)
	}
	return pt, warnings, p.err()
}

func planFromModule(p *problems, label string, in ModuleInput) (planModule, []string) {
	pm := planModule{title: checkText(p, label, "título do módulo", in.Title, true, maxTitleLen)}
	if len(in.Steps) > maxStepsPerMod {
		p.add(label, "no máximo %d passos por módulo", maxStepsPerMod)
		return pm, nil
	}
	var warnings []string
	for j, s := range in.Steps {
		ps, w := planFromStep(p, join(label, fmt.Sprintf("passo %d", j+1)), s)
		pm.steps = append(pm.steps, ps)
		warnings = append(warnings, w...)
	}
	return pm, warnings
}

func planFromStep(p *problems, label string, in StepInput) (planStep, []string) {
	ps := planStep{
		title:       checkText(p, label, "título do passo", in.Title, true, maxTitleLen),
		description: checkText(p, label, "descrição", in.Description, false, maxTextLen),
	}
	if len(in.Resources) > maxResPerStep {
		p.add(label, "no máximo %d recursos por passo", maxResPerStep)
		return ps, nil
	}
	var warnings []string
	for k, r := range in.Resources {
		pr, w := planFromResource(p, join(label, fmt.Sprintf("recurso %d", k+1)), r)
		ps.resources = append(ps.resources, pr)
		warnings = append(warnings, w...)
	}
	return ps, warnings
}

// planFromResource checks the URL and settles the kind: a single YouTube
// video always becomes kind youtube (so it can be embedded and resumed),
// and a YouTube playlist or channel is kept as a course.
func planFromResource(p *problems, label string, in ResourceInput) (planResource, []string) {
	pr := planResource{
		kind:       strings.ToLower(strings.TrimSpace(in.Kind)),
		url:        strings.TrimSpace(in.URL),
		title:      checkText(p, label, "título", in.Title, false, maxTitleLen),
		linkStatus: LinkUnchecked,
		label:      label,
	}
	var warnings []string

	u, err := url.Parse(pr.url)
	switch {
	case pr.url == "":
		p.add(label, "URL é obrigatória")
		return pr, nil
	case len(pr.url) > maxURLLen:
		p.add(label, "URL passa de %d caracteres", maxURLLen)
		return pr, nil
	case err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "":
		p.add(label, "URL precisa começar com http:// ou https://")
		return pr, nil
	}

	switch pr.kind {
	case "", KindYouTube, KindCourse, KindArticle, KindOther:
	case KindFile:
		p.add(label, "arquivos só entram por upload na página do passo")
		return pr, nil
	default:
		p.add(label, "tipo %q inválido (use youtube, course, article ou other)", pr.kind)
		return pr, nil
	}

	if id, ok := youtube.VideoID(pr.url); ok {
		pr.kind = KindYouTube
		pr.youtubeID = id
		pr.url = youtube.WatchURL(id)
		return pr, nil
	}

	switch {
	case pr.kind == KindYouTube && youtube.IsYouTubeURL(pr.url):
		pr.kind = KindCourse
		warnings = append(warnings, labeled(label, "link do YouTube sem vídeo único (playlist ou canal), salvo como curso"))
	case pr.kind == KindYouTube:
		p.add(label, "tipo youtube exige um link de vídeo do YouTube")
	case pr.kind == "" && youtube.IsYouTubeURL(pr.url):
		pr.kind = KindCourse
	case pr.kind == "":
		pr.kind = KindOther
	}
	return pr, warnings
}

func validStatus(s string) bool {
	switch s {
	case StatusActive, StatusPaused, StatusDone, StatusArchived:
		return true
	}
	return false
}

func validStepStatus(s string) bool {
	switch s {
	case StepTodo, StepDoing, StepDone, StepSkipped:
		return true
	}
	return false
}

// trimmed returns a trimmed copy of an optional string.
func trimmed(s *string) *string {
	if s == nil {
		return nil
	}
	v := strings.TrimSpace(*s)
	return &v
}
