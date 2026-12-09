// Command bridgepath serves the Bridgepath learning-path service.
//
// Usage:
//
//	bridgepath [-addr :8080] [-db bridgepath.db] [-skills skills.json]
//
// The agent uses Claude when credentials are available (ANTHROPIC_API_KEY,
// in the environment or in a local .env file, or a profile saved by
// `ant auth login`). Set BRIDGEPATH_LLM=off to run
// without an LLM; every agent feature then uses the graph-based fallback.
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

	"bridgepath/internal/agent"
	"bridgepath/internal/app"
	"bridgepath/internal/catalog"
	"bridgepath/internal/skillgraph"
	"bridgepath/internal/store"
	"bridgepath/internal/web"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "bridgepath:", err)
		os.Exit(1)
	}
}

func run() error {
	// Read .env before the flags, so its values can set flag defaults too.
	fromDotEnv, err := loadDotEnv(".env")
	if err != nil {
		return fmt.Errorf("read .env: %w", err)
	}

	addr := flag.String("addr", envOr("BRIDGEPATH_ADDR", "127.0.0.1:8080"), "listen address")
	dbPath := flag.String("db", envOr("BRIDGEPATH_DB", "bridgepath.db"), "SQLite database file")
	skillsPath := flag.String("skills", envOr("BRIDGEPATH_SKILLS", "skills.json"), "skill graph file")
	model := flag.String("model", envOr("BRIDGEPATH_MODEL", agent.DefaultModel), "Claude model id")
	timeout := flag.Duration("llm-timeout", envDuration("BRIDGEPATH_LLM_TIMEOUT", 60*time.Second), "deadline for one LLM call")
	flag.Parse()

	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))

	if len(fromDotEnv) > 0 {
		log.Info("loaded .env", "variables", fromDotEnv)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	graph, err := skillgraph.Load(*skillsPath)
	if err != nil {
		return err
	}
	cat, err := catalog.Default(graph)
	if err != nil {
		return err
	}
	st, err := store.Open(ctx, *dbPath)
	if err != nil {
		return err
	}
	defer st.Close()

	var primary agent.Advisor
	if os.Getenv("BRIDGEPATH_LLM") == "off" {
		log.Warn("LLM disabled; the agent will use the graph-based fallback")
	} else {
		primary = agent.NewClaude(*model)
		log.Info("agent ready", "model", *model, "timeout", *timeout)
	}
	faults := agent.NewFaulty(primary)
	svc := app.New(graph, cat, st, agent.NewGuarded(faults, *timeout, log), faults)

	srv, err := web.New(svc, log)
	if err != nil {
		return err
	}
	httpServer := &http.Server{
		Addr:              *addr,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
		// Agent calls run inside requests, so writes may take up to the LLM deadline.
		WriteTimeout: *timeout + 15*time.Second,
		IdleTimeout:  time.Minute,
	}

	errc := make(chan error, 1)
	go func() {
		log.Info("listening", "url", "http://"+*addr, "skills", graph.Len(), "goals", len(cat.Goals))
		errc <- httpServer.ListenAndServe()
	}()

	select {
	case err := <-errc:
		if !errors.Is(err, http.ErrServerClosed) {
			return err
		}
	case <-ctx.Done():
		log.Info("shutting down")
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return httpServer.Shutdown(shutdownCtx)
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func envDuration(key string, def time.Duration) time.Duration {
	if d, err := time.ParseDuration(os.Getenv(key)); err == nil && d > 0 {
		return d
	}
	return def
}
