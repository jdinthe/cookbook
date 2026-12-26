// Package auth signs people in with OpenID Connect (Pocket ID) and keeps
// them signed in with a signed cookie.
package auth

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"
)

// User is whoever is signed in.
type User struct {
	Name  string `json:"n"`
	Email string `json:"e,omitempty"`
	// API is set for requests made with an API token: read-only.
	API bool `json:"-"`
}

// Config sets up Auth.
type Config struct {
	BaseURL      string // public address, for the callback URL and secure cookies
	Issuer       string // OIDC issuer, e.g. https://id.jld.sh
	ClientID     string
	ClientSecret string
	Group        string   // if set, the ID token's groups claim must include it
	DevUser      string   // if set, skip OIDC: everyone is this user (local development)
	APITokens    []string // read-only bearer tokens
	Key          []byte   // signs cookies; at least 32 bytes
}

// Auth handles sign-in and checks requests.
type Auth struct {
	cfg    Config
	secure bool

	mu       sync.Mutex
	provider *oidc.Provider
	verifier *oidc.IDTokenVerifier
	oauth    *oauth2.Config
}

const (
	sessionCookie = "cookbook_session"
	loginCookie   = "cookbook_login"
	sessionTTL    = 60 * 24 * time.Hour
)

// New checks the configuration. OIDC discovery happens on the first sign-in,
// so the cookbook starts even when the identity provider is down.
func New(cfg Config) (*Auth, error) {
	if len(cfg.Key) < 32 {
		return nil, errors.New("auth: key must be at least 32 bytes")
	}
	if cfg.DevUser == "" && (cfg.Issuer == "" || cfg.ClientID == "" || cfg.ClientSecret == "") {
		return nil, errors.New("set COOKBOOK_OIDC_ISSUER, COOKBOOK_OIDC_CLIENT_ID and COOKBOOK_OIDC_CLIENT_SECRET (or COOKBOOK_DEV_USER for local development)")
	}
	return &Auth{cfg: cfg, secure: strings.HasPrefix(cfg.BaseURL, "https://")}, nil
}

// Dev reports whether sign-in is bypassed.
func (a *Auth) Dev() bool { return a.cfg.DevUser != "" }

func (a *Auth) setup(ctx context.Context) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.provider != nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	p, err := oidc.NewProvider(ctx, strings.TrimRight(a.cfg.Issuer, "/"))
	if err != nil {
		return fmt.Errorf("reaching the sign-in provider: %w", err)
	}
	scopes := []string{oidc.ScopeOpenID, "profile", "email"}
	if a.cfg.Group != "" {
		scopes = append(scopes, "groups")
	}
	a.provider = p
	a.verifier = p.Verifier(&oidc.Config{ClientID: a.cfg.ClientID})
	a.oauth = &oauth2.Config{
		ClientID:     a.cfg.ClientID,
		ClientSecret: a.cfg.ClientSecret,
		Endpoint:     p.Endpoint(),
		RedirectURL:  strings.TrimRight(a.cfg.BaseURL, "/") + "/auth/callback",
		Scopes:       scopes,
	}
	return nil
}

// UserFrom returns the signed-in user, or nil.
func (a *Auth) UserFrom(r *http.Request) *User {
	if a.cfg.DevUser != "" {
		return &User{Name: a.cfg.DevUser}
	}
	if h := r.Header.Get("Authorization"); strings.HasPrefix(h, "Bearer ") {
		tok := []byte(strings.TrimPrefix(h, "Bearer "))
		for _, t := range a.cfg.APITokens {
			if t != "" && subtle.ConstantTimeCompare(tok, []byte(t)) == 1 {
				return &User{Name: "api", API: true}
			}
		}
		return nil
	}
	c, err := r.Cookie(sessionCookie)
	if err != nil {
		return nil
	}
	var s struct {
		User
		Exp int64 `json:"x"`
	}
	if !a.open(c.Value, &s) || time.Now().Unix() > s.Exp {
		return nil
	}
	u := s.User
	return &u
}

