package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"community-tool-api/internal"
)

const (
	addr        = ":8101"
	dbPath      = "/data/community.db"
	dbPathLocal = "community.db"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	slog.SetDefault(logger)

	// Use a mounted volume path when present (container), else a local file.
	path := dbPathLocal
	if _, err := os.Stat("/data"); err == nil {
		path = dbPath
	}
	if env := os.Getenv("DB_PATH"); env != "" {
		path = env
	}
	logger.Info("opening database", "path", path)

	db, err := internal.OpenDB(path)
	if err != nil {
		logger.Error("failed to open database", "error", err)
		os.Exit(1)
	}
	defer db.Close()

	svc := internal.NewService(db, logger)
	handler := internal.NewHandler(svc)
	router := internal.NewRouter(handler)
	stack := internal.Logging(logger)(internal.Recover(logger)(router))

	srv := &http.Server{
		Addr:         addr,
		Handler:      stack,
		ReadTimeout:  15 * time.Second,
		WriteTimeout: 15 * time.Second,
		IdleTimeout:  60 * time.Second,
	}

	// Graceful shutdown on SIGINT/SIGTERM.
	go func() {
		logger.Info("server listening", "addr", addr, "port", 8101)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Error("server error", "error", err)
			os.Exit(1)
		}
	}()

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	<-stop
	logger.Info("shutting down")

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(ctx); err != nil {
		logger.Error("shutdown error", "error", err)
	}
	logger.Info("server stopped")
}
