package template

import (
	"errors"
	"html/template"
	"io/fs"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
)

var (
	ErrTemplateExists = errors.New("template already exists")
	ErrNoTemplate     = errors.New("template not found")
)

// GenerateTemplates produces a map of templates based on a common base layout. It expects the following directory
// structure
//
// templates/contacts/index.html
// templates/contacts/new.html
// templates/names/index.html
// templates/names/new.html
//
// The base directory name does not matter, but it must not include an underscore as the first character. The base
// layouts should occur within a directory called _layouts in the root templates directory
//
// Any optional funcs FuncMaps are registered on the base layout before parsing, so templates may reference them.
func GenerateTemplates(templatesPath string, funcs ...template.FuncMap) (map[string]*template.Template, error) {
	templates := make(map[string]*template.Template)

	base := template.New("")
	for _, f := range funcs {
		base = base.Funcs(f)
	}
	base, err := base.ParseGlob(filepath.Join(templatesPath, "_layouts", "*.html"))
	if err != nil {
		return nil, err
	}

	err = fs.WalkDir(os.DirFS(templatesPath), ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}

		if d.IsDir() {
			return nil
		}
		if filepath.Ext(p) != ".html" {
			return nil
		}

		if strings.HasPrefix(p, "_") {
			return nil
		}

		if _, ok := templates[p]; ok {
			// this shouldn't be possible because the naming it based on file paths, but we should handle it if it does
			return ErrTemplateExists
		}

		cloned, err := base.Clone()
		if err != nil {
			return err
		}

		t, err := cloned.ParseFiles(filepath.Join(templatesPath, p))
		if err != nil {
			return err
		}

		templates[p] = t

		return nil
	})

	return templates, err
}

// Render finds the specified template in the map of templates, executes it,
// and streams it to the writer. If template execution fails after output has
// begun, the status and a partial response may already have been written.
//
// Render sets Content-Type to "text/html; charset=utf-8" unless the header
// already has a value. If the template isn't found, it returns ErrNoTemplate
// without touching the response.
func Render(w http.ResponseWriter, status int, templates map[string]*template.Template, ns, name string, data any) error {
	t, ok := templates[ns]
	if !ok {
		return ErrNoTemplate
	}

	name = path.Base(name)
	if t.Lookup(name) == nil {
		return ErrNoTemplate
	}

	// net/http's content sniffing labels many HTML fragments as text/plain.
	if w.Header().Get("Content-Type") == "" {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
	}
	w.WriteHeader(status)
	return t.ExecuteTemplate(w, name, data)
}
