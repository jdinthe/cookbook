package web

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func TestCatalogView(t *testing.T) {
	e := newEnv(t, "Sam")
	if rec := e.post("/recipes", url.Values{"name": {"Shakshuka"}, "ingredients": {"6 eggs"}}); rec.Code != http.StatusSeeOther {
		t.Fatalf("create: %d %s", rec.Code, rec.Body)
	}

	if html := e.get("/recipes").Body.String(); !strings.Contains(html, `class="grid"`) || strings.Contains(html, `class="rows"`) {
		t.Fatal("cards should be the default")
	}

	// Choosing rows saves a cookie and returns to the page without ?view.
	rec := e.get("/recipes?tag=eggs&view=rows")
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/recipes?tag=eggs" {
		t.Fatalf("choose rows: %d %q", rec.Code, rec.Header().Get("Location"))
	}
	cookies := rec.Result().Cookies()
	if len(cookies) != 1 || cookies[0].Name != "view" || cookies[0].Value != "rows" {
		t.Fatalf("cookie: %v", cookies)
	}

	req, _ := http.NewRequest("GET", "/recipes", nil)
	req.AddCookie(cookies[0])
	html := e.do(req).Body.String()
	if !strings.Contains(html, `class="rows"`) || !strings.Contains(html, `class="row-title">Shakshuka<`) {
		t.Fatalf("rows view not shown:\n%s", html)
	}
	if !strings.Contains(html, `href="/recipes?view=cards"`) {
		t.Fatal("missing the link back to cards")
	}

	if rec := e.get("/recipes?view=bogus"); rec.Result().Cookies()[0].Value != "cards" {
		t.Fatal("unknown views should fall back to cards")
	}
}
