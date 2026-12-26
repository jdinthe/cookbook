package web

import (
	"archive/zip"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/jdinthe/cookbook/internal/recipe"
	"github.com/jdinthe/cookbook/internal/store"
)

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	enc.Encode(v)
}

func jsonError(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}

type apiSummary struct {
	ID      int64    `json:"id"`
	Name    string   `json:"name"`
	Authors []string `json:"authors"`
	Source  string   `json:"source,omitempty"`
	Tags    []string `json:"tags"`
	Rating  *int     `json:"rating"`
	URL     string   `json:"url"`
	JSON    string   `json:"json"`
	Thumb   string   `json:"thumbnail,omitempty"`
}

func (s *Server) summary(r *recipe.Recipe) apiSummary {
	base := strings.TrimRight(s.BaseURL, "/")
	out := apiSummary{
		ID: r.ID, Name: r.Name, Authors: r.Authors, Source: r.Source, Tags: r.Tags,
		URL: fmt.Sprintf("%s/recipes/%d", base, r.ID), JSON: fmt.Sprintf("%s/api/recipes/%d", base, r.ID),
	}
	if out.Authors == nil {
		out.Authors = []string{}
	}
	if out.Tags == nil {
		out.Tags = []string{}
	}
	if r.Rating > 0 {
		n := r.Rating
		out.Rating = &n
	}
	if c := r.Cover(); c != nil {
		out.Thumb = fmt.Sprintf("%s/photos/%d_thumb.jpg", base, c.ID)
	}
	return out
}

// apiRecipes: GET /api/recipes?q=&cook=&tag=&source=&min_rating=&sort=&limit=&offset=
func (s *Server) apiRecipes(w http.ResponseWriter, r *http.Request) {
	v := r.URL.Query()
	q := store.Query{Text: v.Get("q"), Cook: v.Get("cook"), Tag: v.Get("tag"), Source: v.Get("source"), Sort: v.Get("sort")}
	q.MinRating, _ = strconv.Atoi(v.Get("min_rating"))
	q.Limit, _ = strconv.Atoi(v.Get("limit"))
	q.Offset, _ = strconv.Atoi(v.Get("offset"))
	if q.Limit <= 0 || q.Limit > 500 {
		q.Limit = 100
	}
	list, total, err := s.Store.Search(r.Context(), q)
	if err != nil {
		jsonError(w, http.StatusInternalServerError, err.Error())
		return
	}
	out := make([]apiSummary, 0, len(list))
	for _, rec := range list {
		out = append(out, s.summary(rec))
	}
	writeJSON(w, http.StatusOK, map[string]any{"total": total, "recipes": out})
}

// apiRecipe: GET /api/recipes/{id}, the schema.org Recipe.
func (s *Server) apiRecipe(w http.ResponseWriter, r *http.Request) {
	id, _ := pathID(r)
	rec, err := s.Store.Get(r.Context(), id)
	if err == nil && rec.DeletedAt != nil {
		err = store.ErrNotFound
	}
	if err == store.ErrNotFound {
		jsonError(w, http.StatusNotFound, "no such recipe")
		return
	} else if err != nil {
		jsonError(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.Header().Set("Content-Type", "application/ld+json")
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	enc.Encode(rec.SchemaOrg(s.BaseURL))
}

func (s *Server) apiCooks(w http.ResponseWriter, r *http.Request) {
	list, err := s.Store.Cooks(r.Context())
	if err != nil {
		jsonError(w, http.StatusInternalServerError, err.Error())
		return
	}
	type cook struct {
		Key     string `json:"key"`
		Name    string `json:"name"`
		Recipes int    `json:"recipes"`
	}
	out := make([]cook, 0, len(list))
	for _, c := range list {
		out = append(out, cook{c.Key, c.Name, c.Count})
	}
	writeJSON(w, http.StatusOK, map[string]any{"cooks": out})
}

// apiRate: PUT /api/recipes/{id}/rating {"rating": 4} (null or 0 clears).
func (s *Server) apiRate(w http.ResponseWriter, r *http.Request) {
	id, _ := pathID(r)
	var body struct {
		Rating *int `json:"rating"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1024)).Decode(&body); err != nil {
		jsonError(w, http.StatusBadRequest, "send {\"rating\": 1-5, or null}")
		return
	}
	n := 0
	if body.Rating != nil {
		n = *body.Rating
	}
	if err := s.Store.SetRating(r.Context(), id, n); err == store.ErrNotFound {
		jsonError(w, http.StatusNotFound, "no such recipe")
		return
	} else if err != nil {
		jsonError(w, http.StatusBadRequest, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// export streams a zip of every saved recipe as schema.org JSON, with the
// photos and original PDFs.
func (s *Server) export(w http.ResponseWriter, r *http.Request) {
	list, _, err := s.Store.Search(r.Context(), store.Query{})
	if err != nil {
		jsonError(w, http.StatusInternalServerError, err.Error())
		return
	}
	name := "cookbook-" + time.Now().Format("2006-01-02") + ".zip"
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	z := zip.NewWriter(w)
	defer z.Close()
	addFile := func(zipName, path string) {
		f, err := os.Open(path)
		if err != nil {
			slog.Warn("export: file missing", "path", path, "err", err)
			return
		}
		defer f.Close()
		out, err := z.CreateHeader(&zip.FileHeader{Name: zipName, Method: zip.Store, Modified: time.Now()})
		if err == nil {
			_, err = io.Copy(out, f)
		}
		if err != nil {
			slog.Warn("export", "file", zipName, "err", err)
		}
	}
	for _, rec := range list {
		base := fmt.Sprintf("%d-%s", rec.ID, rec.Slug)
		out, err := z.Create("recipes/" + base + ".json")
		if err != nil {
			return
		}
		enc := json.NewEncoder(out)
		enc.SetIndent("", "  ")
		enc.Encode(rec.SchemaOrg(s.BaseURL))
		for _, p := range rec.Photos {
			full, _ := s.photoPaths(p.ID)
			addFile(fmt.Sprintf("photos/%d.jpg", p.ID), full)
		}
		if rec.Original != "" {
			addFile("originals/"+base+".pdf", filepath.Join(s.DataDir, "originals", filepath.Base(rec.Original)))
		}
	}
}
