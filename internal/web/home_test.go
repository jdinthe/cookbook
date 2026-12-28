package web

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func TestHome(t *testing.T) {
	e := newEnv(t, "Sam")
	if rec := e.get("/"); rec.Code != 200 || !strings.Contains(rec.Body.String(), "The cookbook is empty") {
		t.Fatalf("empty home: %d", rec.Code)
	}

	for i := 1; i <= 7; i++ {
		rec := e.post("/recipes", url.Values{"name": {fmt.Sprintf("Soup %d", i)}, "ingredients": {"water"}, "tags": {"soup"}})
		if rec.Code != http.StatusSeeOther {
			t.Fatalf("create: %d %s", rec.Code, rec.Body)
		}
	}
	html := e.get("/").Body.String()
	if n := strings.Count(html, `class="row-title"`); n != 5 {
		t.Errorf("recently added: %d recipes, want 5", n)
	}
	if !strings.Contains(html, `class="row-title">Soup 7<`) || strings.Contains(html, `class="row-title">Soup 2<`) {
		t.Error("recently added should be the newest recipes")
	}
	if !strings.Contains(html, `action="/recipes" role="search"`) {
		t.Error("missing the search box")
	}
	if !strings.Contains(html, `href="/recipes?tag=soup"`) {
		t.Error("missing the tag link")
	}
	for range 30 {
		html := e.get("/?not=3").Body.String()
		if !strings.Contains(html, `class="card pick"`) || strings.Contains(html, `class="card-title">Soup 3<`) {
			t.Fatal("Show another should pick a different recipe")
		}
	}
}

func TestOldCatalogLinks(t *testing.T) {
	e := newEnv(t, "Sam")
	for _, q := range []string{"tag=soup", "q=feta&sort=name", "source=nyt-cooking", "deleted=1"} {
		if rec := e.get("/?" + q); rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/recipes?"+q {
			t.Errorf("/?%s: %d %q", q, rec.Code, rec.Header().Get("Location"))
		}
	}
}
