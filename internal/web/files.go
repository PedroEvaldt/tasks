package web

import (
	"errors"
	"fmt"
	"html/template"
	"io"
	"mime"
	"net/http"
	"strings"
	"time"

	"github.com/PedroEvaldt/tasks/internal/files"
	"github.com/PedroEvaldt/tasks/internal/track"
)

// maxUploadFiles is how many files one upload form may carry.
const maxUploadFiles = 10

// maxPreviewBytes caps how much of a text file is rendered in the page.
const maxPreviewBytes = 1 << 20

// uploadFiles stores the files of the "Arquivo" form and attaches each one
// to the step. The multipart body is streamed straight to disk, so large
// PDFs never sit in memory.
func (s *Server) uploadFiles(w http.ResponseWriter, r *http.Request) {
	stepID, ok := pathID(r)
	if !ok || s.files == nil {
		s.notFound(w, r)
		return
	}
	back := s.stepBack(r, stepID)
	// A big file over a slow link can take longer than the server's read and
	// write timeouts; without extending both, a file could be saved and the
	// answer lost, making the user upload it again.
	rc := http.NewResponseController(w)
	_ = rc.SetReadDeadline(time.Now().Add(15 * time.Minute))
	_ = rc.SetWriteDeadline(time.Now().Add(16 * time.Minute))

	mr, err := r.MultipartReader()
	if err != nil {
		s.setFlash(w, "Envio inválido: escolha um arquivo.")
		http.Redirect(w, r, back, http.StatusSeeOther) //nolint:gosec // back is built by the handlers
		return
	}

	var title string
	var saved []savedUpload
	var problems []string
	chosen := 0 // files picked in the form, accepted or not
	for {
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			problems = append(problems, "o envio foi interrompido ou passou do tamanho máximo")
			break
		}
		switch part.FormName() {
		case "title":
			b, _ := io.ReadAll(io.LimitReader(part, 1024))
			title = strings.TrimSpace(string(b))
		case "file":
			if part.FileName() == "" {
				break
			}
			chosen++
			name := files.CleanName(part.FileName())
			if len(saved) == maxUploadFiles {
				problems = append(problems, fmt.Sprintf("%s: no máximo %d arquivos por envio", name, maxUploadFiles))
				break
			}
			f, err := s.files.Save(name, part, s.maxFile)
			switch {
			case errors.Is(err, files.ErrType):
				problems = append(problems, name+": tipo de arquivo não aceito")
			case errors.Is(err, files.ErrTooLarge) || isTooLarge(err):
				problems = append(problems, fmt.Sprintf("%s: passa de %d MB", name, s.maxFile>>20))
			case err != nil:
				s.logger.Error("save upload", "error", err)
				problems = append(problems, name+": não foi possível salvar")
			default:
				saved = append(saved, savedUpload{name: name, file: f})
			}
		}
		_ = part.Close()
	}

	if len(saved) == 0 && len(problems) == 0 {
		problems = append(problems, "escolha um arquivo")
	}
	for _, u := range saved {
		t := ""
		if chosen == 1 {
			t = title // a title only makes sense when a single file was picked
		}
		_, err := s.svc.AddFileResource(r.Context(), stepID, t, track.FileInput{
			Key: u.file.Key, Name: u.name, Type: u.file.Type.MIME, Size: u.file.Size,
		})
		if err != nil {
			_ = s.files.Remove(u.file.Key)
			var ve *track.ValidationError
			if errors.As(err, &ve) {
				problems = append(problems, u.name+": "+strings.Join(ve.Problems, "; "))
				continue
			}
			if errors.Is(err, track.ErrNotFound) {
				s.notFound(w, r)
				return
			}
			s.serverError(w, r, err)
			return
		}
	}
	if len(problems) > 0 {
		s.setFlash(w, "Alguns arquivos não foram adicionados:\n"+strings.Join(problems, "\n"))
	}
	http.Redirect(w, r, back, http.StatusSeeOther) //nolint:gosec // back is built by the handlers
}

type savedUpload struct {
	name string
	file files.Saved
}

func isTooLarge(err error) bool {
	var mbe *http.MaxBytesError
	return errors.As(err, &mbe)
}

