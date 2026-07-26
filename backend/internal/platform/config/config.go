// Package config читает конфигурацию сервиса из переменных окружения.
package config

import (
	"crypto/rand"
	"encoding/hex"
	"os"
	"strconv"
	"time"
)

// Storage выбирает реализацию хранилища.
type Storage string

const (
	StoragePostgres Storage = "postgres"
	StorageMemory   Storage = "memory"
)

// Config — настройки API-сервиса.
type Config struct {
	Addr              string
	Storage           Storage
	DatabaseURL       string
	RedisURL          string
	JWTSecret         string
	TelegramBotToken  string
	FreeDailyCaptures int
	ShutdownTimeout   time.Duration
	// EphemeralJWTSecret означает, что секрет сгенерирован на время запуска и
	// выданные токены станут недействительными после перезапуска.
	EphemeralJWTSecret bool
}

// Load собирает конфигурацию из окружения, подставляя значения по умолчанию,
// пригодные для локального запуска.
func Load() Config {
	storage := Storage(env("RUNGO_STORAGE", string(StoragePostgres)))
	if storage != StorageMemory {
		storage = StoragePostgres
	}

	secret := env("RUNGO_JWT_SECRET", "")
	ephemeral := secret == ""
	if ephemeral {
		secret = randomSecret()
	}

	return Config{
		Addr:               env("RUNGO_ADDR", ":8080"),
		Storage:            storage,
		DatabaseURL:        env("RUNGO_DATABASE_URL", "postgres://rungo:rungo@localhost:5432/rungo?sslmode=disable"),
		RedisURL:           env("RUNGO_REDIS_URL", "redis://localhost:6379/0"),
		JWTSecret:          secret,
		TelegramBotToken:   env("RUNGO_TELEGRAM_BOT_TOKEN", ""),
		FreeDailyCaptures:  envInt("RUNGO_FREE_DAILY_CAPTURES", 5),
		ShutdownTimeout:    time.Duration(envInt("RUNGO_SHUTDOWN_TIMEOUT_S", 10)) * time.Second,
		EphemeralJWTSecret: ephemeral,
	}
}

// randomSecret генерирует секрет подписи, если он не задан окружением: сервис
// поднимается для локальной разработки, но не с предсказуемым ключом.
func randomSecret() string {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		panic("не удалось получить случайные байты: " + err.Error())
	}
	return hex.EncodeToString(buf)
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
