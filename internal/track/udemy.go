package track

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"golang.org/x/text/unicode/norm"

	"github.com/PedroEvaldt/tasks/internal/db/dbq"
)

// Udemy item types. Practice tests and coding exercises are left out: the
// course player reports them separately and the CKA course has none.
const (
	UdemyLecture = "lecture"
	UdemyQuiz    = "quiz"
)

const (
	maxUdemyItems = 3000
	// udemyListHeader starts the list of lecture titles in a step's
	// description, e.g. "**Aulas na Udemy**" followed by "- Pods".
	udemyListHeader = "aulas na udemy"
	// fuzzyMinScore is the word overlap needed to link a lecture whose
	// title changed a little on Udemy (Jaccard index of the words).
	fuzzyMinScore = 0.75
)

var udemySlugRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,199}$`)

// UdemyItem is one lecture or quiz of the course, as the course player
// lists it, with whether the learner completed it.
type UdemyItem struct {
	Type      string `json:"type"`
	ID        int64  `json:"id"`
	Title     string `json:"title"`
	Section   string `json:"section"`
	Completed bool   `json:"completed"`
}

// UdemySync is what the browser extension sends: the whole curriculum in
// order. CourseSlug is the part of the course URL after /course/.
type UdemySync struct {
	CourseID   int64       `json:"course_id"`
	CourseSlug string      `json:"course_slug"`
	Items      []UdemyItem `json:"items"`
}

// UdemyRef names an item on Udemy.
type UdemyRef struct {
	Type string `json:"type"`
	ID   int64  `json:"id"`
}

// UdemySyncResult says what the sync changed.
type UdemySyncResult struct {
	TrackID    uuid.UUID `json:"track_id"`
	TrackSlug  string    `json:"track_slug"`
	TrackTitle string    `json:"track_title"`
	// Linked counts items linked to an existing step in this sync.
	Linked int `json:"linked"`
	// Created counts steps created for lectures no step listed.
	Created int `json:"created"`
	// Done and Started list the steps this sync moved.
	Done    []string `json:"done"`
	Started []string `json:"started"`
	// CompleteOnUdemy lists required lectures of steps marked done in
	// Trilhas that are still open on Udemy, for the optional way back.
	CompleteOnUdemy []UdemyRef `json:"complete_on_udemy"`
}

// ErrNoUdemyTrack means no track links to the course yet.
var ErrNoUdemyTrack = errors.New("nenhuma trilha tem o link desse curso da Udemy")

func checkUdemySync(in *UdemySync) error {
	var p problems
	in.CourseSlug = strings.ToLower(strings.TrimSpace(in.CourseSlug))
	if in.CourseID <= 0 {
		p.add("", "course_id inválido")
	}
	if !udemySlugRe.MatchString(in.CourseSlug) {
		p.add("", "course_slug inválido")
	}
	if len(in.Items) == 0 {
		p.add("", "o curso veio sem aulas")
	}
	if len(in.Items) > maxUdemyItems {
		p.add("", "no máximo %d aulas por curso", maxUdemyItems)
	}
	seen := make(map[UdemyRef]bool, len(in.Items))
	for k := range in.Items {
		it := &in.Items[k]
		it.Title = clip(strings.TrimSpace(it.Title), maxTitleLen)
		it.Section = clip(strings.TrimSpace(it.Section), maxTitleLen)
		if it.Type != UdemyLecture && it.Type != UdemyQuiz {
			p.add("", "item %d: tipo %q inválido", k+1, it.Type)
		}
		if it.ID <= 0 || it.Title == "" {
			p.add("", "item %d: id ou título vazio", k+1)
		}
		ref := UdemyRef{it.Type, it.ID}
		if seen[ref] {
			p.add("", "item %d repetido", k+1)
		}
		seen[ref] = true
		if it.Section == "" {
			it.Section = "Udemy"
		}
	}
	return p.err()
}

func clip(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n])
}

// SyncUdemy links the course's items to the track's steps and marks the
// steps whose lectures were all completed. It never reopens a step, so a
// step the learner marked done or skipped stays that way.
func (s *Service) SyncUdemy(ctx context.Context, in UdemySync) (UdemySyncResult, error) {
	if err := checkUdemySync(&in); err != nil {
		return UdemySyncResult{}, err
	}
	var res UdemySyncResult
	err := s.inTx(ctx, func(q *dbq.Queries) error {
		trackID, err := q.TrackForUdemyCourse(ctx, in.CourseID)
		if errors.Is(err, pgx.ErrNoRows) {
			trackID, err = q.TrackForUdemyURL(ctx, "https://www.udemy.com/course/"+in.CourseSlug)
		}
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNoUdemyTrack
		}
		if err != nil {
			return fmt.Errorf("find track: %w", err)
		}
		t, err := lockedTrack(ctx, q, trackID.String())
		if err != nil {
			return err
		}
		res = UdemySyncResult{TrackID: t.ID, TrackSlug: t.Slug, TrackTitle: t.Title}
		return s.syncUdemy(ctx, q, t, in, &res)
	})
	return res, err
}

type udemyCandidate struct {
	stepID   uuid.UUID
	moduleID uuid.UUID
	norm     string
	words    map[string]bool
	claimed  bool
}

func (s *Service) syncUdemy(ctx context.Context, q *dbq.Queries, t dbq.Track, in UdemySync, res *UdemySyncResult) error {
	modules, err := q.ListModulesByTrack(ctx, t.ID)
	if err != nil {
		return fmt.Errorf("list modules: %w", err)
	}
	steps, err := q.ListStepsByTrack(ctx, t.ID)
	if err != nil {
		return fmt.Errorf("list steps: %w", err)
	}
	stored, err := q.ListUdemyItems(ctx, dbq.ListUdemyItemsParams{TrackID: t.ID, CourseID: in.CourseID})
	if err != nil {
		return fmt.Errorf("list udemy items: %w", err)
	}
	known := make(map[UdemyRef]dbq.UdemyItem, len(stored))
	for _, it := range stored {
		known[UdemyRef{it.ItemType, it.ItemID}] = it
	}

	// Titles a step already claimed through a stored item are not offered again.
	claimedBy := map[uuid.UUID]map[string]bool{}
	for _, it := range stored {
		if it.StepID != nil {
			if claimedBy[*it.StepID] == nil {
				claimedBy[*it.StepID] = map[string]bool{}
			}
			claimedBy[*it.StepID][normalizeLecture(it.Title)] = true
		}
	}
	var cands []*udemyCandidate
	for _, st := range steps {
		titles := lectureList(st.Description)
		if len(titles) == 0 {
			titles = []string{st.Title}
		}
		for _, title := range titles {
			n := normalizeLecture(title)
			if n == "" {
				continue
			}
			c := &udemyCandidate{stepID: st.ID, moduleID: st.ModuleID, norm: n, words: wordSet(n)}
			if claimedBy[st.ID][n] {
				c.claimed = true
				delete(claimedBy[st.ID], n) // one stored item claims one listed title
			}
			cands = append(cands, c)
		}
	}
	moduleFor := func(section string) *dbq.Module {
		ns := normalizeSection(section)
		for k := range modules {
			if normalizeSection(modules[k].Title) == ns {
				return &modules[k]
			}
		}
		return nil
	}

	// Link new items to steps, or keep them for new steps.
	links := map[UdemyRef]*uuid.UUID{}
	var unmatched []UdemyItem
	fresh := 0
	for _, it := range in.Items {
		ref := UdemyRef{it.Type, it.ID}
		if st, ok := known[ref]; ok {
			links[ref] = st.StepID
			continue
		}
		fresh++
		var modID *uuid.UUID
		if m := moduleFor(it.Section); m != nil {
			modID = &m.ID
		}
		if c := pickCandidate(cands, normalizeLecture(it.Title), modID); c != nil {
			c.claimed = true
			id := c.stepID
			links[ref] = &id
			res.Linked++
			continue
		}
		unmatched = append(unmatched, it)
	}
	// A course that barely matches is most likely the wrong track: refuse
	// rather than fill it with new steps.
	if len(stored) == 0 && fresh >= 10 && len(unmatched)*2 > fresh {
		return &ValidationError{Problems: []string{fmt.Sprintf(
			"%d das %d aulas não batem com os passos da trilha %q; confira se a trilha certa tem o link do curso",
			len(unmatched), fresh, t.Title)}}
	}

	for _, it := range unmatched {
		stepID, err := s.newUdemyStep(ctx, q, t.ID, &modules, moduleFor(it.Section), it)
		if err != nil {
			return err
		}
		links[UdemyRef{it.Type, it.ID}] = &stepID
		res.Created++
	}

	now := s.now()
	for _, it := range in.Items {
		ref := UdemyRef{it.Type, it.ID}
		if err := q.UpsertUdemyItem(ctx, dbq.UpsertUdemyItemParams{
			TrackID: t.ID, CourseID: in.CourseID, ItemType: it.Type, ItemID: it.ID, StepID: links[ref],
			Title: it.Title, Optional: isOptionalLecture(it.Title), Completed: it.Completed, SyncedAt: now,
		}); err != nil {
			return fmt.Errorf("save udemy item: %w", err)
		}
	}

	changed, err := s.applyUdemyProgress(ctx, q, t.ID, in.CourseID, res)
	if err != nil {
		return err
	}
	if !changed && res.Linked == 0 && res.Created == 0 {
		return nil
	}
	if err := s.reactivate(ctx, q, t.ID); err != nil {
		return err
	}
	if err := s.recomputeStatus(ctx, q, t.ID); err != nil {
		return err
	}
	return s.activity(ctx, q, t.ID, nil, nil, "udemy_sync", map[string]any{
		"linked": res.Linked, "created": res.Created, "done": len(res.Done), "started": len(res.Started),
	})
}

// pickCandidate prefers an exact title in the section's module, then an
// exact title anywhere in the track, then the closest title in the module.
func pickCandidate(cands []*udemyCandidate, n string, modID *uuid.UUID) *udemyCandidate {
	if n == "" {
		return nil
	}
	inModule := func(c *udemyCandidate) bool { return modID != nil && c.moduleID == *modID }
	for _, c := range cands {
		if !c.claimed && c.norm == n && inModule(c) {
			return c
		}
	}
	for _, c := range cands {
		if !c.claimed && c.norm == n {
			return c
		}
	}
	words := wordSet(n)
	var best *udemyCandidate
	bestScore := fuzzyMinScore
	for _, c := range cands {
		if c.claimed || !inModule(c) {
			continue
		}
		if sc := jaccard(words, c.words); sc >= bestScore {
			best, bestScore = c, sc
		}
	}
	return best
}

// newUdemyStep appends a step for a lecture that no step lists, in the
// module named after its section (created at the end when missing).
func (s *Service) newUdemyStep(ctx context.Context, q *dbq.Queries, trackID uuid.UUID, modules *[]dbq.Module, mod *dbq.Module, it UdemyItem) (uuid.UUID, error) {
	if mod == nil {
		slot, err := q.NextModulePosition(ctx, trackID)
		if err != nil {
			return uuid.Nil, fmt.Errorf("next module position: %w", err)
		}
		if slot.Count >= maxModules {
			return uuid.Nil, tooMany("no máximo %d módulos por trilha", maxModules)
		}
		m, err := q.InsertModule(ctx, dbq.InsertModuleParams{TrackID: trackID, Position: slot.NextPosition, Title: it.Section})
		if err != nil {
			return uuid.Nil, fmt.Errorf("insert module: %w", err)
		}
		*modules = append(*modules, m)
		mod = &(*modules)[len(*modules)-1]
	}
	slot, err := q.NextStepPosition(ctx, mod.ID)
	if err != nil {
		return uuid.Nil, fmt.Errorf("next step position: %w", err)
	}
	if slot.Count >= maxStepsPerMod {
		return uuid.Nil, tooMany("no máximo %d passos por módulo", maxStepsPerMod)
	}
	kind := "Aula"
	if it.Type == UdemyQuiz {
		kind = "Teste"
	}
	st, err := q.InsertStep(ctx, dbq.InsertStepParams{
		ModuleID: mod.ID, Position: slot.NextPosition, Title: it.Title,
		Description: kind + " da Udemy, adicionada pela sincronização.\n\n**Aulas na Udemy**\n\n- " + it.Title,
	})
	if err != nil {
		return uuid.Nil, fmt.Errorf("insert step: %w", err)
	}
	return st.ID, nil
}

// applyUdemyProgress moves the steps linked to the course: done when every
// required item is complete, doing when some item is. Optional items (lab
// solutions) count only when a step has nothing else.
func (s *Service) applyUdemyProgress(ctx context.Context, q *dbq.Queries, trackID uuid.UUID, courseID int64, res *UdemySyncResult) (bool, error) {
	items, err := q.ListUdemyItems(ctx, dbq.ListUdemyItemsParams{TrackID: trackID, CourseID: courseID})
	if err != nil {
		return false, fmt.Errorf("list udemy items: %w", err)
	}
	byStep := map[uuid.UUID][]dbq.UdemyItem{}
	for _, it := range items {
		if it.StepID != nil {
			byStep[*it.StepID] = append(byStep[*it.StepID], it)
		}
	}
	steps, err := q.ListStepsByTrack(ctx, trackID)
	if err != nil {
		return false, fmt.Errorf("list steps: %w", err)
	}
	changed := false
	for _, st := range steps {
		its := byStep[st.ID]
		if len(its) == 0 {
			continue
		}
		required := requiredItems(its)
		allDone, anyDone := true, false
		for _, it := range required {
			allDone = allDone && it.Completed
		}
		for _, it := range its {
			anyDone = anyDone || it.Completed
		}
		next := st.Status
		switch {
		case allDone && (st.Status == StepTodo || st.Status == StepDoing):
			next = StepDone
		case anyDone && st.Status == StepTodo:
			next = StepDoing
		}
		if st.Status == StepDone && !allDone {
			for _, it := range required {
				if !it.Completed && it.ItemType == UdemyLecture {
					res.CompleteOnUdemy = append(res.CompleteOnUdemy, UdemyRef{it.ItemType, it.ItemID})
				}
			}
		}
		if next == st.Status {
			continue
		}
		if _, err := q.UpdateStep(ctx, dbq.UpdateStepParams{ID: st.ID, Status: &next, At: s.now()}); err != nil {
			return false, fmt.Errorf("update step: %w", err)
		}
		id := st.ID
		if err := s.activity(ctx, q, trackID, &id, nil, "step_status",
			map[string]any{"step": st.Title, "from": st.Status, "to": next, "via": "udemy"}); err != nil {
			return false, err
		}
		if next == StepDone {
			res.Done = append(res.Done, st.Title)
		} else {
			res.Started = append(res.Started, st.Title)
		}
		changed = true
	}
	return changed, nil
}

func requiredItems(its []dbq.UdemyItem) []dbq.UdemyItem {
	var req []dbq.UdemyItem
	for _, it := range its {
		if !it.Optional {
			req = append(req, it)
		}
	}
	if len(req) == 0 {
		return its
	}
	return req
}

var (
	optionalRe   = regexp.MustCompile(`(?i)\(\s*optional\s*\)`)
	yearUpdateRe = regexp.MustCompile(`(?i)\(?\s*20\d\d\s+updates?\s*\)?`)
	leadNumberRe = regexp.MustCompile(`^\s*\d+\s*[.)\-:]\s*`)
)

func isOptionalLecture(title string) bool { return optionalRe.MatchString(title) }

// normalizeLecture reduces a lecture title to lowercase words, dropping
// what Udemy adds and changes over time: "(optional)", "(2025 Updates)",
// punctuation and accents. "Practice Test" and "Lab" are the same thing in
// this course's history, as are "Solution" and "Lab Solution".
func normalizeLecture(title string) string {
	s := optionalRe.ReplaceAllString(title, " ")
	s = yearUpdateRe.ReplaceAllString(s, " ")
	s = foldWords(s)
	s = " " + s + " "
	s = strings.ReplaceAll(s, " practice test ", " lab ")
	s = strings.ReplaceAll(s, " lab solution ", " solution ")
	return strings.TrimSpace(s)
}

// normalizeSection compares section and module titles, ignoring numbering.
func normalizeSection(title string) string {
	return foldWords(yearUpdateRe.ReplaceAllString(leadNumberRe.ReplaceAllString(title, ""), " "))
}

// foldWords lowercases, strips accents and keeps letters and digits as
// space-separated words.
func foldWords(s string) string {
	var b strings.Builder
	for _, r := range norm.NFD.String(s) {
		switch {
		case unicode.Is(unicode.Mn, r):
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			b.WriteRune(unicode.ToLower(r))
		default:
			b.WriteRune(' ')
		}
	}
	return strings.Join(strings.Fields(b.String()), " ")
}

func wordSet(n string) map[string]bool {
	set := map[string]bool{}
	for _, w := range strings.Fields(n) {
		set[w] = true
	}
	return set
}

func jaccard(a, b map[string]bool) float64 {
	if len(a) == 0 || len(b) == 0 {
		return 0
	}
	inter := 0
	for w := range a {
		if b[w] {
			inter++
		}
	}
	return float64(inter) / float64(len(a)+len(b)-inter)
}

// lectureList reads the titles listed under "Aulas na Udemy" in a step's
// description: the list items right after the header line.
func lectureList(description string) []string {
	lines := strings.Split(description, "\n")
	start := -1
	for k, line := range lines {
		if strings.Contains(foldWords(line), udemyListHeader) {
			start = k + 1
			break
		}
	}
	if start < 0 {
		return nil
	}
	var titles []string
	for _, line := range lines[start:] {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			if len(titles) == 0 {
				continue
			}
			break
		}
		item, ok := listItem(trimmed)
		if !ok {
			break
		}
		item = strings.Trim(item, "*_` ")
		if item != "" {
			titles = append(titles, item)
		}
	}
	return titles
}

var orderedItemRe = regexp.MustCompile(`^\d+[.)]\s+`)

func listItem(line string) (string, bool) {
	for _, p := range []string{"- ", "* ", "+ "} {
		if rest, ok := strings.CutPrefix(line, p); ok {
			return rest, true
		}
	}
	if loc := orderedItemRe.FindStringIndex(line); loc != nil {
		return line[loc[1]:], true
	}
	return "", false
}