// serveFile sends a stored file. Types the browser can show (PDF, images,
// text) open inline; the rest download. Pages of this site may frame them
// (the preview), other sites may not, and nothing in a file may run script.
func (s *Server) serveFile(w http.ResponseWriter, r *http.Request) {
	res, ok := s.fileResource(w, r)
	if !ok {
		return
	}
	f, err := s.files.Open(res.FileKey)
	if err != nil {
		s.notFound(w, r)
		return
	}
	defer func() { _ = f.Close() }()
	// A big file over a slow link can take longer than the server's write timeout.
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(15 * time.Minute))
	info, err := f.Stat()
	if err != nil {
		s.serverError(w, r, err)
		return
	}

	t := files.TypeByMIME(res.FileType)
	disposition := "attachment"
	if t.Preview != files.PreviewNone && r.URL.Query().Get("download") == "" {
		disposition = "inline"
	}
	h := w.Header()
	h.Set("Content-Type", t.MIME)
	h.Set("Content-Disposition", mime.FormatMediaType(disposition, map[string]string{"filename": res.FileName}))
	h.Set("Cache-Control", "private, max-age=3600")
	h.Set("X-Frame-Options", "SAMEORIGIN")
	if t.Preview == files.PreviewPDF {
		// The browser's PDF viewer does not run under a sandbox policy.
		h.Set("Content-Security-Policy", "frame-ancestors 'self'")
	} else {
		h.Set("Content-Security-Policy", "default-src 'none'; img-src 'self'; style-src 'unsafe-inline'; frame-ancestors 'self'; sandbox")
	}
	http.ServeContent(w, r, "", info.ModTime(), f)
}

type previewData struct {
	R    track.Resource
	Kind files.Preview
	HTML template.HTML
	Text string
	Cut  bool
}

// previewResource returns the inline preview of a file for its card: the
// PDF viewer, the image, rendered Markdown or plain text.
func (s *Server) previewResource(w http.ResponseWriter, r *http.Request) {
	res, ok := s.fileResource(w, r)
	if !ok {
		return
	}
	data := previewData{R: res, Kind: files.TypeByMIME(res.FileType).Preview}
	if data.Kind == files.PreviewMarkdown || data.Kind == files.PreviewText {
		f, err := s.files.Open(res.FileKey)
		if err != nil {
			s.notFound(w, r)
			return
		}
		defer func() { _ = f.Close() }()
		b, err := io.ReadAll(io.LimitReader(f, maxPreviewBytes+1))
		if err != nil {
			s.serverError(w, r, err)
			return
		}
		if len(b) > maxPreviewBytes {
			b, data.Cut = b[:maxPreviewBytes], true
		}
		if data.Kind == files.PreviewMarkdown {
			data.HTML = markdown(string(b))
		} else {
			data.Text = string(b)
		}
	}
	w.Header().Set("Cache-Control", "no-store")
	s.renderTemplate(w, r, http.StatusOK, "track.html", "file-preview", data)
}

// fileResource loads the {id} resource and checks it is a stored file.
func (s *Server) fileResource(w http.ResponseWriter, r *http.Request) (track.Resource, bool) {
	id, ok := pathID(r)
	if !ok || s.files == nil {
		s.notFound(w, r)
		return track.Resource{}, false
	}
	res, err := s.svc.GetResource(r.Context(), id)
	if errors.Is(err, track.ErrNotFound) || (err == nil && res.Kind != track.KindFile) {
		s.notFound(w, r)
		return track.Resource{}, false
	}
	if err != nil {
		s.serverError(w, r, err)
		return track.Resource{}, false
	}
	return res, true
}

// fileURL is where a resource opens: its link, or the stored file.
func fileURL(r track.Resource) string {
	if r.Kind == track.KindFile {
		return "/files/" + r.ID.String()
	}
	return r.URL
}

// humanSize formats a byte count as "820 KB" or "2,3 MB".
func humanSize(n int64) string {
	switch {
	case n < 1<<10:
		return fmt.Sprintf("%d B", n)
	case n < 1<<20:
		return fmt.Sprintf("%d KB", (n+512)>>10)
	default:
		return strings.Replace(fmt.Sprintf("%.1f MB", float64(n)/(1<<20)), ".", ",", 1)
	}
}

// fileIcon picks the icon of a stored file from its type.
func fileIcon(mimeType string) template.HTML {
	switch files.TypeByMIME(mimeType).Preview {
	case files.PreviewPDF:
		return icon("file")
	case files.PreviewMarkdown, files.PreviewText:
		return icon("note")
	case files.PreviewImage:
		return icon("image")
	default:
		return icon("paperclip")
	}
}