// Login starts sign-in and sends the browser to the identity provider.
func (a *Auth) Login(w http.ResponseWriter, r *http.Request) {
	if a.Dev() {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	if err := a.setup(r.Context()); err != nil {
		slog.Error("sign-in", "err", err)
		http.Error(w, "Sign-in is unavailable right now: the sign-in provider can't be reached. Try again in a minute.", http.StatusBadGateway)
		return
	}
	st := loginState{
		State:    random(),
		Nonce:    random(),
		Verifier: oauth2.GenerateVerifier(),
		Next:     safeNext(r.URL.Query().Get("next")),
		Exp:      time.Now().Add(10 * time.Minute).Unix(),
	}
	http.SetCookie(w, &http.Cookie{
		Name: loginCookie, Value: a.seal(st), Path: "/auth/", MaxAge: 600,
		HttpOnly: true, Secure: a.secure, SameSite: http.SameSiteLaxMode,
	})
	http.Redirect(w, r, a.oauth.AuthCodeURL(st.State, oidc.Nonce(st.Nonce), oauth2.S256ChallengeOption(st.Verifier)), http.StatusFound)
}

type loginState struct {
	State    string `json:"s"`
	Nonce    string `json:"n"`
	Verifier string `json:"v"`
	Next     string `json:"next"`
	Exp      int64  `json:"x"`
}

// Callback finishes sign-in.
func (a *Auth) Callback(w http.ResponseWriter, r *http.Request) {
	fail := func(msg string, err error) {
		slog.Warn("sign-in failed", "reason", msg, "err", err)
		http.Error(w, "Sign-in failed: "+msg+". Go back and try again.", http.StatusBadRequest)
	}
	if err := a.setup(r.Context()); err != nil {
		fail("the sign-in provider can't be reached", err)
		return
	}
	c, err := r.Cookie(loginCookie)
	var st loginState
	if err != nil || !a.open(c.Value, &st) || time.Now().Unix() > st.Exp {
		fail("the sign-in took too long or was started in another browser", err)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: loginCookie, Path: "/auth/", MaxAge: -1})
	q := r.URL.Query()
	if e := q.Get("error"); e != "" {
		fail("the sign-in provider said "+e, errors.New(q.Get("error_description")))
		return
	}
	if subtle.ConstantTimeCompare([]byte(q.Get("state")), []byte(st.State)) != 1 {
		fail("state mismatch", nil)
		return
	}
	tok, err := a.oauth.Exchange(r.Context(), q.Get("code"), oauth2.VerifierOption(st.Verifier))
	if err != nil {
		fail("exchanging the code", err)
		return
	}
	raw, ok := tok.Extra("id_token").(string)
	if !ok {
		fail("no ID token", nil)
		return
	}
	idt, err := a.verifier.Verify(r.Context(), raw)
	if err != nil {
		fail("invalid ID token", err)
		return
	}
	if idt.Nonce != st.Nonce {
		fail("nonce mismatch", nil)
		return
	}
	var claims struct {
		Name     string   `json:"name"`
		Given    string   `json:"given_name"`
		Username string   `json:"preferred_username"`
		Email    string   `json:"email"`
		Groups   []string `json:"groups"`
	}
	if err := idt.Claims(&claims); err != nil {
		fail("reading the ID token", err)
		return
	}
	if a.cfg.Group != "" && !slices.Contains(claims.Groups, a.cfg.Group) {
		slog.Warn("sign-in refused: not in group", "user", claims.Email, "group", a.cfg.Group)
		http.Error(w, "Your account isn't allowed into the cookbook.", http.StatusForbidden)
		return
	}
	u := User{Name: firstOf(claims.Given, claims.Name, claims.Username, claims.Email), Email: claims.Email}
	a.setSession(w, u)
	slog.Info("signed in", "user", u.Name)
	http.Redirect(w, r, st.Next, http.StatusSeeOther)
}

func (a *Auth) setSession(w http.ResponseWriter, u User) {
	s := struct {
		User
		Exp int64 `json:"x"`
	}{u, time.Now().Add(sessionTTL).Unix()}
	http.SetCookie(w, &http.Cookie{
		Name: sessionCookie, Value: a.seal(s), Path: "/", MaxAge: int(sessionTTL.Seconds()),
		HttpOnly: true, Secure: a.secure, SameSite: http.SameSiteLaxMode,
	})
}

// Logout clears the session.
func (a *Auth) Logout(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Path: "/", MaxAge: -1, HttpOnly: true, Secure: a.secure})
}

func (a *Auth) seal(v any) string {
	b, _ := json.Marshal(v)
	p := base64.RawURLEncoding.EncodeToString(b)
	return p + "." + a.sign(p)
}

func (a *Auth) open(s string, v any) bool {
	p, sig, ok := strings.Cut(s, ".")
	if !ok || !hmac.Equal([]byte(sig), []byte(a.sign(p))) {
		return false
	}
	b, err := base64.RawURLEncoding.DecodeString(p)
	return err == nil && json.Unmarshal(b, v) == nil
}

func (a *Auth) sign(p string) string {
	m := hmac.New(sha256.New, a.cfg.Key)
	m.Write([]byte(p))
	return base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}

func random() string {
	b := make([]byte, 24)
	rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

// safeNext keeps redirects after sign-in on this site.
func safeNext(next string) string {
	u, err := url.Parse(next)
	if next == "" || err != nil || u.IsAbs() || u.Host != "" || !strings.HasPrefix(next, "/") || strings.HasPrefix(next, "//") || strings.Contains(next, `\`) {
		return "/"
	}
	return next
}

func firstOf(s ...string) string {
	for _, v := range s {
		if v = strings.TrimSpace(v); v != "" {
			return v
		}
	}
	return "someone"
}
