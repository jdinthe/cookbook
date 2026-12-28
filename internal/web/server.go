// Package web serves the cookbook: pages, photos and the JSON API.
package web

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"html/template"
	"io/fs"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/jdinthe/cookbook/internal/auth"
	"github.com/jdinthe/cookbook/internal/importer"
	"github.com/jdinthe/cookbook/internal/store"
)

//go:embed templates/*.html
var templateFS embed.FS

//go:embed static
var staticFS embed.FS

// TrashDays is how long deleted recipes can be restored.
const TrashDays = 30

// Config sets up a Server.
type Config struct {
	Store   *store.Store
	Auth    *auth.Auth
	Imports *importer.Queue
	DataDir string // photos/ and originals/ live here
	BaseURL string
	Version string
}

// Server is the cookbook's HTTP side.
type Server struct {
	Config
	pages map[string]*template.Template
}

// New parses the templates and makes the data folders.
func New(cfg Config) (*Server, error) {
	for _, d := range []string{"photos", "originals"} {
		if err := os.MkdirAll(filepath.Join(cfg.DataDir, d), 0o755); err != nil {
			return nil, err
		}
	}
	s := &Server{Config: cfg, pages: map[string]*template.Template{}}
	base := template.Must(template.New("base").Funcs(funcs).ParseFS(templateFS, "templates/base.html"))
	names, err := fs.Glob(templateFS, "templates/*.html")
	if err != nil {
		return nil, err
	}
	for _, n := range names {
		name := strings.TrimSuffix(filepath.Base(n), ".html")
		if name == "base" {
			continue
		}
		t, err := template.Must(base.Clone()).ParseFS(templateFS, n)
		if err != nil {
			return nil, fmt.Errorf("template %s: %w", n, err)
		}
		s.pages[name] = t
	}
	return s, nil
}

// Handler is the whole site.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	static, _ := fs.Sub(staticFS, "static")
	fileServer := http.FileServerFS(static)
	mux.Handle("GET /static/", http.StripPrefix("/static/", cacheFor(24*time.Hour, fileServer)))
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("ok\n")) })
	mux.HandleFunc("GET /login", s.Auth.Login)
	mux.HandleFunc("GET /auth/callback", s.Auth.Callback)
	mux.HandleFunc("POST /logout", s.logout)

	mux.HandleFunc("GET /{$}", s.home)
	mux.HandleFunc("GET /recipes", s.catalog)
	mux.HandleFunc("GET /import", s.importPage)
	mux.HandleFunc("POST /import", s.importPDFs)
	mux.HandleFunc("GET /review", s.review)
	mux.HandleFunc("POST /review/save-all", s.saveAllReady)
	mux.HandleFunc("POST /review/discard", s.discardDrafts)
	mux.HandleFunc("POST /recipes/{id}/retry", s.retryImport)
	mux.HandleFunc("GET /recipes/new", s.newRecipe)
	mux.HandleFunc("POST /recipes", s.createRecipe)
	mux.HandleFunc("GET /recipes/{id}", s.showRecipe)
	mux.HandleFunc("GET /recipes/{id}/{slug}", s.showRecipe)
	mux.HandleFunc("GET /recipes/{id}/edit", s.editRecipe)
	mux.HandleFunc("POST /recipes/{id}", s.updateRecipe)
	mux.HandleFunc("POST /recipes/{id}/rating", s.rateRecipe)
	mux.HandleFunc("POST /recipes/{id}/delete", s.deleteRecipe)
	mux.HandleFunc("POST /recipes/{id}/restore", s.restoreRecipe)
	mux.HandleFunc("POST /recipes/{id}/photos", s.addPhotos)
	mux.HandleFunc("GET /recipes/{id}/original.pdf", s.original)
	mux.HandleFunc("POST /photos/{id}/delete", s.deletePhoto)
	mux.HandleFunc("POST /photos/{id}/move", s.movePhoto)
	mux.HandleFunc("GET /photos/{file}", s.photoFile)
	mux.HandleFunc("GET /cooks", s.cooks)
	mux.HandleFunc("GET /cooks/{key}", s.catalog)
	mux.HandleFunc("GET /trash", s.trash)
	mux.HandleFunc("GET /lists", s.lists)
	mux.HandleFunc("POST /lists", s.createList)
	mux.HandleFunc("GET /lists/{id}", s.showList)
	mux.HandleFunc("POST /lists/{id}", s.renameList)
	mux.HandleFunc("POST /lists/{id}/delete", s.deleteList)
	mux.HandleFunc("POST /lists/{id}/recipes", s.listRecipe)
	mux.HandleFunc("POST /lists/{id}/check", s.checkItem)
	mux.HandleFunc("POST /lists/{id}/clear", s.clearChecks)
	mux.HandleFunc("GET /lists/{id}/{file}", s.exportList)

	mux.HandleFunc("GET /api/recipes", s.apiRecipes)
	mux.HandleFunc("GET /api/recipes/{id}", s.apiRecipe)
	mux.HandleFunc("GET /api/cooks", s.apiCooks)
	mux.HandleFunc("PUT /api/recipes/{id}/rating", s.apiRate)
	mux.HandleFunc("GET /export.zip", s.export)

	return http.NewCrossOriginProtection().Handler(s.requireUser(logRequests(mux)))
}

