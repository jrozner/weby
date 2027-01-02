package template

import (
	"errors"
	"html/template"
	"net/http"
	"net/http/httptest"
	"os"
	"path"
	"strings"
	"testing"
)

// writeTree lays down a minimal template tree under a temp dir: a base layout
// that blocks "body", and a page whose body calls a "humanize" func.
func writeTree(t *testing.T) string {
	t.Helper()

	dir := t.TempDir()

	layouts := path.Join(dir, "_layouts")
	if err := os.MkdirAll(layouts, 0o755); err != nil {
		t.Fatalf("mkdir layouts: %v", err)
	}

	pages := path.Join(dir, "pages")
	if err := os.MkdirAll(pages, 0o755); err != nil {
		t.Fatalf("mkdir pages: %v", err)
	}

	if err := os.WriteFile(path.Join(layouts, "base.html"), []byte(`{{define "base"}}{{block "body" .}}{{end}}{{end}}`), 0o644); err != nil {
		t.Fatalf("write base.html: %v", err)
	}

	if err := os.WriteFile(path.Join(pages, "index.html"), []byte(`{{define "body"}}{{humanize .Value}}{{end}}`), 0o644); err != nil {
		t.Fatalf("write index.html: %v", err)
	}

	return dir
}

// TestGenerateTemplatesFuncMap verifies that a custom FuncMap is registered on
// the base layout so pages that reference the func parse and execute correctly.
func TestGenerateTemplatesFuncMap(t *testing.T) {
	dir := writeTree(t)

	funcs := template.FuncMap{
		"humanize": func(s string) string { return "HUMAN:" + s },
	}

	templates, err := GenerateTemplates(dir, funcs)
	if err != nil {
		t.Fatalf("GenerateTemplates: %v", err)
	}

	key := "pages/index.html"
	if _, ok := templates[key]; !ok {
		t.Fatalf("expected template map to contain key %q, got keys %v", key, keysOf(templates))
	}

	rec := httptest.NewRecorder()
	data := struct{ Value string }{Value: "world"}
	if err := Render(rec, 200, templates, key, "base", data); err != nil {
		t.Fatalf("Render: %v", err)
	}

	if got := rec.Body.String(); !strings.Contains(got, "HUMAN:world") {
		t.Fatalf("expected output to contain %q, got %q", "HUMAN:world", got)
	}
}

// TestGenerateTemplatesNoFuncs verifies the backward-compatible no-funcs call
// still succeeds and produces the expected page key.
func TestGenerateTemplatesNoFuncs(t *testing.T) {
	dir := t.TempDir()

	layouts := path.Join(dir, "_layouts")
	if err := os.MkdirAll(layouts, 0o755); err != nil {
		t.Fatalf("mkdir layouts: %v", err)
	}

	pages := path.Join(dir, "pages")
	if err := os.MkdirAll(pages, 0o755); err != nil {
		t.Fatalf("mkdir pages: %v", err)
	}

	if err := os.WriteFile(path.Join(layouts, "base.html"), []byte(`{{define "base"}}{{block "body" .}}{{end}}{{end}}`), 0o644); err != nil {
		t.Fatalf("write base.html: %v", err)
	}

	// A page that does not reference any custom func, so it parses without a FuncMap.
	if err := os.WriteFile(path.Join(pages, "index.html"), []byte(`{{define "body"}}plain{{end}}`), 0o644); err != nil {
		t.Fatalf("write index.html: %v", err)
	}

	templates, err := GenerateTemplates(dir)
	if err != nil {
		t.Fatalf("GenerateTemplates: %v", err)
	}

	key := "pages/index.html"
	if _, ok := templates[key]; !ok {
		t.Fatalf("expected template map to contain key %q, got keys %v", key, keysOf(templates))
	}
}

