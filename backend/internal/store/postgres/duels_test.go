package postgres

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Squik1337/RunGo/backend/internal/api"
	"github.com/Squik1337/RunGo/backend/internal/duel"
)

func TestDuelLifecycle(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	challenger := createUser(t, store, "challenger")
	opponent := createUser(t, store, "opponent")

	created, err := store.CreateDuel(ctx, duel.Duel{
		ChallengerID: challenger.ID, OpponentID: opponent.ID,
		DistanceM: duel.Distance5K, Status: duel.StatusPending, CreatedAt: now,
	})
	if err != nil {
		t.Fatalf("создание дуэли: %v", err)
	}
	if created.ID == "" || created.Status != duel.StatusPending || created.WinnerID != "" {
		t.Fatalf("дуэль = %+v", created)
	}

	// Дистанции вне правил отсекаются ограничением схемы.
	if _, err := store.CreateDuel(ctx, duel.Duel{
		ChallengerID: challenger.ID, OpponentID: opponent.ID,
		DistanceM: 3000, Status: duel.StatusPending, CreatedAt: now,
	}); err == nil {
		t.Fatal("дистанция 3000 м должна отклоняться базой")
	}

	runFor := func(user api.User, clientRunID string, durationS float64) string {
		t.Helper()
		run, err := store.CreateRun(ctx, api.Run{
			UserID: user.ID, ClientRunID: clientRunID, Status: "active",
			StartedAt: now, Source: "app_android",
		})
		if err != nil {
			t.Fatalf("создание пробежки: %v", err)
		}
		finishedAt := now.Add(time.Duration(durationS) * time.Second)
		run.Status = "finished"
		run.FinishedAt = &finishedAt
		run.DistanceM = 5050
		run.DurationS = durationS
		if err := store.FinishRun(ctx, run); err != nil {
			t.Fatalf("завершение пробежки: %v", err)
		}
		return run.ID
	}

	finishedAt := now.Add(time.Hour)
	created.Status = duel.StatusFinished
	created.WinnerID = opponent.ID
	created.RunChallengerID = runFor(challenger, "33333333-3333-3333-3333-333333333333", 1500)
	created.RunOpponentID = runFor(opponent, "44444444-4444-4444-4444-444444444444", 1400)
	created.FinishedAt = &finishedAt
	if err := store.UpdateDuel(ctx, created); err != nil {
		t.Fatalf("обновление дуэли: %v", err)
	}

	stored, err := store.Duel(ctx, created.ID)
	if err != nil {
		t.Fatalf("чтение дуэли: %v", err)
	}
	if stored.Status != duel.StatusFinished || stored.WinnerID != opponent.ID ||
		stored.RunOpponentID != created.RunOpponentID || stored.FinishedAt == nil {
		t.Fatalf("сохранённая дуэль = %+v", stored)
	}

	if err := store.AddDuelWin(ctx, opponent.ID); err != nil {
		t.Fatalf("учёт победы: %v", err)
	}
	winner, err := store.User(ctx, opponent.ID)
	if err != nil || winner.DuelWins != 1 {
		t.Fatalf("побед = %d (err=%v)", winner.DuelWins, err)
	}

	missing := "00000000-0000-0000-0000-000000000000"
	if _, err := store.Duel(ctx, missing); !errors.Is(err, api.ErrNotFound) {
		t.Fatalf("неизвестная дуэль: err = %v", err)
	}
	if err := store.UpdateDuel(ctx, duel.Duel{ID: missing, Status: duel.StatusExpired}); !errors.Is(err, api.ErrNotFound) {
		t.Fatalf("обновление неизвестной дуэли: err = %v", err)
	}
	if err := store.AddDuelWin(ctx, missing); !errors.Is(err, api.ErrNotFound) {
		t.Fatalf("победа неизвестному: err = %v", err)
	}
}

func TestDuelsForUserFilters(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	challenger := createUser(t, store, "challenger")
	opponent := createUser(t, store, "opponent")
	bystander := createUser(t, store, "bystander")

	older, err := store.CreateDuel(ctx, duel.Duel{
		ChallengerID: challenger.ID, OpponentID: opponent.ID,
		DistanceM: duel.Distance1K, Status: duel.StatusPending, CreatedAt: now.Add(-time.Hour),
	})
	if err != nil {
		t.Fatalf("создание дуэли: %v", err)
	}
	newer, err := store.CreateDuel(ctx, duel.Duel{
		ChallengerID: opponent.ID, OpponentID: challenger.ID,
		DistanceM: duel.Distance5K, Status: duel.StatusAccepted, CreatedAt: now,
	})
	if err != nil {
		t.Fatalf("создание дуэли: %v", err)
	}

	all, err := store.DuelsForUser(ctx, challenger.ID, "")
	if err != nil {
		t.Fatalf("выборка дуэлей: %v", err)
	}
	if len(all) != 2 || all[0].ID != newer.ID || all[1].ID != older.ID {
		t.Fatalf("порядок дуэлей неверен: %+v", all)
	}

	pending, err := store.DuelsForUser(ctx, challenger.ID, duel.StatusPending)
	if err != nil || len(pending) != 1 || pending[0].ID != older.ID {
		t.Fatalf("фильтр по статусу: %+v (err=%v)", pending, err)
	}

	none, err := store.DuelsForUser(ctx, bystander.ID, "")
	if err != nil || len(none) != 0 {
		t.Fatalf("посторонний не участвует в дуэлях: %+v (err=%v)", none, err)
	}
}

func TestUserByUsername(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	user := createUser(t, store, "runner")

	found, err := store.UserByUsername(ctx, "runner")
	if err != nil || found.ID != user.ID {
		t.Fatalf("поиск по имени: %+v (err=%v)", found, err)
	}
	if _, err := store.UserByUsername(ctx, "ghost"); !errors.Is(err, api.ErrNotFound) {
		t.Fatalf("неизвестное имя: err = %v", err)
	}
}
