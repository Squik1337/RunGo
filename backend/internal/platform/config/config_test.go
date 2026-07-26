package config

import (
	"testing"
	"time"
)

func TestLoadDefaults(t *testing.T) {
	cfg := Load()
	if cfg.Addr != ":8080" {
		t.Fatalf("Addr = %q, ожидался :8080", cfg.Addr)
	}
	if cfg.FreeDailyCaptures != 5 {
		t.Fatalf("FreeDailyCaptures = %d, ожидалось 5", cfg.FreeDailyCaptures)
	}
	if cfg.ShutdownTimeout != 10*time.Second {
		t.Fatalf("ShutdownTimeout = %v, ожидалось 10s", cfg.ShutdownTimeout)
	}
	if cfg.Storage != StoragePostgres {
		t.Fatalf("Storage = %q, ожидался postgres", cfg.Storage)
	}
	if !cfg.EphemeralJWTSecret || len(cfg.JWTSecret) != 64 {
		t.Fatalf("без RUNGO_JWT_SECRET должен генерироваться временный секрет: %d символов", len(cfg.JWTSecret))
	}
	if other := Load(); other.JWTSecret == cfg.JWTSecret {
		t.Fatal("временные секреты не должны повторяться между запусками")
	}
}

func TestLoadStorageAndSecret(t *testing.T) {
	t.Setenv("RUNGO_STORAGE", "memory")
	t.Setenv("RUNGO_JWT_SECRET", "секрет-из-окружения")

	cfg := Load()
	if cfg.Storage != StorageMemory {
		t.Fatalf("Storage = %q, ожидался memory", cfg.Storage)
	}
	if cfg.EphemeralJWTSecret || cfg.JWTSecret != "секрет-из-окружения" {
		t.Fatalf("секрет должен браться из окружения: %+v", cfg.EphemeralJWTSecret)
	}

	t.Setenv("RUNGO_STORAGE", "неизвестное")
	if got := Load().Storage; got != StoragePostgres {
		t.Fatalf("неизвестное хранилище = %q, ожидался откат к postgres", got)
	}
}

func TestLoadFromEnv(t *testing.T) {
	t.Setenv("RUNGO_ADDR", ":9000")
	t.Setenv("RUNGO_FREE_DAILY_CAPTURES", "42")
	t.Setenv("RUNGO_SHUTDOWN_TIMEOUT_S", "не число")

	cfg := Load()
	if cfg.Addr != ":9000" {
		t.Fatalf("Addr = %q, ожидался :9000", cfg.Addr)
	}
	if cfg.FreeDailyCaptures != 42 {
		t.Fatalf("FreeDailyCaptures = %d, ожидалось 42", cfg.FreeDailyCaptures)
	}
	if cfg.ShutdownTimeout != 10*time.Second {
		t.Fatal("некорректное значение должно откатываться к значению по умолчанию")
	}
}
