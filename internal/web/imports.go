package web

import (
	"fmt"
	"io"
	"net/http"
	"sort"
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
	trust := r.FormValue("trust") == "1"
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
			_, err = s.Imports.Add(r.Context(), fh.Filename, data, userOf(r).Name, trust)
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
		msg := fmt.Sprintf("Added %s. Claude is reading them now.", plural(added, "PDF", "PDFs"))
		if trust {
			msg += " Each one goes straight into the cookbook once it's read, unless it looks like a duplicate."
		}
		target = withMsg(target, "flash", msg)
	}
	if len(problems) > 0 {
		target = withMsg(target, "error", "Not added: "+strings.Join(problems, "; "))
	}
	http.Redirect(w, r, target, http.StatusSeeOther)
}

// reviewData splits drafts into sections, oldest first, so new arrivals land
// at the end of their section rather than pushing the page down.
type reviewData struct {
	Ready     []*recipe.Recipe // read and waiting: what "Save all" saves
	Attention []*recipe.Recipe // likely duplicates and failures
	Reading   []*recipe.Recipe
	Waiting   []*recipe.Recipe
	Dups      int
	Failed    int
	Busy      bool // something is still being read: the page updates itself
}

// heldAsDuplicate: read, but kept back from "Save all" or "Skip review"
// because it looks like a recipe that's already there (the note says which).
func heldAsDuplicate(r *recipe.Recipe) bool {
	return r.ImportState == recipe.ImportReady && r.ImportError != ""
}

func (s *Server) review(w http.ResponseWriter, r *http.Request) {
	list, _, err := s.Store.Search(r.Context(), store.Query{Status: recipe.StatusDraft})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	sort.Slice(list, func(i, j int) bool { return list[i].ID < list[j].ID })
	var d reviewData
	for _, rec := range list {
		switch {
		case rec.ImportState == recipe.ImportQueued:
			d.Waiting = append(d.Waiting, rec)
		case rec.ImportState == recipe.ImportReading:
			d.Reading = append(d.Reading, rec)
		case rec.ImportState == recipe.ImportFailed:
			d.Failed++
			d.Attention = append(d.Attention, rec)
		case heldAsDuplicate(rec):
			d.Dups++
			d.Attention = append(d.Attention, rec)
		default:
			d.Ready = append(d.Ready, rec)
		}
	}
	d.Busy = len(d.Reading)+len(d.Waiting) > 0
	s.render(w, r, http.StatusOK, "review", "Needs review", d)
}

// saveAllReady saves every read draft without review, except ones that look
// like duplicates.
func (s *Server) saveAllReady(w http.ResponseWriter, r *http.Request) {
	list, _, err := s.Store.Search(r.Context(), store.Query{Status: recipe.StatusDraft})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	saved, held := 0, 0
	for _, rec := range list {
		if rec.ImportState != recipe.ImportReady || heldAsDuplicate(rec) {
			continue
		}
		ok, err := s.Imports.SaveIfUnique(r.Context(), rec.ID)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		if ok {
			saved++
		} else {
			held++
		}
	}
	msg := fmt.Sprintf("Saved %s to the cookbook.", plural(saved, "recipe", "recipes"))
	if held > 0 {
		msg += fmt.Sprintf(" %s like duplicates and %s still here.", plural(held, "looks", "look"), map[bool]string{true: "is", false: "are"}[held == 1])
	}
	http.Redirect(w, r, withMsg("/review", "flash", msg), http.StatusSeeOther)
}

// discardDrafts moves a group of drafts to the trash: "duplicates" (held
// back as likely duplicates) or "failed" (Claude couldn't read them).
func (s *Server) discardDrafts(w http.ResponseWriter, r *http.Request) {
	which := r.FormValue("which")
	list, _, err := s.Store.Search(r.Context(), store.Query{Status: recipe.StatusDraft})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	n := 0
	for _, rec := range list {
		if (which == "duplicates" && heldAsDuplicate(rec)) || (which == "failed" && rec.ImportState == recipe.ImportFailed) {
			if err := s.Store.Delete(r.Context(), rec.ID); err != nil {
				s.fail(w, r, err)
				return
			}
			n++
		}
	}
	msg := fmt.Sprintf("Discarded %s. They're in Recently deleted for %d days.", plural(n, "import", "imports"), TrashDays)
	http.Redirect(w, r, withMsg("/review", "flash", msg), http.StatusSeeOther)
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