var public = []string{"/healthz", "/login", "/auth/callback", "/static/"}

// requireUser sends anyone not signed in to sign in. API tokens may only read
// the API and the export.
func (s *Server) requireUser(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for _, p := range public {
			if r.URL.Path == p || (strings.HasSuffix(p, "/") && strings.HasPrefix(r.URL.Path, p)) {
				next.ServeHTTP(w, r)
				return
			}
		}
		u := s.Auth.UserFrom(r)
		api := strings.HasPrefix(r.URL.Path, "/api/") || r.URL.Path == "/export.zip"
		switch {
		case u == nil && api:
			w.Header().Set("WWW-Authenticate", `Bearer realm="cookbook"`)
			jsonError(w, http.StatusUnauthorized, "sign in, or send an API token")
			return
		case u == nil:
			if r.Method == http.MethodGet {
				http.Redirect(w, r, "/login?next="+url.QueryEscape(r.URL.RequestURI()), http.StatusFound)
			} else {
				http.Error(w, "Your sign-in has expired. Sign in again.", http.StatusUnauthorized)
			}
			return
		case u.API && (!api || r.Method != http.MethodGet):
			jsonError(w, http.StatusForbidden, "API tokens are read-only")
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), userKey{}, u)))
	})
}

type userKey struct{}

func userOf(r *http.Request) *auth.User {
	u, _ := r.Context().Value(userKey{}).(*auth.User)
	return u
}

type statusWriter struct {
	http.ResponseWriter
	code int
}

func (w *statusWriter) WriteHeader(c int)           { w.code = c; w.ResponseWriter.WriteHeader(c) }
func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		sw := &statusWriter{ResponseWriter: w, code: 200}
		next.ServeHTTP(sw, r)
		lvl := slog.LevelDebug
		if sw.code >= 500 {
			lvl = slog.LevelError
		} else if r.Method != http.MethodGet {
			lvl = slog.LevelInfo
		}
		slog.Log(r.Context(), lvl, "request", "method", r.Method, "path", r.URL.Path, "status", sw.code,
			"ms", time.Since(start).Milliseconds())
	})
}

func cacheFor(d time.Duration, h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "public, max-age="+strconv.Itoa(int(d.Seconds())))
		h.ServeHTTP(w, r)
	})
}

// page is what every template gets.
type page struct {
	Title   string
	User    *auth.User
	Dev     bool
	Version string
	Path    string
	Flash   string
	Error   string
	Review  int // drafts waiting for review
	Data    any
}

func (s *Server) render(w http.ResponseWriter, r *http.Request, code int, name, title string, data any) {
	t := s.pages[name]
	if t == nil {
		http.Error(w, "no template "+name, http.StatusInternalServerError)
		return
	}
	p := page{
		Title: title, User: userOf(r), Dev: s.Auth.Dev(), Version: s.Version, Path: r.URL.Path,
		Flash: r.URL.Query().Get("flash"), Error: r.URL.Query().Get("error"), Data: data,
	}
	if p.User != nil {
		p.Review, _ = s.Store.Count(r.Context(), "draft")
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	if err := t.ExecuteTemplate(w, "base", p); err != nil {
		slog.Error("render", "page", name, "err", err)
	}
}

func (s *Server) fail(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, store.ErrNotFound) {
		s.render(w, r, http.StatusNotFound, "error", "Not found", "That recipe isn't here. It may have been deleted for good.")
		return
	}
	slog.Error("request failed", "path", r.URL.Path, "err", err)
	s.render(w, r, http.StatusInternalServerError, "error", "Something went wrong", "Something went wrong on our side: "+err.Error())
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	s.Auth.Logout(w, r)
	s.render(w, r, http.StatusOK, "signedout", "Signed out", nil)
}

// PurgeLoop empties the trash of recipes deleted more than TrashDays ago,
// now and every few hours, until ctx ends.
func (s *Server) PurgeLoop(ctx context.Context) {
	for {
		gone, err := s.Store.Purge(ctx, time.Now().AddDate(0, 0, -TrashDays))
		if err != nil {
			slog.Error("emptying the trash", "err", err)
		}
		for _, r := range gone {
			for _, p := range r.Photos {
				s.removePhotoFiles(p.ID)
			}
			if r.Original != "" {
				os.Remove(filepath.Join(s.DataDir, "originals", r.Original))
			}
			slog.Info("removed from the trash for good", "recipe", r.ID, "name", r.Name)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(6 * time.Hour):
		}
	}
}

func pathID(r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	return id, err == nil && id > 0
}

// back returns a same-site path to go back to: the form's "next" field, else
// fallback.
func back(r *http.Request, fallback string) string {
	n := r.FormValue("next")
	if strings.HasPrefix(n, "/") && !strings.HasPrefix(n, "//") && !strings.Contains(n, `\`) {
		return n
	}
	return fallback
}

// withMsg adds a flash or error message to a redirect target.
func withMsg(target, key, msg string) string {
	if msg == "" {
		return target
	}
	sep := "?"
	if strings.Contains(target, "?") {
		sep = "&"
	}
	return target + sep + key + "=" + url.QueryEscape(msg)
}
