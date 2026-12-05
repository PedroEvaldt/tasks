// Package files stores the files attached to steps (PDFs, Markdown, images,
// documents) on disk and decides which types are accepted and how each one
// may be shown in the browser.
package files

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

// Preview says how a stored file is shown on the track page.
type Preview string

// Previews.
const (
	PreviewPDF      Preview = "pdf"
	PreviewMarkdown Preview = "markdown"
	PreviewText     Preview = "text"
	PreviewImage    Preview = "image"
	// PreviewNone files are only downloaded.
	PreviewNone Preview = ""
)

// Type is an accepted file type.
type Type struct {
	MIME    string
	Label   string
	Preview Preview
	// sniffed is the prefix http.DetectContentType must report for the
	// content to be accepted; empty skips the check.
	sniffed string
}

// types is the allowlist, by lower-case extension. Anything a browser could
// run as a page (HTML, SVG, XML) is left out on purpose.
var types = map[string]Type{
	".pdf":      {MIME: "application/pdf", Label: "PDF", Preview: PreviewPDF, sniffed: "application/pdf"},
	".md":       {MIME: "text/markdown; charset=utf-8", Label: "Markdown", Preview: PreviewMarkdown, sniffed: "text/plain; charset=utf-8"},
	".markdown": {MIME: "text/markdown; charset=utf-8", Label: "Markdown", Preview: PreviewMarkdown, sniffed: "text/plain; charset=utf-8"},
	".txt":      {MIME: "text/plain; charset=utf-8", Label: "Texto", Preview: PreviewText, sniffed: "text/plain; charset=utf-8"},
	".png":      {MIME: "image/png", Label: "Imagem", Preview: PreviewImage, sniffed: "image/png"},
	".jpg":      {MIME: "image/jpeg", Label: "Imagem", Preview: PreviewImage, sniffed: "image/jpeg"},
	".jpeg":     {MIME: "image/jpeg", Label: "Imagem", Preview: PreviewImage, sniffed: "image/jpeg"},
	".webp":     {MIME: "image/webp", Label: "Imagem", Preview: PreviewImage, sniffed: "image/webp"},
	".gif":      {MIME: "image/gif", Label: "Imagem", Preview: PreviewImage, sniffed: "image/gif"},
	".docx":     {MIME: "application/vnd.openxmlformats-officedocument.wordprocessingml.document", Label: "Word", sniffed: "application/zip"},
	".pptx":     {MIME: "application/vnd.openxmlformats-officedocument.presentationml.presentation", Label: "PowerPoint", sniffed: "application/zip"},
	".xlsx":     {MIME: "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet", Label: "Planilha", sniffed: "application/zip"},
	".odt":      {MIME: "application/vnd.oasis.opendocument.text", Label: "Documento", sniffed: "application/zip"},
	".epub":     {MIME: "application/epub+zip", Label: "EPUB", sniffed: "application/zip"},
	".zip":      {MIME: "application/zip", Label: "ZIP", sniffed: "application/zip"},
}

// Accept is the value for an <input type="file" accept="..."> listing every
// accepted extension.
func Accept() string {
	exts := make([]string, 0, len(types))
	for ext := range types {
		exts = append(exts, ext)
	}
	return strings.Join(exts, ",")
}

// NameWithExt makes sure name carries an accepted extension, taking it from
// the HTTP Content-Type when the name has none (e.g. ".../download").
func NameWithExt(name, contentType string) string {
	if _, ok := types[strings.ToLower(filepath.Ext(name))]; ok {
		return name
	}
	mediaType, _, err := mime.ParseMediaType(contentType)
	if err != nil {
		return name
	}
	for _, ext := range []string{".pdf", ".md", ".txt", ".png", ".jpg", ".webp", ".gif", ".docx", ".pptx", ".xlsx", ".odt", ".epub", ".zip"} {
		if t := types[ext]; strings.HasPrefix(t.MIME, mediaType) {
			if name == "" || name == "arquivo" {
				return "arquivo" + ext
			}
			return name + ext
		}
	}
	return name
}

// ErrType means the file's extension or content is not accepted.
var ErrType = errors.New("file type not accepted")

// ErrTooLarge means the file is over the size limit.
var ErrTooLarge = errors.New("file too large")

// TypeOf finds the accepted type for a file name and its first bytes.
func TypeOf(name string, head []byte) (Type, error) {
	t, ok := types[strings.ToLower(filepath.Ext(name))]
	if !ok {
		return Type{}, ErrType
	}
	if t.sniffed != "" && !strings.HasPrefix(http.DetectContentType(head), t.sniffed) {
		return Type{}, ErrType
	}
	if strings.HasPrefix(t.MIME, "text/") && !utf8.Valid(trimPartialRune(head)) {
		return Type{}, ErrType
	}
	return t, nil
}

// TypeByMIME returns the type stored for a file, for serving it.
func TypeByMIME(mime string) Type {
	for _, t := range types {
		if t.MIME == mime {
			return t
		}
	}
	return Type{MIME: "application/octet-stream", Label: "Arquivo"}
}

// trimPartialRune drops a UTF-8 sequence cut in half at the end of a sniff
// buffer, so a valid file is not rejected for where the buffer ended. Only
// an incomplete final sequence is dropped; invalid bytes stay and fail.
func trimPartialRune(b []byte) []byte {
	for i := 1; i < utf8.UTFMax && i <= len(b); i++ {
		if utf8.RuneStart(b[len(b)-i]) {
			if !utf8.FullRune(b[len(b)-i:]) {
				return b[:len(b)-i]
			}
			return b
		}
	}
	return b
}

