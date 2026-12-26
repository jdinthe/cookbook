package web

import (
	"context"
	"encoding/json"
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/jdinthe/cookbook/internal/recipe"
)

func TestListFlow(t *testing.T) {
	e := newEnv(t, "Sam")
	ctx := context.Background()
	add := func(name string, ingredients ...string) int64 {
		c := recipe.Content{Name: name, Authors: []string{"Melissa Clark"}, Ingredients: ingredients}
		c.Normalize()
		id, err := e.srv.Store.Create(ctx, &recipe.Recipe{Content: c, Status: recipe.StatusSaved})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	shak := add("Shakshuka", "3 tablespoons olive oil", "4 garlic cloves, sliced", "6 large eggs")
	soup := add("Lentil Soup", "1 teaspoon olive oil", "2 cloves garlic", "1 cup/200 grams red lentils")

	// Make a list from a recipe's page: it goes straight on.
	rec := e.post("/lists", url.Values{"name": {"Week of the 28th"}, "recipe": {"1"}, "next": {"/recipes/1/shakshuka"}})
	if rec.Code != http.StatusSeeOther || !strings.HasPrefix(rec.Header().Get("Location"), "/recipes/1/shakshuka?flash=") {
		t.Fatalf("create: %d %s", rec.Code, rec.Header().Get("Location"))
	}
	if rec := e.post("/lists", url.Values{"name": {"  "}}); !strings.Contains(rec.Header().Get("Location"), "error=") {
		t.Errorf("a nameless list: %s", rec.Header().Get("Location"))
	}
	e.post("/lists/1/recipes", url.Values{"recipe": {"2"}, "on": {"1"}})

	page := e.get("/recipes/" + itoa(shak)).Body.String()
	if !strings.Contains(page, "✓ On 1 list") || !strings.Contains(page, "Week of the 28th") {
		t.Error("the recipe page doesn't show its list")
	}
	if !strings.Contains(e.get("/").Body.String(), `href="/lists"`) {
		t.Error("no Lists in the nav")
	}

	page = html.UnescapeString(e.get("/lists/1").Body.String())
	for _, want := range []string{"Shopping list", "Olive oil", "3 tbsp + 1 tsp", "Garlic", "6 cloves", "Shakshuka · Lentil Soup", "Produce", "0 of 4 crossed off"} {
		if !strings.Contains(page, want) {
			t.Errorf("list page missing %q", want)
		}
	}

	// Cross off garlic, the way the page does it.
	req := httptest.NewRequest("POST", "/lists/1/check", strings.NewReader("key=garlic&on=1"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("X-Requested-With", "fetch")
	if rec := e.do(req); rec.Code != http.StatusNoContent {
		t.Errorf("check: %d", rec.Code)
	}

	md := e.get("/lists/1/list.md?download=1")
	if cd := md.Header().Get("Content-Disposition"); !strings.Contains(cd, "week-of-the-28th.md") {
		t.Errorf("download name: %q", cd)
	}
	for _, want := range []string{"# Week of the 28th", "- [Shakshuka](http://cookbook.test/recipes/1/shakshuka) by Melissa Clark",
		"## Produce", "- [x] Garlic — 6 cloves (Shakshuka, Lentil Soup)", "- [ ] Olive oil — 3 tbsp + 1 tsp"} {
		if !strings.Contains(md.Body.String(), want) {
			t.Errorf("markdown missing %q:\n%s", want, md.Body)
		}
	}
	txt := e.get("/lists/1/list.txt").Body.String()
	if strings.Contains(txt, "Garlic") || !strings.Contains(txt, "- Red lentils — 1 cup") {
		t.Errorf("text should only have what's left:\n%s", txt)
	}
	var js struct {
		Sections []struct {
			Items []struct {
				Name    string
				Checked bool
			}
		}
	}
	if err := json.Unmarshal(e.get("/lists/1/list.json").Body.Bytes(), &js); err != nil || len(js.Sections) == 0 {
		t.Errorf("json: %v %+v", err, js)
	}
	if e.get("/lists/1/list.exe").Code != http.StatusNotFound {
		t.Error("unknown export format served")
	}

	// Take one off, rename, clear, delete.
	e.post("/lists/1/recipes", url.Values{"recipe": {itoa(soup)}, "on": {"0"}})
	e.post("/lists/1", url.Values{"name": {"Saturday"}})
	e.post("/lists/1/clear", nil)
	page = html.UnescapeString(e.get("/lists/1").Body.String())
	if !strings.Contains(page, "Saturday") || strings.Contains(page, "Lentil Soup") || strings.Contains(page, "checked") {
		t.Errorf("after edits:\n%s", page)
	}
	e.post("/lists/1/delete", nil)
	if e.get("/lists/1").Code != http.StatusNotFound {
		t.Error("deleted list still there")
	}
	if e.get("/recipes/"+itoa(shak)).Code != http.StatusOK {
		t.Error("deleting the list took its recipe")
	}
}

func itoa(id int64) string { return strconv.FormatInt(id, 10) }
