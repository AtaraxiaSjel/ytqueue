package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/ataraxia/ytqueue/internal/api"
	"github.com/ataraxia/ytqueue/internal/config"
	"github.com/ataraxia/ytqueue/internal/service"
	"github.com/ataraxia/ytqueue/internal/store"
	"github.com/ataraxia/ytqueue/web"
)

var version = "dev" // stamped via -X by the release build

func main() {
	cfg, err := config.Load(os.Args[1:], os.Getenv)
	if errors.Is(err, config.ErrVersion) {
		fmt.Printf("ytqueue %s\n", version)
		return
	}
	if errors.Is(err, flag.ErrHelp) {
		return
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "config:", err)
		os.Exit(1)
	}

	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{
		Level: logLevel(cfg.LogLevel),
	})))

	st, err := store.OpenStore(cfg.DBPath)
	if err != nil {
		slog.Error("open store", "err", err)
		os.Exit(1)
	}

	svc := service.NewService(st, service.NewBroker(), cfg.Queues, cfg.RecentLimit, nil)

	shutdownCtx, cancel := context.WithCancel(context.Background())
	srv := &http.Server{
		Addr:              cfg.Addr,
		Handler:           api.NewHandler(cfg, svc, web.Static, shutdownCtx),
		ReadHeaderTimeout: 10 * time.Second,
		// An absolute write deadline would terminate every SSE stream; streams
		// manage their own deadlines and end on client disconnect or shutdown.
		WriteTimeout: 0,
	}
	// Shutdown waits for active handlers, so a live SSE stream only ends if
	// the same shutdown cancels its context.
	srv.RegisterOnShutdown(cancel)

	signalCtx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	slog.Info("starting",
		"addr", cfg.Addr,
		"db", cfg.DBPath,
		"queues", queueIDList(cfg.Queues),
		"version", version)

	errCh := make(chan error, 1)
	go func() {
		errCh <- srv.ListenAndServe()
	}()

	select {
	case <-signalCtx.Done():
	case err := <-errCh:
		slog.Error("listen", "err", err)
		_ = st.Close()
		os.Exit(1)
	}

	ctx, cancelShutdown := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancelShutdown()
	if err := srv.Shutdown(ctx); err != nil {
		slog.Error("shutdown", "err", err)
	}
	_ = srv.Close()
	_ = st.Close()
	slog.Info("stopped")
}

func logLevel(name string) slog.Level {
	switch name {
	case "debug":
		return slog.LevelDebug
	case "warn":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	default:
		return slog.LevelInfo
	}
}

func queueIDList(queues []config.Queue) []string {
	ids := make([]string, len(queues))
	for i, q := range queues {
		ids[i] = q.ID
	}
	return ids
}
