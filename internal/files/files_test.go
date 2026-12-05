package files

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

var pdf = []byte("%PDF-1.7\n1 0 obj << /Type /Catalog >> endobj\n%%EOF\n")

func TestTypeOf(t *testing.T) {
	png := []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR")
	cases := []struct {
		name string
		head []byte
		ok   bool
		want Preview
	}{
		{"apostila.PDF", pdf, true, PreviewPDF},
		{"resumo.md", []byte("# Título\n\n- ação"), true, PreviewMarkdown},
		{"notas.txt", []byte("texto simples"), true, PreviewText},
		{"diagrama.png", png, true, PreviewImage},
		{"fake.pdf", []byte("<html><script>alert(1)</script>"), false, ""},
		{"fake.png", pdf, false, ""},
		{"page.html", []byte("<html></html>"), false, ""},
		{"icon.svg", []byte("<svg xmlns='http://www.w3.org/2000/svg'/>"), false, ""},
		{"run.exe", []byte("MZ\x90\x00"), false, ""},
		{"sem-extensao", []byte("x"), false, ""},
		{"binario.md", []byte{0xff, 0xfe, 0x00, 0x01}, false, ""},
		{"cortado.md", []byte("# ação \xc3"), true, PreviewMarkdown},
		{"latin1.txt", []byte("a\xe7\xe3o"), false, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := TypeOf(c.name, c.head)
			if (err == nil) != c.ok {
				t.Fatalf("err = %v, want ok %v", err, c.ok)
			}
			if c.ok && got.Preview != c.want {
				t.Errorf("preview = %q, want %q", got.Preview, c.want)
			}
		})
	}
}

func TestCleanName(t *testing.T) {
	cases := map[string]string{
		"apostila.pdf":                    "apostila.pdf",
		"../../etc/passwd":                "passwd",
		`C:\Users\pedro\aula 1.pdf`:       "aula 1.pdf",
		"nome\"com\naspas.pdf":            "nomecomaspas.pdf",
		"":                                "arquivo",
		strings.Repeat("a", 200) + ".pdf": strings.Repeat("a", 146) + ".pdf",
		"." + strings.Repeat("b", 151):    "." + strings.Repeat("b", 149),
		"x." + strings.Repeat("c", 200):   "x." + strings.Repeat("c", 148),
	}
	for in, want := range cases {
		if got := CleanName(in); got != want {
			t.Errorf("CleanName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestStoreSaveOpenRemove(t *testing.T) {
	s, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	saved, err := s.Save("aula.pdf", strings.NewReader(string(pdf)), 1<<20)
	if err != nil {
		t.Fatalf("Save: %v", err)
	}
	if !ValidKey(saved.Key) || saved.Size != int64(len(pdf)) || saved.Type.Preview != PreviewPDF {
		t.Errorf("saved = %+v", saved)
	}
	f, err := s.Open(saved.Key)
	if err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
	if err := s.Remove(saved.Key); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Open(saved.Key); err == nil {
		t.Error("removed file still opens")
	}
	if _, err := s.Open("../files_test.go"); err == nil {
		t.Error("path traversal must be refused")
	}
}

func TestStoreRejectsAndLeavesNothing(t *testing.T) {
	dir := t.TempDir()
	s, _ := NewStore(dir)
	if _, err := s.Save("big.txt", strings.NewReader(strings.Repeat("a", 2048)), 1024); !errors.Is(err, ErrTooLarge) {
		t.Errorf("over the limit: %v", err)
	}
	if _, err := s.Save("x.svg", strings.NewReader("<svg/>"), 1024); !errors.Is(err, ErrType) {
		t.Errorf("svg: %v", err)
	}
	if _, err := s.Save("empty.pdf", strings.NewReader(""), 1024); !errors.Is(err, ErrType) {
		t.Errorf("empty: %v", err)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 0 {
		t.Errorf("rejected uploads left files: %v", entries)
	}
}

func TestSweep(t *testing.T) {
	dir := t.TempDir()
	s, _ := NewStore(dir)
	keep, _ := s.Save("a.txt", strings.NewReader("a"), 100)
	drop, _ := s.Save("b.txt", strings.NewReader("b"), 100)
	_ = os.WriteFile(filepath.Join(dir, "README"), []byte("not ours"), 0o600)
	staleTmp := filepath.Join(dir, ".upload-123")
	freshTmp := filepath.Join(dir, ".upload-456")
	_ = os.WriteFile(staleTmp, []byte("x"), 0o600)
	_ = os.WriteFile(freshTmp, []byte("x"), 0o600)
	old := time.Now().Add(-2 * time.Hour)
	_ = os.Chtimes(staleTmp, old, old)

	asked := map[string]bool{}
	n, err := s.Sweep(func(key string, _ time.Time) bool {
		asked[key] = true
		return key == drop.Key
	}, time.Now())
	if err != nil || n != 2 {
		t.Fatalf("Sweep = %d, %v", n, err)
	}
	if asked["README"] || asked[".upload-123"] {
		t.Error("only stored keys are offered to the callback")
	}
	for path, want := range map[string]bool{
		keep.Key: true, drop.Key: false, "README": true, ".upload-123": false, ".upload-456": true,
	} {
		_, err := os.Stat(filepath.Join(dir, path))
		if (err == nil) != want {
			t.Errorf("%s exists = %v, want %v", path, err == nil, want)
		}
	}
}

func TestNameWithExt(t *testing.T) {
	cases := []struct{ name, ct, want string }{
		{"apostila.pdf", "application/octet-stream", "apostila.pdf"},
		{"download", "application/pdf", "download.pdf"},
		{"", "image/png", "arquivo.png"},
		{"resumo", "text/markdown; charset=utf-8", "resumo.md"},
		{"pagina", "text/html", "pagina"},
	}
	for _, c := range cases {
		if got := NameWithExt(c.name, c.ct); got != c.want {
			t.Errorf("NameWithExt(%q, %q) = %q, want %q", c.name, c.ct, got, c.want)
		}
	}
}