func TestGenerateTemplatesIgnoresNonHTMLFiles(t *testing.T) {
	dir := writeTree(t)
	ignored := path.Join(dir, "pages", "README.md")
	if err := os.WriteFile(ignored, []byte(`{{malformed`), 0o644); err != nil {
		t.Fatalf("write non-template file: %v", err)
	}

	templates, err := GenerateTemplates(dir, template.FuncMap{
		"humanize": func(s string) string { return s },
	})
	if err != nil {
		t.Fatalf("GenerateTemplates: %v", err)
	}
	if _, ok := templates["pages/README.md"]; ok {
		t.Fatal("GenerateTemplates included a non-HTML file")
	}
	if _, ok := templates["pages/index.html"]; !ok {
		t.Fatal("GenerateTemplates omitted an HTML template")
	}
}

func TestGenerateTemplatesMissingLayoutsReturnsError(t *testing.T) {
	if _, err := GenerateTemplates(t.TempDir()); err == nil {
		t.Fatal("GenerateTemplates returned nil error for missing layouts")
	}
}

func TestGenerateTemplatesMalformedLayoutReturnsError(t *testing.T) {
	dir := t.TempDir()
	layouts := path.Join(dir, "_layouts")
	if err := os.MkdirAll(layouts, 0o755); err != nil {
		t.Fatalf("mkdir layouts: %v", err)
	}
	if err := os.WriteFile(path.Join(layouts, "base.html"), []byte(`{{define "base"}}`), 0o644); err != nil {
		t.Fatalf("write malformed layout: %v", err)
	}

	if _, err := GenerateTemplates(dir); err == nil {
		t.Fatal("GenerateTemplates returned nil error for malformed layout")
	}
}

func TestRenderMissingTemplateDoesNotCommitResponse(t *testing.T) {
	tmpl := template.Must(template.New("root").Parse(`{{define "present"}}present{{end}}`))
	templates := map[string]*template.Template{"page": tmpl}
	w := newCommitTrackingWriter()

	err := Render(w, http.StatusCreated, templates, "page", "missing", nil)
	if err != ErrNoTemplate {
		t.Fatalf("Render error = %v, want %v", err, ErrNoTemplate)
	}
	if w.committed {
		t.Fatal("Render committed the response for a missing template")
	}
}

func TestRenderContentType(t *testing.T) {
	tmpl := template.Must(template.New("root").Parse(`{{define "row"}}<tr><td>a</td></tr>{{end}}`))
	templates := map[string]*template.Template{"page": tmpl}

	tests := []struct {
		name   string
		preset string
		want   string
	}{
		{name: "defaults to HTML for a fragment", want: "text/html; charset=utf-8"},
		{name: "keeps a value set by the handler", preset: "application/xhtml+xml", want: "application/xhtml+xml"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			if tt.preset != "" {
				rec.Header().Set("Content-Type", tt.preset)
			}

			if err := Render(rec, http.StatusOK, templates, "page", "row", nil); err != nil {
				t.Fatalf("Render: %v", err)
			}

			// Result holds the headers as they were when the status was written.
			if got := rec.Result().Header.Get("Content-Type"); got != tt.want {
				t.Errorf("Content-Type = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestRenderMissingTemplateLeavesHeadersUnchanged(t *testing.T) {
	tmpl := template.Must(template.New("root").Parse(`{{define "present"}}present{{end}}`))
	templates := map[string]*template.Template{"page": tmpl}

	tests := []struct {
		name     string
		ns       string
		template string
	}{
		{name: "unknown page", ns: "missing", template: "present"},
		{name: "unknown block", ns: "page", template: "missing"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := newCommitTrackingWriter()

			err := Render(w, http.StatusOK, templates, tt.ns, tt.template, nil)
			if !errors.Is(err, ErrNoTemplate) {
				t.Fatalf("Render error = %v, want %v", err, ErrNoTemplate)
			}
			if len(w.header) != 0 {
				t.Errorf("headers = %v, want none", w.header)
			}
		})
	}
}

type commitTrackingWriter struct {
	header    http.Header
	committed bool
}

func newCommitTrackingWriter() *commitTrackingWriter {
	return &commitTrackingWriter{header: make(http.Header)}
}

func (w *commitTrackingWriter) Header() http.Header {
	return w.header
}

func (w *commitTrackingWriter) Write(p []byte) (int, error) {
	w.committed = true
	return len(p), nil
}

func (w *commitTrackingWriter) WriteHeader(int) {
	w.committed = true
}

func keysOf(m map[string]*template.Template) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	return keys
}