// CleanName makes an uploaded name safe to show and to send back in a
// Content-Disposition header.
func CleanName(name string) string {
	name = filepath.Base(strings.ReplaceAll(name, "\\", "/"))
	name = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f || r == '"' || r == '/' {
			return -1
		}
		return r
	}, name)
	name = strings.TrimSpace(name)
	if r := []rune(name); len(r) > maxNameRunes {
		ext := []rune(filepath.Ext(name))
		if len(ext) > 16 { // not a real extension: just part of the name
			ext = nil
		}
		name = string(r[:maxNameRunes-len(ext)]) + string(ext)
	}
	if name == "" || name == "." {
		return "arquivo"
	}
	return name
}

// maxNameRunes caps the stored original file name.
const maxNameRunes = 150

var keyPattern = regexp.MustCompile(`^[0-9a-f]{32}$`)

// ValidKey reports whether key is a name this store could have created; any
// other value (paths, dots) is refused before touching the disk.
func ValidKey(key string) bool { return keyPattern.MatchString(key) }

// Store keeps files in one directory, under random names.
type Store struct {
	dir string
}

// NewStore creates the directory when needed.
func NewStore(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return nil, fmt.Errorf("create files dir: %w", err)
	}
	return &Store{dir: dir}, nil
}

func newKey() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

// Saved describes a stored file.
type Saved struct {
	Key  string
	Size int64
	Type Type
}

// Save checks the type and size of r and stores it. The file only gets its
// final name once it was written completely, so a failed upload leaves
// nothing behind.
func (s *Store) Save(name string, r io.Reader, maxBytes int64) (Saved, error) {
	head := make([]byte, 512)
	n, err := io.ReadFull(r, head)
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
		return Saved{}, fmt.Errorf("read upload: %w", err)
	}
	head = head[:n]
	if n == 0 {
		return Saved{}, ErrType
	}
	t, err := TypeOf(name, head)
	if err != nil {
		return Saved{}, err
	}

	key, err := newKey()
	if err != nil {
		return Saved{}, err
	}
	tmp, err := os.CreateTemp(s.dir, ".upload-*")
	if err != nil {
		return Saved{}, fmt.Errorf("create temp file: %w", err)
	}
	defer func() { _ = os.Remove(tmp.Name()) }()

	written, err := io.Copy(tmp, io.LimitReader(io.MultiReader(bytes.NewReader(head), r), maxBytes+1))
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return Saved{}, fmt.Errorf("write upload: %w", err)
	}
	if written > maxBytes {
		return Saved{}, ErrTooLarge
	}
	if err := os.Rename(tmp.Name(), s.path(key)); err != nil {
		return Saved{}, fmt.Errorf("store upload: %w", err)
	}
	return Saved{Key: key, Size: written, Type: t}, nil
}

// SaveMarkdown stores Markdown written by Claude. The content is checked for
// UTF-8 and size only: unlike an upload there is no extension to trust, and
// Markdown may legitimately start with something that looks like HTML.
func (s *Store) SaveMarkdown(content string, maxBytes int64) (Saved, error) {
	if !utf8.ValidString(content) || strings.TrimSpace(content) == "" {
		return Saved{}, ErrType
	}
	if int64(len(content)) > maxBytes {
		return Saved{}, ErrTooLarge
	}
	key, err := newKey()
	if err != nil {
		return Saved{}, err
	}
	tmp, err := os.CreateTemp(s.dir, ".upload-*")
	if err != nil {
		return Saved{}, fmt.Errorf("create temp file: %w", err)
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	_, err = tmp.WriteString(content)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return Saved{}, fmt.Errorf("write markdown: %w", err)
	}
	if err := os.Rename(tmp.Name(), s.path(key)); err != nil {
		return Saved{}, fmt.Errorf("store markdown: %w", err)
	}
	return Saved{Key: key, Size: int64(len(content)), Type: types[".md"]}, nil
}

func (s *Store) path(key string) string { return filepath.Join(s.dir, key) }

// Open opens a stored file.
func (s *Store) Open(key string) (*os.File, error) {
	if !ValidKey(key) {
		return nil, fs.ErrNotExist
	}
	return os.Open(s.path(key))
}

// Remove deletes a stored file; a missing file is not an error.
func (s *Store) Remove(key string) error {
	if !ValidKey(key) {
		return nil
	}
	if err := os.Remove(s.path(key)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// Sweep removes the stored files for which remove returns true, given the
// file's key and modification time, plus temp files of uploads interrupted
// over an hour ago. Files it did not create are left alone.
func (s *Store) Sweep(remove func(key string, modTime time.Time) bool, now time.Time) (int, error) {
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return 0, fmt.Errorf("list files: %w", err)
	}
	removed := 0
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		switch {
		case strings.HasPrefix(name, ".upload-"):
			if now.Sub(info.ModTime()) < time.Hour {
				continue
			}
		case !ValidKey(name) || !remove(name, info.ModTime()):
			continue
		}
		if err := os.Remove(s.path(name)); err == nil {
			removed++
		}
	}
	return removed, nil
}
