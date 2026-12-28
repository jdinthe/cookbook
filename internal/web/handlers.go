package web

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"github.com/jdinthe/cookbook/internal/recipe"
	"github.com/jdinthe/cookbook/internal/store"
)

type homeData struct {
	Pick   *recipe.Recipe // a random one, nil when there are no recipes
	Recent []*recipe.Recipe
	Tags   []store.Facet
}

const homeRecent = 5

// catalogParams are the query parameters that belong to the catalog. It used
// to be the home page, so old links to /?tag=... still need to work.
var catalogParams = []string{"q", "cook", "tag", "source", "rating", "sort", "view", "deleted"}

// home suggests something to cook: a random recipe, the newest ones, and tags.
func (s *Server) home(w http.ResponseWriter, r *http.Request) {
	v := r.URL.Query()
	for _, p := range catalogParams {
		if v.Has(p) {
			http.Redirect(w, r, "/recipes?"+r.URL.RawQuery, http.StatusSeeOther)
			return
		}
	}
	ctx := r.Context()
	var d homeData
	var err error
	not, _ := strconv.ParseInt(v.Get("not"), 10, 64)
	if d.Pick, err = s.Store.Random(ctx, not); err != nil && !errors.Is(err, store.ErrNotFound) {
		s.fail(w, r, err)
		return
	}
	if d.Recent, _, err = s.Store.Search(ctx, store.Query{Limit: homeRecent}); err != nil {
		s.fail(w, r, err)
		return
	}
	if d.Tags, err = s.Store.Tags(ctx); err != nil {
		s.fail(w, r, err)
		return
	}
	s.render(w, r, http.StatusOK, "home", "", d)
}

type catalogData struct {
	Recipes  []*recipe.Recipe
	Total    int
	Query    url.Values
	Q        string
	Cook     *store.Facet // set on a cook's page
	Filters  map[string]string
	Active   []chip
	Cooks    []store.Facet
	Tags     []store.Facet
	Sources  []store.Facet
	Deleted  *recipe.Recipe // just deleted, for "Undo"
	Filtered bool
	View     string // "cards" or "rows"
	ViewURL  map[string]string
}

const viewCookie = "view"

// catalogView reads the saved card/row choice. A ?view= link saves a new
// choice and redirects to the same page without it.
func catalogView(w http.ResponseWriter, r *http.Request) (string, bool) {
	if v := r.URL.Query().Get("view"); v != "" {
		if v != "rows" {
			v = "cards"
		}
		http.SetCookie(w, &http.Cookie{Name: viewCookie, Value: v, Path: "/", MaxAge: 400 * 24 * 3600, SameSite: http.SameSiteLaxMode})
		http.Redirect(w, r, r.URL.Path+without(r.URL.Query(), "view"), http.StatusSeeOther)
		return "", true
	}
	if c, err := r.Cookie(viewCookie); err == nil && c.Value == "rows" {
		return "rows", false
	}
	return "cards", false
}

type chip struct {
	Label  string
	Remove string // link without this filter
}

