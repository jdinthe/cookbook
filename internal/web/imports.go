package web

import (
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/jdinthe/cookbook/internal/importer"
	"github.com/jdinthe/cookbook/internal/recipe"
	"github.com/jdinthe/cookbook/internal/store"
)

func (s *Server) importPage(w http.ResponseWriter, r *http.Request) {
	s.render(w, r, http.StatusOK, "import", "Add recipes", s.Imports.Enabled())
}

// importPDFs stores each uploaded PDF as a draft and queues it.
func (s *Server) importPDFs(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 20*importer.MaxPDF)
	if err := r.ParseMultipartForm(32 << 20); err != nil {
		http.Redirect(w, r, withMsg("/import", "error", "The upload was too large or broken. Try fewer PDFs at a time."), http.StatusSeeOther)
		return
	}
	var added int
	var problems []string
	for _, fh := range r.MultipartForm.File["pdfs"] {
		f, err := fh.Open()
		if err != nil {
			problems = append(problems, fh.Filename+": "+err.Error())
			continue
		}
		data, err := io.ReadAll(io.LimitReader(f, importer.MaxPDF+1))
		f.Close()
		if err == nil {
			_, err = s.Imports.Add(r.Context(), fh.Filename, data, userOf(r).Name)
		}
		if err != nil {
			problems = append(problems, fh.Filename+": "+err.Error())
			continue
		}
		added++
	}
	target := "/review"
	if added == 0 {
		target = "/import"
	}
	if added > 0 {
		target = withMsg(target, "flash", fmt.Sprintf("Added %s. Claude is reading them now.", plural(added, "PDF", "PDFs")))
	}
	if len(problems) > 0 {
		target = withMsg(target, "error", "Not added: "+strings.Join(problems, "; "))
	}
	http.Redirect(w, r, target, http.StatusSeeOther)
}

type reviewData struct {
	Drafts []*recipe.Recipe
	Busy   bool // something is still being read: refresh the page
}

func (s *Server) review(w http.ResponseWriter, r *http.Request) {
	list, _, err := s.Store.Search(r.Context(), store.Query{Status: recipe.StatusDraft})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	d := reviewData{Drafts: list}
	for _, rec := range list {
		if rec.ImportState == recipe.ImportQueued || rec.ImportState == recipe.ImportReading {
			d.Busy = true
		}
	}
	s.render(w, r, http.StatusOK, "review", "Needs review", d)
}

func (s *Server) retryImport(w http.ResponseWriter, r *http.Request) {
	id, _ := pathID(r)
	if err := s.Imports.Retry(r.Context(), id); err != nil {
		s.fail(w, r, err)
		return
	}
	http.Redirect(w, r, "/review", http.StatusSeeOther)
}

func plural(n int, one, many string) string {
	return funcs["plural"].(func(int, string, string) string)(n, one, many)
}
