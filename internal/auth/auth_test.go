package auth

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func newAuth(t *testing.T) *Auth {
	t.Helper()
	a, err := New(Config{
		BaseURL: "https://cookbook.example", Issuer: "https://id.example", ClientID: "c", ClientSecret: "s",
		APITokens: []string{"tok-123"}, Key: []byte(strings.Repeat("k", 32)),
	})
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func TestSessionRoundTrip(t *testing.T) {
	a := newAuth(t)
	rec := httptest.NewRecorder()
	a.setSession(rec, User{Name: "Sam", Email: "sam@example.com"})
	req := httptest.NewRequest("GET", "/", nil)
	for _, c := range rec.Result().Cookies() {
		req.AddCookie(c)
	}
	u := a.UserFrom(req)
	if u == nil || u.Name != "Sam" || u.API {
		t.Fatalf("user %+v", u)
	}

	// A tampered cookie is refused.
	bad := httptest.NewRequest("GET", "/", nil)
	c := rec.Result().Cookies()[0]
	c.Value = strings.Replace(c.Value, c.Value[:4], "AAAA", 1)
	bad.AddCookie(c)
	if a.UserFrom(bad) != nil {
		t.Error("tampered cookie accepted")
	}
	// A cookie signed with another key is refused.
	other, _ := New(Config{DevUser: "x", Key: []byte(strings.Repeat("z", 32))})
	if other.open(rec.Result().Cookies()[0].Value, &struct{}{}) {
		t.Error("cookie from another key accepted")
	}
}

func TestAPIToken(t *testing.T) {
	a := newAuth(t)
	req := httptest.NewRequest("GET", "/api/recipes", nil)
	req.Header.Set("Authorization", "Bearer tok-123")
	if u := a.UserFrom(req); u == nil || !u.API {
		t.Fatalf("token user %+v", u)
	}
	req.Header.Set("Authorization", "Bearer nope")
	if a.UserFrom(req) != nil {
		t.Error("bad token accepted")
	}
}

func TestSafeNext(t *testing.T) {
	cases := map[string]string{
		"/recipes/3":           "/recipes/3",
		"":                     "/",
		"https://evil.example": "/",
		"//evil.example":       "/",
		`/\evil.example`:       "/",
		"recipes":              "/",
	}
	for in, want := range cases {
		if got := safeNext(in); got != want {
			t.Errorf("safeNext(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestDevUser(t *testing.T) {
	a, err := New(Config{DevUser: "Dev", Key: []byte(strings.Repeat("k", 32))})
	if err != nil {
		t.Fatal(err)
	}
	if u := a.UserFrom(httptest.NewRequest("GET", "/", nil)); u == nil || u.Name != "Dev" {
		t.Errorf("dev user %+v", u)
	}
	rec := httptest.NewRecorder()
	a.Login(rec, httptest.NewRequest("GET", "/login", nil))
	if rec.Code != http.StatusSeeOther {
		t.Errorf("dev login %d", rec.Code)
	}
}