// catalog lists recipes, with search and filters. It also serves cooks' pages.
func (s *Server) catalog(w http.ResponseWriter, r *http.Request) {
	view, done := catalogView(w, r)
	if done {
		return
	}
	ctx := r.Context()
	v := r.URL.Query()
	q := store.Query{
		Text: strings.TrimSpace(v.Get("q")), Cook: v.Get("cook"), Tag: v.Get("tag"),
		Source: v.Get("source"), Sort: v.Get("sort"),
	}
	switch rating := v.Get("rating"); rating {
	case "unrated":
		q.Unrated = true
	case "":
	default:
		q.MinRating, _ = strconv.Atoi(rating)
	}
	d := catalogData{Query: v, Q: q.Text, Filters: map[string]string{}, View: view, ViewURL: map[string]string{}}
	for _, name := range []string{"cards", "rows"} {
		c := url.Values{}
		for k, vs := range v {
			c[k] = vs
		}
		c.Set("view", name)
		d.ViewURL[name] = r.URL.Path + "?" + c.Encode()
	}
	var err error
	if d.Cooks, err = s.Store.Cooks(ctx); err != nil {
		s.fail(w, r, err)
		return
	}
	if d.Tags, err = s.Store.Tags(ctx); err != nil {
		s.fail(w, r, err)
		return
	}
	if d.Sources, err = s.Store.Sources(ctx); err != nil {
		s.fail(w, r, err)
		return
	}
	title := "Recipes"
	if key := r.PathValue("key"); key != "" { // a cook's page
		q.Cook = key
		for i := range d.Cooks {
			if d.Cooks[i].Key == key {
				d.Cook = &d.Cooks[i]
			}
		}
		if d.Cook == nil {
			s.render(w, r, http.StatusNotFound, "error", "Not found", "There are no recipes by that cook.")
			return
		}
		title = d.Cook.Name
		if q.Sort == "" {
			q.Sort = "name"
		}
	}
	if d.Recipes, d.Total, err = s.Store.Search(ctx, q); err != nil {
		s.fail(w, r, err)
		return
	}

	name := func(list []store.Facet, key string) string {
		for _, f := range list {
			if f.Key == key {
				return f.Name
			}
		}
		return key
	}
	if d.Cook == nil && q.Cook != "" {
		d.Active = append(d.Active, chip{"By " + name(d.Cooks, q.Cook), without(v, "cook")})
	}
	if q.Tag != "" {
		d.Active = append(d.Active, chip{"#" + name(d.Tags, q.Tag), without(v, "tag")})
	}
	if q.Source != "" {
		d.Active = append(d.Active, chip{"From " + name(d.Sources, q.Source), without(v, "source")})
	}
	if q.Unrated {
		d.Active = append(d.Active, chip{"Not rated yet", without(v, "rating")})
	} else if q.MinRating > 0 {
		d.Active = append(d.Active, chip{strings.Repeat("★", q.MinRating) + " and up", without(v, "rating")})
	}
	d.Filtered = q.Text != "" || len(d.Active) > 0

	if id, err := strconv.ParseInt(v.Get("deleted"), 10, 64); err == nil {
		if rec, err := s.Store.Get(ctx, id); err == nil && rec.DeletedAt != nil {
			d.Deleted = rec
		}
	}
	s.render(w, r, http.StatusOK, "recipes", title, d)
}

func without(v url.Values, keys ...string) string {
	return funcs["without"].(func(url.Values, ...string) string)(v, keys...)
}

type showData struct {
	R      *recipe.Recipe
	JSONLD map[string]any
	Lists  []store.List
	On     map[int64]bool // lists this recipe is on
}

func (s *Server) showRecipe(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		s.fail(w, r, store.ErrNotFound)
		return
	}
	rec, err := s.Store.Get(r.Context(), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if rec.Status == recipe.StatusDraft && rec.DeletedAt == nil {
		http.Redirect(w, r, fmt.Sprintf("/recipes/%d/edit", id), http.StatusSeeOther)
		return
	}
	d := showData{R: rec, JSONLD: rec.SchemaOrg(s.BaseURL)}
	if d.Lists, err = s.Store.Lists(r.Context()); err != nil {
		s.fail(w, r, err)
		return
	}
	if d.On, err = s.Store.ListsWith(r.Context(), id); err != nil {
		s.fail(w, r, err)
		return
	}
	s.render(w, r, http.StatusOK, "recipe", rec.Name, d)
}

type formData struct {
	R          *recipe.Recipe
	New        bool
	Problem    string
	Duplicates []*recipe.Recipe
	Cooks      []store.Facet
	Tags       []store.Facet
	Sources    []store.Facet
}

func (s *Server) form(w http.ResponseWriter, r *http.Request, code int, d formData) {
	ctx := r.Context()
	d.Cooks, _ = s.Store.Cooks(ctx)
	d.Tags, _ = s.Store.Tags(ctx)
	d.Sources, _ = s.Store.Sources(ctx)
	title := "Add a recipe"
	if d.R.Status == recipe.StatusDraft {
		title = "Review " + d.R.Name
		d.Duplicates, _ = s.Store.Duplicates(ctx, d.R.ID, &d.R.Content)
	} else if !d.New {
		title = "Edit " + d.R.Name
		d.Duplicates, _ = s.Store.Duplicates(ctx, d.R.ID, &d.R.Content)
	}
	s.render(w, r, code, "edit", title, d)
}

