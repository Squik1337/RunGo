// Команда api запускает HTTP-сервис RunGo.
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

	"github.com/Squik1337/RunGo/backend/internal/api"
	"github.com/Squik1337/RunGo/backend/internal/platform/config"
	"github.com/Squik1337/RunGo/backend/internal/territory"
)

func main() {
	cfg := config.Load()
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	slog.SetDefault(logger)

	// Пока репозиторий PostgreSQL не подключён, сервис работает на хранилище
	// в памяти: контракт Store совпадает, поэтому замена прозрачна.
	server := api.NewServer(api.Options{
		Store:             api.NewMemoryStore(),
		Rules:             territory.DefaultRules(),
		FreeDailyCaptures: cfg.FreeDailyCaptures,
	})

	srv := &http.Server{
		Addr:              cfg.Addr,
		Handler:           server.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	go func() {
		logger.Info("api запущен", "addr", cfg.Addr)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Error("сервер остановлен с ошибкой", "err", err)
			stop()
		}
	}()

	<-ctx.Done()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), cfg.ShutdownTimeout)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		logger.Error("не удалось корректно остановить сервер", "err", err)
		os.Exit(1)
	}
	logger.Info("api остановлен")
}
