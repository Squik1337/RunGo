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
	"github.com/Squik1337/RunGo/backend/internal/auth"
	"github.com/Squik1337/RunGo/backend/internal/platform/config"
	"github.com/Squik1337/RunGo/backend/internal/store/postgres"
	"github.com/Squik1337/RunGo/backend/internal/territory"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	slog.SetDefault(logger)

	if err := run(logger); err != nil {
		logger.Error("сервис остановлен с ошибкой", "err", err)
		os.Exit(1)
	}
}

func run(logger *slog.Logger) error {
	cfg := config.Load()

	if cfg.EphemeralJWTSecret {
		logger.Warn("RUNGO_JWT_SECRET не задан: сгенерирован временный секрет, токены не переживут перезапуск")
	}

	issuer, err := auth.NewIssuer(cfg.JWTSecret, nil)
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	store, closeStore, err := openStore(ctx, cfg, logger)
	if err != nil {
		return err
	}
	defer closeStore()

	server := api.NewServer(api.Options{
		Store:             store,
		Issuer:            issuer,
		TelegramBotToken:  cfg.TelegramBotToken,
		Rules:             territory.DefaultRules(),
		FreeDailyCaptures: cfg.FreeDailyCaptures,
	})

	srv := &http.Server{
		Addr:              cfg.Addr,
		Handler:           server.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		logger.Info("api запущен", "addr", cfg.Addr, "storage", cfg.Storage)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()

	select {
	case err := <-errCh:
		return err
	case <-ctx.Done():
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), cfg.ShutdownTimeout)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		return err
	}
	logger.Info("api остановлен")
	return nil
}

// openStore выбирает хранилище: PostgreSQL/PostGIS по умолчанию и хранилище в
// памяти для локальных прогонов без базы (RUNGO_STORAGE=memory).
func openStore(ctx context.Context, cfg config.Config, logger *slog.Logger) (api.Store, func(), error) {
	if cfg.Storage == config.StorageMemory {
		logger.Warn("используется хранилище в памяти, данные не сохраняются")
		return api.NewMemoryStore(), func() {}, nil
	}
	store, err := postgres.New(ctx, cfg.DatabaseURL)
	if err != nil {
		return nil, nil, err
	}
	return store, store.Close, nil
}
