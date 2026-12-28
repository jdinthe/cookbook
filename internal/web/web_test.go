package web

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/jdinthe/cookbook/internal/auth"
	"github.com/jdinthe/cookbook/internal/importer"
	"github.com/jdinthe/cookbook/internal/recipe"
	"github.com/jdinthe/cookbook/internal/store"
)

type env struct {
	t   *testing.T
	srv *Server
	h   http.Handler
}

func newEnv(t *testing.T, devUser string) *env {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "cookbook.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	cfg := auth.Config{DevUser: devUser, APITokens: []string{"read-token"}, Key: []byte(strings.Repeat("k", 32)),
		BaseURL: "http://cookbook.test"}
	if devUser == "" {
		cfg.Issuer, cfg.ClientID, cfg.ClientSecret = "http://id.invalid", "c", "s"
	}
	a, err := auth.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	q := importer.NewQueue(st, dir, fakeReader{})
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go q.Run(ctx)
	srv, err := New(Config{Store: st, Auth: a, Imports: q, DataDir: dir, BaseURL: "http://cookbook.test", Version: "test"})
	if err != nil {
		t.Fatal(err)
	}
	return &env{t: t, srv: srv, h: srv.Handler()}
}

func (e *env) do(req *http.Request) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, req)
	return rec
}

func (e *env) get(path string) *httptest.ResponseRecorder {
	return e.do(httptest.NewRequest("GET", path, nil))
}