func (s *Server) newRecipe(w http.ResponseWriter, r *http.Request) {
	s.form(w, r, http.StatusOK, formData{R: &recipe.Recipe{}, New: true})
}

func (s *Server) editRecipe(w http.ResponseWriter, r *http.Request) {
	id, _ := pathID(r)
	rec, err := s.Store.Get(r.Context(), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.form(w, r, http.StatusOK, formData{R: rec})
}

const maxUpload = 100 << 20

// contentFromForm reads the editor form.
func contentFromForm(r *http.Request) recipe.Content {
	f := r.FormValue
	c := recipe.Content{
		Name: f("name"), Authors: []string{f("authors")}, Source: f("source"), URL: f("url"),
		Description: f("description"), Yield: f("yield"), PrepTime: f("prep_time"),
		CookTime: f("cook_time"), TotalTime: f("total_time"),
		Ingredients: []string{f("ingredients")}, Steps: parseSteps(f("steps")),
		Tags: []string{f("tags")}, Category: f("category"), Cuisine: f("cuisine"), Notes: f("notes"),
	}
	c.Normalize()
	return c
}

// parseSteps splits the steps box: on blank lines if there are any (so a
// step can wrap onto several lines), otherwise one step per line.
func parseSteps(text string) []string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	if !blankLine.MatchString(text) {
		return []string{text}
	}
	var out []string
	for _, p := range blankLine.Split(text, -1) {
		if p = strings.Join(strings.Fields(p), " "); p != "" {
			out = append(out, p)
		}
	}
	return out
}

var blankLine = regexp.MustCompile(`\n[ \t]*\n`)

func formRating(r *http.Request) int {
	n, err := strconv.Atoi(r.FormValue("rating"))
	if err != nil || n < 0 || n > 5 {
		return 0
	}
	return n
}

func (s *Server) createRecipe(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxUpload)
	if err := r.ParseMultipartForm(32 << 20); err != nil && !errors.Is(err, http.ErrNotMultipart) {
		s.form(w, r, http.StatusBadRequest, formData{R: &recipe.Recipe{}, New: true, Problem: "The upload was too large or broken: " + err.Error()})
		return
	}
	rec := &recipe.Recipe{Content: contentFromForm(r), Rating: formRating(r), AddedBy: userOf(r).Name}
	if err := rec.Validate(); err != nil {
		s.form(w, r, http.StatusUnprocessableEntity, formData{R: rec, New: true, Problem: err.Error()})
		return
	}
	id, err := s.Store.Create(r.Context(), rec)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	target := fmt.Sprintf("/recipes/%d", id)
	if msg := s.savePhotos(r, id); msg != "" {
		target = withMsg(target, "error", msg)
	}
	http.Redirect(w, r, target, http.StatusSeeOther)
}

