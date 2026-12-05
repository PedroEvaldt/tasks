package web

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/google/uuid"

	"github.com/PedroEvaldt/tasks/internal/importer"
	"github.com/PedroEvaldt/tasks/internal/track"
)

type importData struct {
	base
	YAML     string
	Prompt   string
	Errors   []string
	Warnings []string
	Preview  *track.Input
	Counts   struct{ Modules, Steps, Resources int }
}

func (s *Server) importPage(w http.ResponseWriter, r *http.Request) {
	s.render(w, r, http.StatusOK, "import.html", importData{base: s.page(w, r, "Importar trilha", "import"), Prompt: importer.Prompt})
}

// importTrack previews a pasted or uploaded file, or saves it when the
// preview's "save" button was pressed.
func (s *Server) importTrack(w http.ResponseWriter, r *http.Request) {
	data := importData{base: s.page(w, r, "Importar trilha", "import"), Prompt: importer.Prompt}

	r.Body = http.MaxBytesReader(w, r.Body, maxFormBytes)
	text, err := readImport(r)
	if err != nil {
		data.Errors = []string{err.Error()}
		s.render(w, r, http.StatusBadRequest, "import.html", data)
		return
	}
	data.YAML = text

	in, err := importer.Parse([]byte(text))
	if err == nil {
		data.Warnings, err = track.Validate(in)
	}
	var ve *track.ValidationError
	if errors.As(err, &ve) {
		data.Errors = ve.Problems
		s.render(w, r, http.StatusUnprocessableEntity, "import.html", data)
		return
	}
	if err != nil {
		s.serverError(w, r, err)
		return
	}

	if r.FormValue("action") != "save" {
		data.Preview = &in
		data.Counts.Modules = len(in.Modules)
		for _, m := range in.Modules {
			data.Counts.Steps += len(m.Steps)
			for _, st := range m.Steps {
				data.Counts.Resources += len(st.Resources)
			}
		}
		s.render(w, r, http.StatusOK, "import.html", data)
		return
	}

	created, err := s.svc.CreateTrack(r.Context(), in, track.SourceImport)
	if err != nil {
		s.fail(w, r, err, "/import")
		return
	}
	s.flashWarnings(w, created.Warnings)
	http.Redirect(w, r, trackURL(created.Track.Slug, uuid.Nil), http.StatusSeeOther)
}

// readImport takes the uploaded file when there is one, else the textarea.
func readImport(r *http.Request) (string, error) {
	if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/form-data") {
		if err := r.ParseMultipartForm(importer.MaxBytes); err != nil { //nolint:gosec // the body is capped by MaxBytesReader in importTrack
			return "", errors.New("arquivo grande demais ou envio inválido")
		}
		if f, _, err := r.FormFile("file"); err == nil {
			defer func() { _ = f.Close() }()
			b, err := io.ReadAll(io.LimitReader(f, importer.MaxBytes+1))
			if err != nil {
				return "", errors.New("não foi possível ler o arquivo")
			}
			if len(b) > 0 {
				return string(b), nil
			}
		}
	}
	return r.FormValue("yaml"), nil
}

// apiImport is the CLI's entry point: a raw YAML or JSON body and a Bearer
// token, answered in JSON.
func (s *Server) apiImport(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	sum := sha256.Sum256([]byte(token))
	if !ok || subtle.ConstantTimeCompare(sum[:], s.apiToken[:]) != 1 {
		w.WriteHeader(http.StatusUnauthorized)
		_ = json.NewEncoder(w).Encode(importer.Result{Errors: []string{"token inválido"}})
		return
	}
	body, err := io.ReadAll(r.Body)
	if err != nil {
		w.WriteHeader(http.StatusRequestEntityTooLarge)
		_ = json.NewEncoder(w).Encode(importer.Result{Errors: []string{"arquivo grande demais"}})
		return
	}
	in, err := importer.Parse(body)
	var created track.Created
	if err == nil {
		created, err = s.svc.CreateTrack(r.Context(), in, track.SourceImport)
	}
	var ve *track.ValidationError
	if errors.As(err, &ve) {
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(importer.Result{Errors: ve.Problems})
		return
	}
	if err != nil {
		s.logger.Error("api import", "error", err)
		w.WriteHeader(http.StatusInternalServerError)
		_ = json.NewEncoder(w).Encode(importer.Result{Errors: []string{"erro interno"}})
		return
	}
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(importer.Result{
		Slug:     created.Track.Slug,
		URL:      s.public + trackURL(created.Track.Slug, uuid.Nil),
		Warnings: created.Warnings,
	})
}
