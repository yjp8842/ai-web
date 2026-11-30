// Command bff is the AI-MCMP portal backend (AI-Web). In api mode (default)
// it calls AI-API, the open API Facade, and runs the deployment steps
// through it; in mock mode it runs alone on saved integration-VM responses.
package main

import (
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"maps"
	"net/http"
	"os"
	"os/signal"
	"slices"
	"syscall"
	"time"

	"ai-web/internal/aiapi"
	"ai-web/internal/api"
	"ai-web/internal/config"
	"ai-web/internal/fixtures"
	"ai-web/internal/liveexec"
	"ai-web/internal/mock"
	"ai-web/internal/mockexec"
	"ai-web/internal/portal"
)

func main() {
	log := slog.New(slog.NewTextHandler(os.Stdout, nil))
	envFile := os.Getenv("BFF_ENV_FILE")
	if envFile == "" {
		envFile = ".env"
	}
	keys, err := config.LoadDotEnv(envFile)
	if err != nil {
		log.Error("env file", "path", envFile, "err", err)
		os.Exit(2)
	}
	if len(keys) > 0 {
		log.Info("env file loaded", "path", envFile, "keys", keys) // names only, never values
	}
	cfg, err := config.Load()
	if err != nil {
		log.Error("config", "err", err)
		os.Exit(2)
	}
	fit := portal.FitRule{VLLMMarginGiB: cfg.VLLMMarginGiB, OllamaMarginGiB: cfg.OllamaMarginGiB}

	var p *portal.Portal
	switch cfg.Mode {
	case config.ModeMock:
		var dir fs.FS = fixtures.FS()
		if cfg.FixturesDir != "" {
			dir = os.DirFS(cfg.FixturesDir)
		}
		w, err := mock.Load(dir, cfg.Namespace)
		if err != nil {
			log.Error("load fixtures", "dir", cfg.FixturesDir, "err", err)
			os.Exit(2)
		}
		p = portal.New(w.TB(), w.AI(), cfg.Namespace, fit, &mockexec.Executor{W: w, Speed: cfg.MockSpeed}, string(cfg.Mode))
	case config.ModeAPI:
		// AI-API holds the framework credentials and decides whether writes
		// go through (AIAPI_MODE); the BFF runs the deployment steps.
		c := aiapi.NewClient(cfg.AIAPIURL, cfg.UpstreamTimeout)
		images, err := liveexec.LoadImages(cfg.ImagesFile)
		if err != nil {
			log.Error("images file", "path", cfg.ImagesFile, "err", err)
			os.Exit(2)
		}
		fallbacks, err := liveexec.LoadFallbacks(cfg.FallbacksFile)
		if err != nil {
			log.Error("fallbacks file", "path", cfg.FallbacksFile, "err", err)
			os.Exit(2)
		}
		exec := &liveexec.Executor{TB: c, AI: c, NS: cfg.Namespace, InfraID: cfg.InfraID, RootDiskGiB: cfg.RootDiskGiB,
			Images: liveexec.WithFallbackImages(images, fallbacks), Fallbacks: fallbacks}
		p = portal.New(c, c, cfg.Namespace, fit, exec, string(cfg.Mode))
		// The list offers the specs with their own image; a fallback shows up
		// once a node of it exists.
		p.SpecIDs = slices.Sorted(maps.Keys(images))
		p.Fallbacks = fallbacks
		log.Info("using AI-API", "url", cfg.AIAPIURL, "infra", cfg.InfraID, "images", len(images), "fallbacks", len(fallbacks))
	}

	apiSrv := &api.Server{P: p, Log: log}
	if cfg.WebDir != "" {
		if _, err := os.Stat(cfg.WebDir + "/index.html"); err != nil {
			log.Error("web dir has no index.html", "dir", cfg.WebDir, "err", err)
			os.Exit(2)
		}
		apiSrv.Web = os.DirFS(cfg.WebDir)
		log.Info("serving the portal screens", "dir", cfg.WebDir)
	}
	srv := &http.Server{Addr: cfg.Addr, Handler: apiSrv.Handler(), ReadHeaderTimeout: 10 * time.Second}
	go func() {
		log.Info("listening", "addr", cfg.Addr, "mode", cfg.Mode, "namespace", cfg.Namespace)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Error("serve", "err", err)
			os.Exit(1)
		}
	}()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	<-ctx.Done()
	shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = srv.Shutdown(shutdown)
}
