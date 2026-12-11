package web

import (
	"errors"
	"net/http"
	"net/url"
	"sort"

	"github.com/google/uuid"

	"github.com/PedroEvaldt/tasks/internal/track"
)

// base is embedded in every page's data.
type base struct {
	Title    string
	Flash    string
	LoggedIn bool
	// Nav marks the current section in the top bar: "dash", "notes",
	// "import" or "new".
	Nav string
}

type loginData struct {
	base
	Next  string
	Error string
}

type dashboardData struct {
	base
	StaleDays int
	Continue  []track.Overview
	Stale     []track.Overview
	Paused    []track.Overview
	Done      []track.Overview
	Archived  []track.Overview
	Activity  []activityView
	Empty     bool
	Stats     struct {
		Active, Stale, Done       int
		FinishedSteps, TotalSteps int
		Percent                   int
	}
}

type trackData struct {
	base
	Detail   track.Detail
	Selected *track.StepDetail
	// The selected step's neighbours, for the previous/next links.
	Prev, Next *track.Step
	// StepNumber is the selected step's position in the whole track (1-based).
	StepNumber int
	// MaxUploadMB is shown next to the file picker.
	MaxUploadMB int64
	// Tab is "anotacoes" on the notes tab, else "" (the roadmap).
	Tab string
	// NoteCount is how many notebook notes the track has (shown on the tab).
	NoteCount int
	// On the notes tab: the track's notes, the steps' own notes and the
	// search.
	Notes     []track.Note
	StepNotes []track.StepNotesText
	Filter    noteFilter
	// StepLinked are the notebook notes tied to the selected step.
	StepLinked []track.Note
	// StepQuizzes are the practice question sets of the selected step.
	StepQuizzes []track.QuizSummary
	// AIOn shows the buttons that ask Claude for a summary or questions.
	AIOn bool
}

func urlQueryEscape(s string) string { return url.QueryEscape(s) }

func (s *Server) page(w http.ResponseWriter, r *http.Request, title, nav string) base {
	return base{Title: title, Flash: s.takeFlash(w, r), LoggedIn: true, Nav: nav}
}

func (s *Server) loginPage(w http.ResponseWriter, r *http.Request) {
	if s.sessions.valid(r) {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	s.render(w, r, http.StatusOK, "login.html", loginData{base: base{Title: "Entrar"}, Next: safeNext(r.URL.Query().Get("next"))})
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	ip := clientIP(r)
	next := safeNext(r.FormValue("next"))
	data := loginData{base: base{Title: "Entrar"}, Next: next}
	if !s.limiter.allow(ip) {
		data.Error = "Muitas tentativas. Tente de novo em alguns minutos."
		s.render(w, r, http.StatusTooManyRequests, "login.html", data)
		return
	}
	if !s.sessions.checkPassword(r.FormValue("password")) {
		s.logger.Warn("failed login", "ip", ip)
		data.Error = "Senha incorreta."
		s.render(w, r, http.StatusUnauthorized, "login.html", data)
		return
	}
	s.limiter.reset(ip)
	s.sessions.issue(w)
	http.Redirect(w, r, next, http.StatusSeeOther) //nolint:gosec // next went through safeNext
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	s.sessions.clear(w)
	http.Redirect(w, r, "/login", http.StatusSeeOther)
}

func (s *Server) dashboard(w http.ResponseWriter, r *http.Request) {
	list, err := s.svc.ListOverviews(r.Context())
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	activity, err := s.svc.RecentActivity(r.Context(), 40)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	data := dashboardData{
		base:      s.page(w, r, "Minhas trilhas", "dash"),
		StaleDays: int(s.svc.StaleAfter().Hours() / 24),
		Activity:  activityViews(activity, 8),
		Empty:     len(list) == 0,
	}
	for _, o := range list {
		if o.Status != track.StatusArchived {
			data.Stats.FinishedSteps += o.FinishedSteps
			data.Stats.TotalSteps += o.TotalSteps
		}
	}
	if data.Stats.TotalSteps > 0 {
		data.Stats.Percent = data.Stats.FinishedSteps * 100 / data.Stats.TotalSteps
	}
	for _, o := range list {
		switch {
		case o.Status == track.StatusActive && o.Stale:
			data.Stale = append(data.Stale, o)
		case o.Status == track.StatusActive:
			data.Continue = append(data.Continue, o)
		case o.Status == track.StatusPaused:
			data.Paused = append(data.Paused, o)
		case o.Status == track.StatusDone:
			data.Done = append(data.Done, o)
		default:
			data.Archived = append(data.Archived, o)
		}
	}
	// The longest-forgotten track first.
	sort.SliceStable(data.Stale, func(i, j int) bool { return data.Stale[i].DaysIdle > data.Stale[j].DaysIdle })
	data.Stats.Active, data.Stats.Stale, data.Stats.Done = len(data.Continue), len(data.Stale), len(data.Done)
	s.render(w, r, http.StatusOK, "dashboard.html", data)
}

func (s *Server) trackPage(w http.ResponseWriter, r *http.Request) {
	d, err := s.svc.GetDetail(r.Context(), r.PathValue("slug"))
	if err != nil {
		s.fail(w, r, err, "/")
		return
	}
	data := trackData{base: s.page(w, r, d.Title, ""), Detail: d, MaxUploadMB: s.maxFile >> 20, AIOn: s.ai != nil}
	if data.NoteCount, err = s.svc.CountTrackNotes(r.Context(), d.ID); err != nil {
		s.serverError(w, r, err)
		return
	}
	if r.URL.Query().Get("tab") == "anotacoes" {
		data.Tab = "anotacoes"
		data.Filter = readNoteFilter(r)
		data.Filter.Track = d.ID.String()
		if data.Notes, data.StepNotes, err = s.listNotes(r, data.Filter, &d.ID); err != nil {
			s.serverError(w, r, err)
			return
		}
		s.render(w, r, http.StatusOK, "track.html", data)
		return
	}

	// Open the requested step, else the current one, else the first.
	var selected uuid.UUID
	if id, err := uuid.Parse(r.URL.Query().Get("step")); err == nil {
		selected = id
	} else if d.CurrentStep != nil {
		selected = d.CurrentStep.ID
	}
	var flat []track.Step
	for _, m := range d.Modules {
		flat = append(flat, m.Steps...)
	}
	if selected == uuid.Nil && len(flat) > 0 {
		selected = flat[0].ID
	}
	for i := range flat {
		if flat[i].ID != selected {
			continue
		}
		sd, err := s.svc.GetStep(r.Context(), selected)
		if err != nil && !errors.Is(err, track.ErrNotFound) {
			s.serverError(w, r, err)
			return
		}
		if err == nil {
			linked, err := s.svc.ListNotes(r.Context(), track.NoteFilter{StepID: &selected, Limit: 50})
			if err != nil {
				s.serverError(w, r, err)
				return
			}
			data.StepLinked = linked
			quizzes, err := s.svc.ListQuizzes(r.Context(), sd.TrackID, &selected)
			if err != nil {
				s.serverError(w, r, err)
				return
			}
			data.StepQuizzes = quizzes
			data.Selected = &sd
			data.StepNumber = i + 1
			if i > 0 {
				data.Prev = &flat[i-1]
			}
			if i+1 < len(flat) {
				data.Next = &flat[i+1]
			}
		}
		break
	}
	s.render(w, r, http.StatusOK, "track.html", data)
}

func (s *Server) newTrackPage(w http.ResponseWriter, r *http.Request) {
	s.render(w, r, http.StatusOK, "new_track.html", s.page(w, r, "Nova trilha", "new"))
}