func (e *env) post(path string, form url.Values) *httptest.ResponseRecorder {
	req := httptest.NewRequest("POST", path, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return e.do(req)
}

func jpegBytes(t *testing.T) []byte {
	img := image.NewRGBA(image.Rect(0, 0, 64, 48))
	for i := range img.Pix {
		img.Pix[i] = 200
	}
	img.Set(0, 0, color.Black)
	var b bytes.Buffer
	if err := jpeg.Encode(&b, img, nil); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func multipartBody(t *testing.T, fields url.Values, files map[string][]byte) (io.Reader, string) {
	var b bytes.Buffer
	mw := multipart.NewWriter(&b)
	for k, vs := range fields {
		for _, v := range vs {
			mw.WriteField(k, v)
		}
	}
	for name, data := range files {
		fw, err := mw.CreateFormFile("photos", name)
		if err != nil {
			t.Fatal(err)
		}
		fw.Write(data)
	}
	mw.Close()
	return &b, mw.FormDataContentType()
}

func TestRecipeLifecycle(t *testing.T) {
	e := newEnv(t, "Sam")

	// Create with a photo, through the editor form.
	body, ctype := multipartBody(t, url.Values{
		"name":        {"Shakshuka With Feta"},
		"authors":     {"By Melissa Clark"},
		"source":      {"NYT Cooking"},
		"ingredients": {"For the sauce:\n3 tablespoons olive oil\n\n6 eggs"},
		"steps":       {"Step 1 Heat the oil.\nStep 2 Add the eggs."},
		"tags":        {"Eggs, brunch"},
		"notes":       {"Use more feta."},
		"rating":      {"4"},
	}, map[string][]byte{"plate.jpg": jpegBytes(t)})
	req := httptest.NewRequest("POST", "/recipes", body)
	req.Header.Set("Content-Type", ctype)
	rec := e.do(req)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/recipes/1" {
		t.Fatalf("create: %d %s %s", rec.Code, rec.Header().Get("Location"), rec.Body)
	}

	page := e.get("/recipes/1")
	if page.Code != 200 {
		t.Fatalf("show: %d", page.Code)
	}
	html := page.Body.String()
	for _, want := range []string{
		`href="/cooks/melissa-clark">Melissa Clark</a>`, // credited and linked
		"<h3>For the sauce</h3>",                        // ingredient heading
		"<li>Heat the oil.</li>",                        // "Step 1" removed
		"Use more feta.",
		`/photos/1.jpg`,
		`"@type":"Recipe"`, // JSON-LD
		"Added", "by Sam",
	} {
		if !strings.Contains(html, want) {
			t.Errorf("recipe page missing %q", want)
		}
	}
	if got := e.get("/photos/1_thumb.jpg"); got.Code != 200 || got.Header().Get("Content-Type") != "image/jpeg" {
		t.Errorf("thumb: %d", got.Code)
	}

	// Search and the cook's page.
	if !strings.Contains(e.get("/recipes?q=feta").Body.String(), "Shakshuka With Feta") {
		t.Error("search missed the recipe")
	}
	if strings.Contains(e.get("/recipes?q=lasagna").Body.String(), "Shakshuka With Feta") {
		t.Error("search matched the wrong recipe")
	}
	if c := e.get("/cooks/melissa-clark"); c.Code != 200 || !strings.Contains(c.Body.String(), "Shakshuka") {
		t.Errorf("cook page: %d", c.Code)
	}
	if c := e.get("/cooks"); !strings.Contains(c.Body.String(), `id="letter-C"`) {
		t.Error("rolodex doesn't file Clark under C")
	}

	// Rating with fetch.
	req = httptest.NewRequest("POST", "/recipes/1/rating", strings.NewReader("rating=2"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("X-Requested-With", "fetch")
	if rec := e.do(req); rec.Code != http.StatusNoContent {
		t.Errorf("rate: %d", rec.Code)
	}

	// The API gives schema.org JSON.
	var doc map[string]any
	json.Unmarshal(e.get("/api/recipes/1").Body.Bytes(), &doc)
	if doc["@type"] != "Recipe" || doc["x-cookbook"].(map[string]any)["rating"] != 2.0 {
		t.Errorf("api doc: %v", doc)
	}
	author := doc["author"].([]any)[0].(map[string]any)
	if author["name"] != "Melissa Clark" {
		t.Errorf("author %v", author)
	}

	// Edit keeps photos and updates content.
	rec = e.post("/recipes/1", url.Values{"name": {"Shakshuka"}, "authors": {"Melissa Clark"}, "rating": {"2"}})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("update: %d %s", rec.Code, rec.Body)
	}
	if !strings.Contains(e.get("/recipes/1").Body.String(), "/photos/1.jpg") {
		t.Error("photo lost on edit")
	}

	// A missing title is refused and the form keeps what was typed.
	rec = e.post("/recipes/1", url.Values{"name": {""}, "notes": {"keep me"}})
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "keep me") {
		t.Errorf("invalid update: %d", rec.Code)
	}

	// Delete, undo.
	if rec := e.post("/recipes/1/delete", nil); rec.Header().Get("Location") != "/recipes?deleted=1" {
		t.Errorf("delete: %s", rec.Header().Get("Location"))
	}
	if !strings.Contains(e.get("/recipes?deleted=1").Body.String(), "Undo") {
		t.Error("no undo after delete")
	}
	if !strings.Contains(e.get("/trash").Body.String(), "Shakshuka") {
		t.Error("not in trash")
	}
	e.post("/recipes/1/restore", nil)
	if !strings.Contains(e.get("/recipes").Body.String(), "Shakshuka") {
		t.Error("not restored")
	}
}

func TestPhotoManagement(t *testing.T) {
	e := newEnv(t, "Sam")
	e.post("/recipes", url.Values{"name": {"Soup"}})
	for i := 0; i < 3; i++ {
		body, ctype := multipartBody(t, nil, map[string][]byte{"p.jpg": jpegBytes(t)})
		req := httptest.NewRequest("POST", "/recipes/1/photos", body)
		req.Header.Set("Content-Type", ctype)
		if rec := e.do(req); rec.Code != http.StatusSeeOther || strings.Contains(rec.Header().Get("Location"), "error") {
			t.Fatalf("upload: %d %s", rec.Code, rec.Header().Get("Location"))
		}
	}
	order := func() []int64 {
		r, _ := e.srv.Store.Get(t.Context(), 1)
		var ids []int64
		for _, p := range r.Photos {
			ids = append(ids, p.ID)
		}
		return ids
	}
	e.post("/photos/3/move", url.Values{"dir": {"cover"}})
	if got := order(); !reflect.DeepEqual(got, []int64{3, 1, 2}) {
		t.Errorf("after cover: %v", got)
	}
	e.post("/photos/3/move", url.Values{"dir": {"right"}})
	if got := order(); !reflect.DeepEqual(got, []int64{1, 3, 2}) {
		t.Errorf("after right: %v", got)
	}
	e.post("/photos/1/delete", nil)
	if got := order(); !reflect.DeepEqual(got, []int64{3, 2}) {
		t.Errorf("after delete: %v", got)
	}
	if e.get("/photos/1.jpg").Code != 404 {
		t.Error("deleted photo still served")
	}

	// A HEIC upload gives a message, not a failure.
	heic := append([]byte{0, 0, 0, 24}, []byte("ftypheic\x00\x00\x00\x00")...)
	body, ctype := multipartBody(t, nil, map[string][]byte{"IMG_1.HEIC": heic})
	req := httptest.NewRequest("POST", "/recipes/1/photos", body)
	req.Header.Set("Content-Type", ctype)
	if loc := e.do(req).Header().Get("Location"); !strings.Contains(loc, "HEIC") {
		t.Errorf("heic message missing: %s", loc)
	}
}

func TestAccess(t *testing.T) {
	e := newEnv(t, "") // real sign-in required

	if rec := e.get("/recipes/1"); rec.Code != http.StatusFound || !strings.HasPrefix(rec.Header().Get("Location"), "/login?next=%2Frecipes%2F1") {
		t.Errorf("anonymous page: %d %s", rec.Code, rec.Header().Get("Location"))
	}
	if rec := e.get("/api/recipes"); rec.Code != http.StatusUnauthorized {
		t.Errorf("anonymous api: %d", rec.Code)
	}
	if rec := e.get("/healthz"); rec.Code != 200 {
		t.Errorf("healthz: %d", rec.Code)
	}
	if rec := e.get("/static/style.css"); rec.Code != 200 {
		t.Errorf("static: %d", rec.Code)
	}

	// API tokens read, and only read.
	withToken := func(method, path string) int {
		req := httptest.NewRequest(method, path, nil)
		req.Header.Set("Authorization", "Bearer read-token")
		return e.do(req).Code
	}
	if c := withToken("GET", "/api/recipes"); c != 200 {
		t.Errorf("token read: %d", c)
	}
	if c := withToken("GET", "/"); c != http.StatusForbidden {
		t.Errorf("token on a page: %d", c)
	}
	if c := withToken("PUT", "/api/recipes/1/rating"); c != http.StatusForbidden {
		t.Errorf("token write: %d", c)
	}
}

func TestCrossSiteFormRefused(t *testing.T) {
	e := newEnv(t, "Sam")
	req := httptest.NewRequest("POST", "/recipes", strings.NewReader("name=Spam"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	if rec := e.do(req); rec.Code != http.StatusForbidden {
		t.Errorf("cross-site post: %d", rec.Code)
	}
}

func TestParseSteps(t *testing.T) {
	if got := parseSteps("Heat the oil.\nAdd eggs."); !reflect.DeepEqual(got, []string{"Heat the oil.\nAdd eggs."}) {
		t.Errorf("one per line: %q", got) // Normalize splits these lines later
	}
	got := parseSteps("Heat the oil\nuntil it shimmers.\r\n\r\nAdd eggs.\n  \n")
	if !reflect.DeepEqual(got, []string{"Heat the oil until it shimmers.", "Add eggs."}) {
		t.Errorf("blank-line steps: %q", got)
	}
}

func TestSteps(t *testing.T) {
	got := steps([]string{"Step 1 Heat oil.", "STEP 2: Add eggs.", "3. Serve.", "10) Wait.", "Stepping back, admire.", "2 eggs go in."})
	want := []string{"Heat oil.", "Add eggs.", "Serve.", "Wait.", "Stepping back, admire.", "2 eggs go in."}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("steps = %q", got)
	}
}

type fakeReader struct{}

func (fakeReader) Extract(context.Context, []byte) (recipe.Content, error) {
	return recipe.Content{Name: "Shakshuka With Feta", Authors: []string{"Melissa Clark"}, Source: "NYT Cooking",
		Ingredients: []string{"6 eggs"}, Steps: []string{"Cook."}}, nil
}

func TestImportFlow(t *testing.T) {
	e := newEnv(t, "Sam")
	body, ctype := multipartPDFs(t, map[string][]byte{"1014721-shakshuka-with-feta.pdf": []byte("%PDF-1.7 fake"), "notes.txt": []byte("hi")})
	req := httptest.NewRequest("POST", "/import", body)
	req.Header.Set("Content-Type", ctype)
	rec := e.do(req)
	loc := rec.Header().Get("Location")
	if !strings.HasPrefix(loc, "/review") || !strings.Contains(loc, "notes.txt") {
		t.Fatalf("import redirect %q", loc)
	}
	deadline := time.Now().Add(5 * time.Second)
	for !strings.Contains(e.get("/review").Body.String(), "by Melissa Clark") {
		if time.Now().After(deadline) {
			t.Fatal("import never became ready")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !strings.Contains(e.get("/").Body.String(), `class="count">1<`) {
		t.Error("no review count in the header")
	}
	if loc := e.get("/recipes/1").Header().Get("Location"); loc != "/recipes/1/edit" {
		t.Errorf("draft not sent to review: %q", loc)
	}
	edit := e.get("/recipes/1/edit").Body.String()
	if !strings.Contains(edit, "original.pdf") || !strings.Contains(edit, "Save to cookbook") {
		t.Error("review page lacks the PDF or the save button")
	}
	if pdf := e.get("/recipes/1/original.pdf"); pdf.Code != 200 || !strings.HasPrefix(pdf.Body.String(), "%PDF") {
		t.Errorf("original: %d", pdf.Code)
	}
	if strings.Contains(e.get("/recipes").Body.String(), "Shakshuka With Feta</h2>") {
		t.Error("draft listed before review")
	}
	e.post("/recipes/1", url.Values{"name": {"Shakshuka With Feta"}, "authors": {"Melissa Clark"}})
	if !strings.Contains(e.get("/recipes").Body.String(), "Shakshuka With Feta</h2>") {
		t.Error("saved import not in the cookbook")
	}
}

func multipartPDFs(t *testing.T, files map[string][]byte) (io.Reader, string) {
	var b bytes.Buffer
	mw := multipart.NewWriter(&b)
	for name, data := range files {
		fw, _ := mw.CreateFormFile("pdfs", name)
		fw.Write(data)
	}
	mw.Close()
	return &b, mw.FormDataContentType()
}

func TestDiscardDrafts(t *testing.T) {
	e := newEnv(t, "Sam")
	ctx := t.Context()
	upload := func(name string) {
		body, ctype := multipartPDFs(t, map[string][]byte{name: []byte("%PDF-1.7")})
		req := httptest.NewRequest("POST", "/import", body)
		req.Header.Set("Content-Type", ctype)
		e.do(req)
	}
	// Three uploads that all read as the same recipe. Save the first; the
	// second is then a likely duplicate, and the third is marked failed.
	upload("a.pdf")
	upload("b.pdf")
	upload("c.pdf")
	deadline := time.Now().Add(5 * time.Second)
	for {
		list, _, _ := e.srv.Store.Search(ctx, store.Query{Status: recipe.StatusDraft})
		ready := 0
		for _, r := range list {
			if r.ImportState == recipe.ImportReady {
				ready++
			}
		}
		if ready == 3 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("imports never finished")
		}
		time.Sleep(20 * time.Millisecond)
	}
	e.post("/recipes/1", url.Values{"name": {"Shakshuka With Feta"}, "authors": {"Melissa Clark"}})
	e.srv.Store.SetImport(ctx, 3, recipe.ImportFailed, "not a recipe")

	// Save all: draft 2 is a duplicate of the saved recipe, so it's held.
	e.post("/review/save-all", nil)
	page := e.get("/review").Body.String()
	for _, want := range []string{"Duplicate?", "Discard 1 duplicate", "Discard 1 failed", "duplicate of “Shakshuka With Feta”"} {
		if !strings.Contains(page, want) {
			t.Errorf("review page missing %q", want)
		}
	}
	if strings.Contains(page, "Save all") {
		t.Error("held duplicate still counted as ready")
	}

	e.post("/review/discard", url.Values{"which": {"duplicates"}})
	e.post("/review/discard", url.Values{"which": {"failed"}})
	if list, _, _ := e.srv.Store.Search(ctx, store.Query{Status: recipe.StatusDraft}); len(list) != 0 {
		t.Errorf("%d drafts left", len(list))
	}
	if trash := e.get("/trash").Body.String(); !strings.Contains(trash, "Restore") {
		t.Error("discarded drafts not in the trash")
	}
	if !strings.Contains(e.get("/recipes").Body.String(), "Shakshuka With Feta</h2>") {
		t.Error("the saved recipe was discarded")
	}
}
