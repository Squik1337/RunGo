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
