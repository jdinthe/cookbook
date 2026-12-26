// cookbook is a small, self-hosted recipe catalog.
//
// Usage:
//
//	cookbook [serve]        run the web app
//	cookbook backup <file>  write a consistent copy of the database to <file>
//	cookbook seed           add demo recipes (only with COOKBOOK_DEV_USER set)
//	cookbook health         exit 0 if the server on COOKBOOK_LISTEN answers
//	cookbook version
//
// Settings come from the environment (defaults in brackets):
//
//	COOKBOOK_DATA                database, photos and PDFs [/data]
//	COOKBOOK_LISTEN              HTTP address [:8080]
//	COOKBOOK_BASE_URL            public address [http://localhost:8080]
//	COOKBOOK_OIDC_ISSUER         OpenID Connect issuer, e.g. https://id.example.com
//	COOKBOOK_OIDC_CLIENT_ID      OIDC client
//	COOKBOOK_OIDC_CLIENT_SECRET
//	COOKBOOK_OIDC_GROUP          only let in members of this group (optional)
//	COOKBOOK_DEV_USER            skip sign-in, acting as this name (local development only)
//	COOKBOOK_API_TOKENS          comma-separated read-only API tokens (optional)
//	COOKBOOK_SESSION_KEY         cookie signing key (optional: one is generated and kept in the database)
//	ANTHROPIC_API_KEY            Claude API key; turns on PDF import (optional)
//	COOKBOOK_MODEL               Claude model that reads PDFs [claude-sonnet-5-5]
//	COOKBOOK_LOG                 debug, info, warn, error [info]
package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	_ "time/tzdata"

	"github.com/jdinthe/cookbook/internal/auth"
	"github.com/jdinthe/cookbook/internal/importer"
	"github.com/jdinthe/cookbook/internal/store"
	"github.com/jdinthe/cookbook/internal/web"
)

var version = "dev"

func main() {
	cmd := "serve"
	if len(os.Args) > 1 {
		cmd = os.Args[1]
	}
	if err := run(cmd, os.Args[2:]); err != nil {
		fmt.Fprintln(os.Stderr, "cookbook:", err)
		os.Exit(1)
	}
}

func env(k, def string) string {
	if v := strings.TrimSpace(os.Getenv(k)); v != "" {
		return v
	}
	return def
}

func run(cmd string, args []string) error {
	setupLog()
	switch cmd {
	case "version", "-v", "--version":
		fmt.Println(version)
		return nil
	case "help", "-h", "--help":
		fmt.Println("usage: cookbook [serve|backup <file>|seed|health|version]; settings: see https://github.com/jdinthe/cookbook")
		return nil
	case "health":
		return health()
	case "serve", "backup", "seed":
	default:
		return fmt.Errorf("unknown command %q (serve, backup, seed, health, version)", cmd)
	}

	dataDir := env("COOKBOOK_DATA", "/data")
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return err
	}
	st, err := store.Open(filepath.Join(dataDir, "cookbook.db"))
	if err != nil {
		return err
	}
	defer st.Close()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if cmd == "backup" {
		if len(args) != 1 {
			return errors.New("usage: cookbook backup <file>")
		}
		if err := st.Backup(ctx, args[0]); err != nil {
			return fmt.Errorf("backup: %w", err)
		}
		fmt.Println("wrote", args[0])
		return nil
	}

	key, err := sessionKey(ctx, st)
	if err != nil {
		return err
	}
	baseURL := strings.TrimRight(env("COOKBOOK_BASE_URL", "http://localhost:8080"), "/")
	var tokens []string
	for _, t := range strings.Split(os.Getenv("COOKBOOK_API_TOKENS"), ",") {
		if t = strings.TrimSpace(t); t != "" {
			tokens = append(tokens, t)
		}
	}
	a, err := auth.New(auth.Config{
		BaseURL:      baseURL,
		Issuer:       os.Getenv("COOKBOOK_OIDC_ISSUER"),
		ClientID:     os.Getenv("COOKBOOK_OIDC_CLIENT_ID"),
		ClientSecret: os.Getenv("COOKBOOK_OIDC_CLIENT_SECRET"),
		Group:        os.Getenv("COOKBOOK_OIDC_GROUP"),
		DevUser:      os.Getenv("COOKBOOK_DEV_USER"),
		APITokens:    tokens,
		Key:          key,
	})
	if err != nil {
		return err
	}
	var extract importer.Extractor
	if key := os.Getenv("ANTHROPIC_API_KEY"); key != "" {
		extract = importer.NewClaude(key, env("COOKBOOK_MODEL", importer.DefaultModel))
	} else {
		slog.Info("PDF import is off: ANTHROPIC_API_KEY isn't set")
	}
	queue := importer.NewQueue(st, dataDir, extract)
	srv, err := web.New(web.Config{Store: st, Auth: a, Imports: queue, DataDir: dataDir, BaseURL: baseURL, Version: version})
	if err != nil {
		return err
	}

	if cmd == "seed" {
		if !a.Dev() {
			return errors.New("seed only runs with COOKBOOK_DEV_USER set: it adds made-up recipes")
		}
		return seed(ctx, st, srv)
	}

	if a.Dev() {
		slog.Warn("sign-in is OFF: everyone is " + os.Getenv("COOKBOOK_DEV_USER") + " (COOKBOOK_DEV_USER). Never expose this.")
	}
	listen := env("COOKBOOK_LISTEN", ":8080")
	hs := &http.Server{
		Addr:              listen,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       2 * time.Minute,
	}
	go srv.PurgeLoop(ctx)
	go queue.Run(ctx)
	errc := make(chan error, 1)
	go func() { errc <- hs.ListenAndServe() }()
	slog.Info("cookbook running", "version", version, "listen", listen, "url", baseURL, "data", dataDir)
	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	slog.Info("shutting down")
	sctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return hs.Shutdown(sctx)
}

// sessionKey is COOKBOOK_SESSION_KEY, or a random key kept in the database
// so sign-ins survive restarts.
func sessionKey(ctx context.Context, st *store.Store) ([]byte, error) {
	if k := os.Getenv("COOKBOOK_SESSION_KEY"); k != "" {
		if len(k) < 32 {
			return nil, errors.New("COOKBOOK_SESSION_KEY must be at least 32 characters")
		}
		return []byte(k), nil
	}
	v, ok, err := st.Setting(ctx, "session_key")
	if err != nil {
		return nil, err
	}
	if !ok {
		b := make([]byte, 32)
		rand.Read(b)
		v = hex.EncodeToString(b)
		if err := st.SetSetting(ctx, "session_key", v); err != nil {
			return nil, err
		}
	}
	return []byte(v), nil
}

func health() error {
	_, port, err := net.SplitHostPort(env("COOKBOOK_LISTEN", ":8080"))
	if err != nil {
		return err
	}
	c := http.Client{Timeout: 5 * time.Second}
	resp, err := c.Get("http://127.0.0.1:" + port + "/healthz")
	if err != nil {
		return err
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("health: %s", resp.Status)
	}
	return nil
}

func setupLog() {
	var lvl slog.Level
	if err := lvl.UnmarshalText([]byte(env("COOKBOOK_LOG", "info"))); err != nil {
		lvl = slog.LevelInfo
	}
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: lvl})))
}
