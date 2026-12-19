// Godoo server — Odoo-shaped startup:
//
//	go run ./cmd/server -c console.conf -d godoo_backend
//
// The -d database is created at boot if missing (Odoo init process),
// then the HTTP server listens on http_port (default 8070).
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"godoo/addons/base"
	"godoo/addons/simple_task"
	"godoo/addons/web"
	"godoo/internal/assets"
	"godoo/internal/config"
	"godoo/internal/orm"
	"godoo/internal/session"
	"godoo/internal/store"
	"godoo/internal/webroutes"
)

func logLevel(s string) slog.Level {
	switch s {
	case "debug":
		return slog.LevelDebug
	case "warn", "warning":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	default:
		return slog.LevelInfo
	}
}

func run() error {
	cfg, err := config.Load(os.Args[1:])
	if err != nil {
		fmt.Fprintln(os.Stderr, "godoo:", err)
		fmt.Fprintln(os.Stderr, "usage: godoo -c console.conf -d <dbname> [-p http_port]")
		os.Exit(2)
	}
	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: logLevel(cfg.LogLevel)}))
	slog.SetDefault(logger)
	for _, w := range cfg.Warnings {
		slog.Warn(w)
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	// Mirror Odoo init: ensure the -d database exists, then init schema.
	if err := store.EnsureDatabase(ctx, cfg); err != nil {
		return err
	}
	pool, err := store.InitSchema(ctx, cfg)
	if err != nil {
		return err
	}
	defer pool.Close()

	reg, err := orm.Load(map[string]*orm.Module{
		"base":        base.Module(),
		"simple_task": simpletask.Module(),
	}, []string{"base", "simple_task"})
	if err != nil {
		return fmt.Errorf("load registry: %w", err)
	}
	pgStore := store.NewPGStore(pool)
	newEnv := func() *orm.Env { return orm.NewEnvWithStore(reg, pgStore) }
	if err := webroutes.SeedAdmin(newEnv()); err != nil {
		return err
	}
	if err := webroutes.SeedMetadata(newEnv(), reg.Loaded); err != nil {
		return err
	}
	if err := simpletask.Seed(newEnv()); err != nil {
		return err
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"status":   "ok",
			"database": cfg.DBName,
			"port":     cfg.HTTPPort,
		})
	})

	webSrv, err := webroutes.New(cfg, reg, session.New(session.DefaultTTL), newEnv)
	if err != nil {
		return err
	}
	webStaticFS, err := fs.Sub(web.Static, "static")
	if err != nil {
		return err
	}
	baseStaticFS, err := fs.Sub(base.Static, "static")
	if err != nil {
		return err
	}
	realWebDir, realBaseDir := assets.DefaultRealDirs()
	assetProvider, err := assets.NewProviderWithDirs(webStaticFS, baseStaticFS, realWebDir, realBaseDir)
	if err != nil {
		return err
	}
	webSrv.Assets = assetProvider
	for _, bundle := range []struct{ name, kind string }{
		{"web.assets_web", "js"}, {"web.assets_web", "css"},
		{"web.assets_web_print", "css"}, {"web.assets_backend", "js"},
	} {
		start := time.Now()
		var size int
		if bundle.kind == "js" {
			content, err := assetProvider.BundleJS(bundle.name)
			if err != nil {
				return fmt.Errorf("generate bundle %s.js: %w", bundle.name, err)
			}
			size = len(content)
		} else {
			content, err := assetProvider.BundleCSS(bundle.name)
			if err != nil {
				return fmt.Errorf("generate bundle %s.css: %w", bundle.name, err)
			}
			size = len(content)
		}
		slog.Info("asset bundle generated", "bundle", bundle.name+"."+bundle.kind, "bytes", size, "duration", time.Since(start).String())
	}
	webSrv.BeginTx = func() (*orm.Env, func() error, func() error, error) {
		txStore, commit, rollback, err := pgStore.BeginTx(context.Background())
		if err != nil {
			return nil, nil, nil, err
		}
		return orm.NewEnvWithStore(reg, txStore), commit, rollback, nil
	}
	webSrv.Register(mux)

	srv := &http.Server{
		Addr:    fmt.Sprintf(":%d", cfg.HTTPPort),
		Handler: mux,
	}
	errCh := make(chan error, 1)
	go func() {
		slog.Info("godoo listening", "addr", srv.Addr, "db", cfg.DBName, "config", cfg.ConfigPath)
		errCh <- srv.ListenAndServe()
	}()

	select {
	case <-ctx.Done():
		slog.Info("shutting down")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return srv.Shutdown(shutdownCtx)
	case err := <-errCh:
		if err == http.ErrServerClosed {
			return nil
		}
		return err
	}
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "godoo:", err)
		os.Exit(1)
	}
}
