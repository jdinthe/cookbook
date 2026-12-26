package web

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jdinthe/cookbook/internal/recipe"
	"github.com/jdinthe/cookbook/internal/shopping"
	"github.com/jdinthe/cookbook/internal/store"
)

type listsData struct {
	Lists []store.List
}

func (s *Server) lists(w http.ResponseWriter, r *http.Request) {
	lists, err := s.Store.Lists(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.render(w, r, http.StatusOK, "lists", "Lists", listsData{Lists: lists})
}

type listData struct {
	L        *store.List
	Sections []shopping.Section
	Total    int
	Done     int
	Multi    bool // more than one recipe: say where each line comes from
}

// loadList reads a list and builds its shopping list.
func (s *Server) loadList(r *http.Request) (*listData, error) {
	id, ok := pathID(r)
	if !ok {
		return nil, store.ErrNotFound
	}
	l, err := s.Store.List(r.Context(), id)
	if err != nil {
		return nil, err
	}
	src := make([]shopping.Recipe, len(l.Recipes))
	for i, rec := range l.Recipes {
		src[i] = shopping.Recipe{Name: rec.Name, Ingredients: rec.Ingredients}
	}
	d := &listData{L: l, Sections: shopping.Build(src, l.Checked), Multi: len(l.Recipes) > 1}
	for _, sec := range d.Sections {
		for _, it := range sec.Items {
			d.Total++
			if it.Checked {
				d.Done++
			}
		}
	}
	return d, nil
}

func (s *Server) failList(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, store.ErrNotFound) {
		s.render(w, r, http.StatusNotFound, "error", "Not found", "That list isn't here. Someone may have deleted it.")
		return
	}
	s.fail(w, r, err)
}

func (s *Server) showList(w http.ResponseWriter, r *http.Request) {
	d, err := s.loadList(r)
	if err != nil {
		s.failList(w, r, err)
		return
	}
	s.render(w, r, http.StatusOK, "list", d.L.Name, d)
}

