// Package config читает конфигурацию сервиса из переменных окружения.
package config

import (
	"os"
	"strconv"
	"time"
)

// Config — настройки API-сервиса.
type Config struct {
	Addr              string
	DatabaseURL       string
	RedisURL          string
	JWTSecret         string
	TelegramBotToken  string
	FreeDailyCaptures int
	ShutdownTimeout   time.Duration
}

// Load собирает конфигурацию из окружения, подставляя значения по умолчанию,
// пригодные для локального запуска.
func Load() Config {
	return Config{
		Addr:              env("RUNGO_ADDR", ":8080"),
		DatabaseURL:       env("RUNGO_DATABASE_URL", "postgres://rungo:rungo@localhost:5432/rungo?sslmode=disable"),
		RedisURL:          env("RUNGO_REDIS_URL", "redis://localhost:6379/0"),
		JWTSecret:         env("RUNGO_JWT_SECRET", ""),
		TelegramBotToken:  env("RUNGO_TELEGRAM_BOT_TOKEN", ""),
		FreeDailyCaptures: envInt("RUNGO_FREE_DAILY_CAPTURES", 5),
		ShutdownTimeout:   time.Duration(envInt("RUNGO_SHUTDOWN_TIMEOUT_S", 10)) * time.Second,
	}
}

func env(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func envInt(key string, fallback int) int {
	if v, err := strconv.Atoi(os.Getenv(key)); err == nil {
		return v
	}
	return fallback
}
