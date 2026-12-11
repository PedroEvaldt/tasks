package web

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/PedroEvaldt/tasks/internal/track"
)

// udemySyncAnswer is the extension's view of a sync.
type udemySyncAnswer struct {
	track.UdemySyncResult
	URL    string   `json:"url,omitempty"`
	Errors []string `json:"errors,omitempty"`
}

// syncAuthorized checks the extension's Bearer token in constant time.
func (s *Server) syncAuthorized(r *http.Request) bool {
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	sum := sha256.Sum256([]byte(token))
	return ok && subtle.ConstantTimeCompare(sum[:], s.syncTok[:]) == 1
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// apiSyncPing lets the extension's options page test the address and token.
func (s *Server) apiSyncPing(w http.ResponseWriter, r *http.Request) {
	if !s.syncAuthorized(r) {
		writeJSON(w, http.StatusUnauthorized, udemySyncAnswer{Errors: []string{"token inválido"}})
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// apiUdemySync takes the course curriculum and completion read by the
// browser extension and marks the matching steps.
func (s *Server) apiUdemySync(w http.ResponseWriter, r *http.Request) {
	if !s.syncAuthorized(r) {
		writeJSON(w, http.StatusUnauthorized, udemySyncAnswer{Errors: []string{"token inválido"}})
		return
	}
	var in track.UdemySync
	dec := json.NewDecoder(r.Body)
	if err := dec.Decode(&in); err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			writeJSON(w, http.StatusRequestEntityTooLarge, udemySyncAnswer{Errors: []string{"curso grande demais"}})
			return
		}
		writeJSON(w, http.StatusBadRequest, udemySyncAnswer{Errors: []string{"JSON inválido"}})
		return
	}
	res, err := s.svc.SyncUdemy(r.Context(), in)
	var ve *track.ValidationError
	switch {
	case errors.As(err, &ve):
		writeJSON(w, http.StatusUnprocessableEntity, udemySyncAnswer{Errors: ve.Problems})
		return
	case errors.Is(err, track.ErrNoUdemyTrack):
		writeJSON(w, http.StatusNotFound, udemySyncAnswer{Errors: []string{
			"nenhuma trilha tem o link desse curso: adicione https://www.udemy.com/course/" + in.CourseSlug + "/ como material de um passo"}})
		return
	case err != nil:
		s.logger.Error("udemy sync", "error", err)
		writeJSON(w, http.StatusInternalServerError, udemySyncAnswer{Errors: []string{"erro interno"}})
		return
	}
	if res.Done == nil {
		res.Done = []string{}
	}
	if res.Started == nil {
		res.Started = []string{}
	}
	if res.CompleteOnUdemy == nil {
		res.CompleteOnUdemy = []track.UdemyRef{}
	}
	writeJSON(w, http.StatusOK, udemySyncAnswer{UdemySyncResult: res, URL: s.public + "/t/" + res.TrackSlug})
}