// createList makes a list, and puts a recipe on it straight away when the
// form came from a recipe's page.
func (s *Server) createList(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	by := ""
	if u := userOf(r); u != nil {
		by = u.Name
	}
	id, err := s.Store.CreateList(ctx, r.FormValue("name"), by)
	if err != nil {
		http.Redirect(w, r, withMsg(back(r, "/lists"), "error", capitalizeFirst(err.Error())+"."), http.StatusSeeOther)
		return
	}
	l, err := s.Store.List(ctx, id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if rid, err := strconv.ParseInt(r.FormValue("recipe"), 10, 64); err == nil {
		if err := s.Store.SetOnList(ctx, id, rid, true); err != nil {
			s.fail(w, r, err)
			return
		}
		http.Redirect(w, r, withMsg(back(r, fmt.Sprintf("/lists/%d", id)), "flash", "Added to “"+l.Name+"”."), http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/lists/%d", id), http.StatusSeeOther)
}

func (s *Server) renameList(w http.ResponseWriter, r *http.Request) {
	id, _ := pathID(r)
	target := fmt.Sprintf("/lists/%d", id)
	if err := s.Store.RenameList(r.Context(), id, r.FormValue("name")); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			s.failList(w, r, err)
			return
		}
		http.Redirect(w, r, withMsg(target, "error", capitalizeFirst(err.Error())+"."), http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, withMsg(target, "flash", "Renamed."), http.StatusSeeOther)
}

func (s *Server) deleteList(w http.ResponseWriter, r *http.Request) {
	id, _ := pathID(r)
	l, err := s.Store.List(r.Context(), id)
	if err == nil {
		err = s.Store.DeleteList(r.Context(), id)
	}
	if err != nil {
		s.failList(w, r, err)
		return
	}
	http.Redirect(w, r, withMsg("/lists", "flash", "Deleted the list “"+l.Name+"”. Its recipes are still in the cookbook."), http.StatusSeeOther)
}

// listRecipe puts a recipe on a list (on=1) or takes it off.
func (s *Server) listRecipe(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id, _ := pathID(r)
	rid, err := strconv.ParseInt(r.FormValue("recipe"), 10, 64)
	if err != nil {
		s.fail(w, r, store.ErrNotFound)
		return
	}
	on := r.FormValue("on") == "1"
	l, err := s.Store.List(ctx, id)
	if err != nil {
		s.failList(w, r, err)
		return
	}
	rec, err := s.Store.Get(ctx, rid)
	if err == nil {
		err = s.Store.SetOnList(ctx, id, rid, on)
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	msg := "Added “" + rec.Name + "” to “" + l.Name + "”."
	if !on {
		msg = "Took “" + rec.Name + "” off “" + l.Name + "”."
	}
	http.Redirect(w, r, withMsg(back(r, fmt.Sprintf("/lists/%d", id)), "flash", msg), http.StatusSeeOther)
}

// checkItem crosses a line off. The page does this with fetch; without
// JavaScript it's a plain form.
func (s *Server) checkItem(w http.ResponseWriter, r *http.Request) {
	id, _ := pathID(r)
	key := r.FormValue("key")
	if key == "" || len(key) > 300 {
		http.Error(w, "which line?", http.StatusBadRequest)
		return
	}
	if err := s.Store.SetChecked(r.Context(), id, key, r.FormValue("on") == "1"); err != nil {
		s.fail(w, r, err)
		return
	}
	if r.Header.Get("X-Requested-With") == "fetch" {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/lists/%d", id), http.StatusSeeOther)
}

func (s *Server) clearChecks(w http.ResponseWriter, r *http.Request) {
	id, _ := pathID(r)
	if err := s.Store.ClearChecks(r.Context(), id); err != nil {
		s.fail(w, r, err)
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/lists/%d", id), http.StatusSeeOther)
}

// exportList writes a list as Markdown (for Obsidian), plain text or JSON.
func (s *Server) exportList(w http.ResponseWriter, r *http.Request) {
	d, err := s.loadList(r)
	if err != nil {
		s.failList(w, r, err)
		return
	}
	base := s.baseURL(r)
	var body []byte
	format, _ := strings.CutPrefix(r.PathValue("file"), "list.")
	switch format {
	case "md":
		w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
		body = []byte(listMarkdown(d, base))
	case "txt":
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		body = []byte(listText(d))
	case "json":
		w.Header().Set("Content-Type", "application/json")
		body, _ = json.MarshalIndent(listJSON(d, base), "", "  ")
	default:
		s.failList(w, r, store.ErrNotFound)
		return
	}
	if r.URL.Query().Has("download") {
		name := recipe.Slug(d.L.Name)
		if name == "" {
			name = "list"
		}
		w.Header().Set("Content-Disposition", `attachment; filename="`+name+"."+format+`"`)
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Write(body)
}

func (s *Server) baseURL(r *http.Request) string {
	if s.BaseURL != "" {
		return strings.TrimSuffix(s.BaseURL, "/")
	}
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	return scheme + "://" + r.Host
}

func recipeURL(base string, rec *recipe.Recipe) string {
	return fmt.Sprintf("%s/recipes/%d/%s", base, rec.ID, rec.Slug)
}

func itemLine(it shopping.Item, multi bool) string {
	line := it.Name
	if it.Amount != "" {
		line += " — " + it.Amount
	}
	if multi {
		line += " (" + strings.Join(it.From, ", ") + ")"
	}
	return line
}

// listMarkdown is an Obsidian-friendly note: front matter, links back to
// the recipes, and a task list per store section.
func listMarkdown(d *listData, base string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "---\ncookbook: %s/lists/%d\nupdated: %s\n---\n\n", base, d.L.ID, time.Now().Format("2006-01-02"))
	fmt.Fprintf(&b, "# %s\n\n", d.L.Name)
	if len(d.L.Recipes) > 0 {
		for _, rec := range d.L.Recipes {
			fmt.Fprintf(&b, "- [%s](%s)", mdEscape(rec.Name), recipeURL(base, rec))
			if len(rec.Authors) > 0 {
				fmt.Fprintf(&b, " by %s", rec.Byline())
			}
			b.WriteString("\n")
		}
		b.WriteString("\n")
	}
	for _, sec := range d.Sections {
		fmt.Fprintf(&b, "## %s\n\n", sec.Name)
		for _, it := range sec.Items {
			box := " "
			if it.Checked {
				box = "x"
			}
			fmt.Fprintf(&b, "- [%s] %s\n", box, itemLine(it, d.Multi))
		}
		b.WriteString("\n")
	}
	return strings.TrimRight(b.String(), "\n") + "\n"
}

var mdEscaper = strings.NewReplacer(`[`, `\[`, `]`, `\]`)

func mdEscape(s string) string { return mdEscaper.Replace(s) }

// listText is for pasting into a message or a notes app: only what's still
// left to buy.
func listText(d *listData) string {
	var b strings.Builder
	b.WriteString(d.L.Name + "\n")
	var names []string
	for _, rec := range d.L.Recipes {
		names = append(names, rec.Name)
	}
	if len(names) > 0 {
		b.WriteString("For: " + strings.Join(names, ", ") + "\n")
	}
	for _, sec := range d.Sections {
		var lines []string
		for _, it := range sec.Items {
			if !it.Checked {
				lines = append(lines, "- "+itemLine(it, false))
			}
		}
		if len(lines) > 0 {
			b.WriteString("\n" + strings.ToUpper(sec.Name) + "\n" + strings.Join(lines, "\n") + "\n")
		}
	}
	return b.String()
}

func listJSON(d *listData, base string) map[string]any {
	type rec struct {
		ID      int64    `json:"id"`
		Name    string   `json:"name"`
		Authors []string `json:"authors,omitempty"`
		URL     string   `json:"url"`
	}
	recs := []rec{}
	for _, r := range d.L.Recipes {
		recs = append(recs, rec{r.ID, r.Name, r.Authors, recipeURL(base, r)})
	}
	sections := d.Sections
	if sections == nil {
		sections = []shopping.Section{}
	}
	return map[string]any{
		"name":     d.L.Name,
		"url":      fmt.Sprintf("%s/lists/%d", base, d.L.ID),
		"updated":  d.L.UpdatedAt.UTC().Format(time.RFC3339),
		"recipes":  recs,
		"sections": sections,
	}
}

func capitalizeFirst(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}
