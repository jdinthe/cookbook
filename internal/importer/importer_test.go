package importer

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2/option"

	"github.com/jdinthe/cookbook/internal/recipe"
	"github.com/jdinthe/cookbook/internal/store"
)

const answer = `{
  "name": "Shakshuka With Feta",
  "authors": ["Melissa Clark"],
  "source": "NYT Cooking",
  "url": "cooking.nytimes.com/recipes/1014721-shakshuka-with-feta",
  "description": "A Tunisian dish of eggs poached in a spicy tomato sauce.",
  "yield": "4 to 6 servings", "prep_time": null, "cook_time": null, "total_time": "35 minutes",
  "ingredients": ["3 tablespoons extra-virgin olive oil", "6 large eggs"],
  "steps": ["Heat the oven to 375 degrees.", "Crack eggs into the pan."],
  "tips": ["You can make the sauce a day ahead."],
  "tags": ["eggs", "Vegetarian"], "category": null, "cuisine": null
}`

func TestParse(t *testing.T) {
	c, err := parse(answer)
	if err != nil {
		t.Fatal(err)
	}
	if c.Name != "Shakshuka With Feta" || !reflect.DeepEqual(c.Authors, []string{"Melissa Clark"}) || c.Source != "NYT Cooking" {
		t.Errorf("content %+v", c)
	}
	if c.URL != "https://cooking.nytimes.com/recipes/1014721-shakshuka-with-feta" {
		t.Errorf("url %q", c.URL)
	}
	if !strings.HasSuffix(c.Description, "Tip: You can make the sauce a day ahead.") {
		t.Errorf("tip not kept: %q", c.Description)
	}
	if !reflect.DeepEqual(c.Tags, []string{"eggs", "vegetarian"}) {
		t.Errorf("tags %q", c.Tags)
	}
	if _, err := parse(`{"name": ""}`); err == nil {
		t.Error("empty recipe accepted")
	}
}

// fakeAPI answers like the Messages API and records the request.
func fakeAPI(t *testing.T, status int, stop, text string, got *map[string]any) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if got != nil {
			json.Unmarshal(body, got)
			(*got)["_beta"] = r.Header.Get("anthropic-beta")
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		if status != 200 {
			w.Write([]byte(`{"type":"error","error":{"type":"invalid_request_error","message":"credit balance is too low"}}`))
			return
		}
		json.NewEncoder(w).Encode(map[string]any{
			"id": "msg_1", "type": "message", "role": "assistant", "model": "claude-sonnet-5-5",
			"content":     []map[string]any{{"type": "text", "text": text}},
			"stop_reason": stop, "stop_details": nil,
			"usage": map[string]any{"input_tokens": 10, "output_tokens": 10},
		})
	}))
}

func TestClaudeRequest(t *testing.T) {
	var req map[string]any
	api := fakeAPI(t, 200, "end_turn", answer, &req)
	defer api.Close()
	c := NewClaude("test-key", "", option.WithBaseURL(api.URL), option.WithMaxRetries(0))
	got, err := c.Extract(context.Background(), []byte("%PDF-1.7 fake"))
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != "Shakshuka With Feta" {
		t.Errorf("name %q", got.Name)
	}
	if req["model"] != DefaultModel || req["fallbacks"] != "default" || !strings.Contains(req["_beta"].(string), "server-side-fallback") {
		t.Errorf("request model/fallbacks: %v %v %v", req["model"], req["fallbacks"], req["_beta"])
	}
	format := req["output_config"].(map[string]any)["format"].(map[string]any)
	if format["type"] != "json_schema" {
		t.Errorf("format %v", format)
	}
	doc := req["messages"].([]any)[0].(map[string]any)["content"].([]any)[0].(map[string]any)
	if doc["type"] != "document" {
		t.Errorf("first block %v", doc["type"])
	}
}

func TestClaudeErrors(t *testing.T) {
	refusal := fakeAPI(t, 200, "refusal", "", nil)
	defer refusal.Close()
	_, err := NewClaude("k", "", option.WithBaseURL(refusal.URL), option.WithMaxRetries(0)).Extract(context.Background(), []byte("%PDF-"))
	if !errors.Is(err, ErrDeclined) {
		t.Errorf("refusal: %v", err)
	}
	broke := fakeAPI(t, 400, "", "", nil)
	defer broke.Close()
	_, err = NewClaude("k", "", option.WithBaseURL(broke.URL), option.WithMaxRetries(0)).Extract(context.Background(), []byte("%PDF-"))
	if err == nil || !strings.Contains(err.Error(), "credit balance is too low") {
		t.Errorf("api error: %v", err)
	}
}

type fakeExtractor struct {
	content recipe.Content
	err     error
}

func (f fakeExtractor) Extract(context.Context, []byte) (recipe.Content, error) {
	return f.content, f.err
}