func (s *Server) updateRecipe(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		s.fail(w, r, store.ErrNotFound)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxUpload)
	if err := r.ParseMultipartForm(32 << 20); err != nil && !errors.Is(err, http.ErrNotMultipart) {
		http.Error(w, "The upload was too large or broken: "+err.Error(), http.StatusBadRequest)
		return
	}
	ctx := r.Context()
	rec, err := s.Store.Get(ctx, id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	rec.Content = contentFromForm(r)
	if err := rec.Validate(); err != nil {
		s.form(w, r, http.StatusUnprocessableEntity, formData{R: rec, Problem: err.Error()})
		return
	}
	if err := s.Store.Update(ctx, id, &rec.Content, recipe.StatusSaved); err != nil {
		s.fail(w, r, err)
		return
	}
	if n := formRating(r); n != rec.Rating {
		if err := s.Store.SetRating(ctx, id, n); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	target := withMsg(fmt.Sprintf("/recipes/%d", id), "flash", "Saved.")
	if msg := s.savePhotos(r, id); msg != "" {
		target = withMsg(fmt.Sprintf("/recipes/%d", id), "error", msg)
	}
	http.Redirect(w, r, target, http.StatusSeeOther)
}

func (s *Server) rateRecipe(w http.ResponseWriter, r *http.Request) {
	id, _ := pathID(r)
	if err := s.Store.SetRating(r.Context(), id, formRating(r)); err != nil {
		s.fail(w, r, err)
		return
	}
	if r.Header.Get("X-Requested-With") == "fetch" {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	http.Redirect(w, r, back(r, fmt.Sprintf("/recipes/%d", id)), http.StatusSeeOther)
}

func (s *Server) deleteRecipe(w http.ResponseWriter, r *http.Request) {
	id, _ := pathID(r)
	rec, err := s.Store.Get(r.Context(), id)
	if err == nil {
		err = s.Store.Delete(r.Context(), id)
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if rec.Status == recipe.StatusDraft {
		http.Redirect(w, r, withMsg("/review", "flash", "Discarded “"+rec.Name+"”."), http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/recipes?deleted=%d", id), http.StatusSeeOther)
}

func (s *Server) restoreRecipe(w http.ResponseWriter, r *http.Request) {
	id, _ := pathID(r)
	if err := s.Store.Restore(r.Context(), id); err != nil {
		s.fail(w, r, err)
		return
	}
	http.Redirect(w, r, withMsg(back(r, fmt.Sprintf("/recipes/%d", id)), "flash", "Restored."), http.StatusSeeOther)
}

func (s *Server) original(w http.ResponseWriter, r *http.Request) {
	id, _ := pathID(r)
	rec, err := s.Store.Get(r.Context(), id)
	if err == nil && rec.Original == "" {
		err = store.ErrNotFound
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "application/pdf")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`inline; filename="%s.pdf"`, rec.Slug))
	http.ServeFile(w, r, filepath.Join(s.DataDir, "originals", filepath.Base(rec.Original)))
}

type cookGroup struct {
	Letter string
	Cooks  []store.Facet
}

// cooks is the rolodex: every cook, filed by surname.
func (s *Server) cooks(w http.ResponseWriter, r *http.Request) {
	list, err := s.Store.Cooks(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	sort.SliceStable(list, func(i, j int) bool {
		a, b := surname(list[i].Name), surname(list[j].Name)
		if a != b {
			return a < b
		}
		return strings.ToLower(list[i].Name) < strings.ToLower(list[j].Name)
	})
	var groups []cookGroup
	for _, c := range list {
		l := "#"
		if sn := []rune(surname(c.Name)); len(sn) > 0 && unicode.IsLetter(sn[0]) {
			l = string(unicode.ToUpper(sn[0]))
		}
		if len(groups) == 0 || groups[len(groups)-1].Letter != l {
			groups = append(groups, cookGroup{Letter: l})
		}
		g := &groups[len(groups)-1]
		g.Cooks = append(g.Cooks, c)
	}
	s.render(w, r, http.StatusOK, "cooks", "Cooks", groups)
}

// surname files "Melissa Clark" under C, and "Grandma" under G.
func surname(name string) string {
	f := strings.Fields(name)
	if len(f) == 0 {
		return ""
	}
	last := f[len(f)-1]
	switch strings.ToLower(strings.TrimSuffix(last, ".")) {
	case "jr", "sr", "ii", "iii", "iv":
		if len(f) > 1 {
			last = f[len(f)-2]
		}
	}
	return recipe.Key(last)
}

func (s *Server) trash(w http.ResponseWriter, r *http.Request) {
	list, _, err := s.Store.Search(r.Context(), store.Query{Trash: true, Sort: "deleted"})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.render(w, r, http.StatusOK, "trash", "Recently deleted", list)
}

func removeQuiet(path string) {
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		fmt.Fprintln(os.Stderr, "remove:", err)
	}
}