func TestQueue(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	q := NewQueue(st, dir, fakeExtractor{content: recipe.Content{Name: "Shakshuka", Authors: []string{"Melissa Clark"}}})

	if _, err := q.Add(ctx, "photo.jpg", []byte("\xff\xd8 not a pdf"), "Sam", false); !errors.Is(err, ErrNotPDF) {
		t.Errorf("non-PDF: %v", err)
	}
	id, err := q.Add(ctx, "1014721-shakshuka-with-feta.pdf", []byte("%PDF-1.7"), "Sam", false)
	if err != nil {
		t.Fatal(err)
	}
	r, _ := st.Get(ctx, id)
	if r.Name != "Shakshuka With Feta" || r.ImportState != recipe.ImportQueued || r.Status != recipe.StatusDraft {
		t.Errorf("queued draft %+v", r)
	}
	go q.Run(ctx)
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if r, _ = st.Get(ctx, id); r.ImportState == recipe.ImportReady {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if r.ImportState != recipe.ImportReady || r.Name != "Shakshuka" || r.Byline() != "Melissa Clark" || r.Status != recipe.StatusDraft {
		t.Fatalf("after import %+v", r)
	}
	// Drafts stay out of the catalog until saved.
	if list, _, _ := st.Search(ctx, store.Query{}); len(list) != 0 {
		t.Error("draft listed in the catalog")
	}
}

func TestQueueFailure(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	dir := t.TempDir()
	st, _ := store.Open(filepath.Join(dir, "db"))
	defer st.Close()
	q := NewQueue(st, dir, fakeExtractor{err: errors.New("credit balance is too low")})
	id, _ := q.Add(ctx, "x.pdf", []byte("%PDF-1.7"), "Sam", false)
	q.process(ctx, id)
	r, _ := st.Get(ctx, id)
	if r.ImportState != recipe.ImportFailed || !strings.Contains(r.ImportError, "credit") {
		t.Errorf("failed import %+v", r)
	}
	if err := q.Retry(ctx, id); err != nil {
		t.Fatal(err)
	}
	if r, _ = st.Get(ctx, id); r.ImportState != recipe.ImportQueued {
		t.Errorf("retry state %q", r.ImportState)
	}
}

func TestTitleFromFilename(t *testing.T) {
	cases := map[string]string{
		"1014721-shakshuka-with-feta.pdf": "Shakshuka With Feta",
		"My Recipe.PDF":                   "My Recipe",
		"12345.pdf":                       "Imported recipe",
	}
	for in, want := range cases {
		if got := TitleFromFilename(in); got != want {
			t.Errorf("%q = %q, want %q", in, got, want)
		}
	}
}

func TestAutoSave(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	st, _ := store.Open(filepath.Join(dir, "db"))
	defer st.Close()
	q := NewQueue(st, dir, fakeExtractor{content: recipe.Content{Name: "Shakshuka", Authors: []string{"Melissa Clark"}}})

	first, _ := q.Add(ctx, "a.pdf", []byte("%PDF-1.7"), "Sam", true)
	q.process(ctx, first)
	if r, _ := st.Get(ctx, first); r.Status != recipe.StatusSaved {
		t.Fatalf("trusted import not saved: %+v", r)
	}
	// The same recipe again: it waits for review, saying why.
	second, _ := q.Add(ctx, "b.pdf", []byte("%PDF-1.7"), "Sam", true)
	q.process(ctx, second)
	r, _ := st.Get(ctx, second)
	if r.Status != recipe.StatusDraft || !strings.Contains(r.ImportError, "duplicate of “Shakshuka”") {
		t.Errorf("duplicate saved or unexplained: %s %q", r.Status, r.ImportError)
	}
	// Without the flag, a read import waits.
	q2 := NewQueue(st, dir, fakeExtractor{content: recipe.Content{Name: "Dal"}})
	third, _ := q2.Add(ctx, "c.pdf", []byte("%PDF-1.7"), "Sam", false)
	q2.process(ctx, third)
	if r, _ := st.Get(ctx, third); r.Status != recipe.StatusDraft {
		t.Errorf("untrusted import saved")
	}
	if saved, err := q2.SaveIfUnique(ctx, third); !saved || err != nil {
		t.Errorf("save all: %v %v", saved, err)
	}
}

func TestPhotoFromPDF(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	st, _ := store.Open(filepath.Join(dir, "db"))
	defer st.Close()
	q := NewQueue(st, dir, fakeExtractor{content: recipe.Content{Name: "Shakshuka"}})
	found, findErr := []byte("photo"), error(nil)
	q.findPhoto = func(context.Context, string) ([]byte, error) { return found, findErr }
	q.SavePhoto = func(ctx context.Context, id int64, data []byte) error {
		if string(data) != "photo" {
			t.Errorf("saved %q", data)
		}
		_, err := st.AddPhoto(ctx, id, 3, 2)
		return err
	}
	photos := func(id int64) int {
		r, err := st.Get(ctx, id)
		if err != nil || r.ImportState != recipe.ImportReady {
			t.Fatalf("not imported: %+v %v", r, err)
		}
		return len(r.Photos)
	}

	id, _ := q.Add(ctx, "a.pdf", []byte("%PDF-1.7"), "Sam", false)
	q.process(ctx, id)
	if n := photos(id); n != 1 {
		t.Errorf("%d photos after import", n)
	}
	if added, err := q.PhotoFromPDF(ctx, id); added || err != nil {
		t.Errorf("second photo added: %v %v", added, err)
	}

	// No photo, or a broken one, doesn't stop the import.
	found = nil
	id, _ = q.Add(ctx, "b.pdf", []byte("%PDF-1.7"), "Sam", false)
	q.process(ctx, id)
	findErr = errors.New("broken")
	id2, _ := q.Add(ctx, "c.pdf", []byte("%PDF-1.7"), "Sam", false)
	q.process(ctx, id2)
	if photos(id)+photos(id2) != 0 {
		t.Error("photo from nowhere")
	}
}
