package api

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/Squik1337/RunGo/backend/internal/duel"
)

// finishedRun кладёт в хранилище завершённую пробежку нужной длины и времени.
func (e *testEnv) finishedRun(userID, clientRunID string, distanceM, durationS float64) string {
	e.t.Helper()
	ctx := context.Background()
	run, err := e.store.CreateRun(ctx, Run{
		UserID: userID, ClientRunID: clientRunID, Status: "active",
		StartedAt: startedAt, Source: "app_android",
	})
	if err != nil {
		e.t.Fatalf("создание пробежки: %v", err)
	}
	finishedAt := startedAt.Add(time.Duration(durationS) * time.Second)
	run.Status = "finished"
	run.FinishedAt = &finishedAt
	run.DistanceM = distanceM
	run.DurationS = durationS
	if err := e.store.FinishRun(ctx, run); err != nil {
		e.t.Fatalf("завершение пробежки: %v", err)
	}
	return run.ID
}

func (e *testEnv) createDuel(challenger, opponent string, distanceM int) map[string]any {
	e.t.Helper()
	rec := e.do(http.MethodPost, "/v1/duels", challenger, map[string]any{
		"opponent_username": opponent,
		"distance_m":        distanceM,
	})
	if rec.Code != http.StatusCreated {
		e.t.Fatalf("создание дуэли: код %d, тело %s", rec.Code, rec.Body)
	}
	return decode[map[string]any](e.t, rec)
}

func TestDuelFullFlow(t *testing.T) {
	env := newTestEnv(t)
	challengerID := env.user("challenger")
	opponentID := env.user("opponent")

	created := env.createDuel("challenger", "opponent", 5000)
	if created["status"] != string(duel.StatusPending) || created["challenger_id"] != challengerID {
		t.Fatalf("новая дуэль = %v", created)
	}
	duelID := created["id"].(string)

	accepted := env.do(http.MethodPost, "/v1/duels/"+duelID+"/accept", "opponent", nil)
	if accepted.Code != http.StatusOK {
		t.Fatalf("принятие: код %d, тело %s", accepted.Code, accepted.Body)
	}
	if decode[map[string]any](t, accepted)["status"] != string(duel.StatusAccepted) {
		t.Fatal("статус после принятия должен быть accepted")
	}

	challengerRun := env.finishedRun(challengerID, "c-1", 5010, 1500)
	opponentRun := env.finishedRun(opponentID, "o-1", 5005, 1400)

	first := env.do(http.MethodPost, "/v1/duels/"+duelID+"/runs", "challenger",
		map[string]any{"run_id": challengerRun})
	if first.Code != http.StatusOK {
		t.Fatalf("первый результат: код %d, тело %s", first.Code, first.Body)
	}
	if body := decode[map[string]any](t, first); body["status"] != string(duel.StatusAccepted) {
		t.Fatalf("дуэль закрылась слишком рано: %v", body)
	}

	second := env.do(http.MethodPost, "/v1/duels/"+duelID+"/runs", "opponent",
		map[string]any{"run_id": opponentRun})
	if second.Code != http.StatusOK {
		t.Fatalf("второй результат: код %d, тело %s", second.Code, second.Body)
	}
	finished := decode[map[string]any](t, second)
	if finished["status"] != string(duel.StatusFinished) || finished["winner_id"] != opponentID {
		t.Fatalf("итог дуэли = %v", finished)
	}

	winner, err := env.store.User(context.Background(), opponentID)
	if err != nil {
		t.Fatalf("чтение победителя: %v", err)
	}
	if winner.DuelWins != 1 {
		t.Fatalf("побед у победителя = %d, ожидалась 1", winner.DuelWins)
	}
	loser, err := env.store.User(context.Background(), challengerID)
	if err != nil || loser.DuelWins != 0 {
		t.Fatalf("побед у проигравшего = %d (err=%v)", loser.DuelWins, err)
	}
}

func TestDuelCreationValidation(t *testing.T) {
	env := newTestEnv(t)
	env.user("challenger")
	env.user("opponent")

	cases := []struct {
		name string
		body map[string]any
		code int
	}{
		{"неизвестный соперник", map[string]any{"opponent_username": "ghost", "distance_m": 1000}, http.StatusNotFound},
		{"сам с собой", map[string]any{"opponent_username": "challenger", "distance_m": 1000}, http.StatusUnprocessableEntity},
		{"нестандартная дистанция", map[string]any{"opponent_username": "opponent", "distance_m": 3000}, http.StatusUnprocessableEntity},
	}
	for _, c := range cases {
		if rec := env.do(http.MethodPost, "/v1/duels", "challenger", c.body); rec.Code != c.code {
			t.Fatalf("%s: код %d, ожидался %d (%s)", c.name, rec.Code, c.code, rec.Body)
		}
	}
}

func TestDuelAccessControl(t *testing.T) {
	env := newTestEnv(t)
	env.user("challenger")
	env.user("opponent")
	env.user("stranger")
	duelID := env.createDuel("challenger", "opponent", 1000)["id"].(string)

	if rec := env.do(http.MethodPost, "/v1/duels/"+duelID+"/accept", "stranger", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("посторонний: код %d, ожидался 404", rec.Code)
	}
	// Свой вызов принять нельзя: правило дуэли, а не отсутствие доступа.
	if rec := env.do(http.MethodPost, "/v1/duels/"+duelID+"/accept", "challenger", nil); rec.Code != http.StatusForbidden {
		t.Fatalf("вызывающий: код %d, ожидался 403", rec.Code)
	}
	if rec := env.do(http.MethodPost, "/v1/duels/unknown/accept", "challenger", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("неизвестная дуэль: код %d, ожидался 404", rec.Code)
	}
}

func TestDuelDeclineAndRepeat(t *testing.T) {
	env := newTestEnv(t)
	env.user("challenger")
	env.user("opponent")
	duelID := env.createDuel("challenger", "opponent", 1000)["id"].(string)

	rec := env.do(http.MethodPost, "/v1/duels/"+duelID+"/decline", "opponent", nil)
	if rec.Code != http.StatusOK || decode[map[string]any](t, rec)["status"] != string(duel.StatusDeclined) {
		t.Fatalf("отклонение: код %d, тело %s", rec.Code, rec.Body)
	}
	if rec := env.do(http.MethodPost, "/v1/duels/"+duelID+"/accept", "opponent", nil); rec.Code != http.StatusConflict {
		t.Fatalf("принятие отклонённой: код %d, ожидался 409", rec.Code)
	}
}

func TestDuelRunEligibility(t *testing.T) {
	env := newTestEnv(t)
	challengerID := env.user("challenger")
	env.user("opponent")
	duelID := env.createDuel("challenger", "opponent", 5000)["id"].(string)

	shortRun := env.finishedRun(challengerID, "c-short", 1200, 400)
	if rec := env.do(http.MethodPost, "/v1/duels/"+duelID+"/runs", "challenger",
		map[string]any{"run_id": shortRun}); rec.Code != http.StatusConflict {
		t.Fatalf("до принятия вызова: код %d, ожидался 409", rec.Code)
	}

	if rec := env.do(http.MethodPost, "/v1/duels/"+duelID+"/accept", "opponent", nil); rec.Code != http.StatusOK {
		t.Fatalf("принятие: код %d", rec.Code)
	}
	if rec := env.do(http.MethodPost, "/v1/duels/"+duelID+"/runs", "challenger",
		map[string]any{"run_id": shortRun}); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("короткая пробежка: код %d, ожидался 422", rec.Code)
	}
	if rec := env.do(http.MethodPost, "/v1/duels/"+duelID+"/runs", "challenger",
		map[string]any{"run_id": "unknown"}); rec.Code != http.StatusNotFound {
		t.Fatalf("неизвестная пробежка: код %d, ожидался 404", rec.Code)
	}
	// Чужую пробежку засчитать нельзя.
	foreign := env.finishedRun(env.userID("opponent"), "o-1", 5100, 1500)
	if rec := env.do(http.MethodPost, "/v1/duels/"+duelID+"/runs", "challenger",
		map[string]any{"run_id": foreign}); rec.Code != http.StatusNotFound {
		t.Fatalf("чужая пробежка: код %d, ожидался 404", rec.Code)
	}
}

func TestDuelListFiltersAndExpiry(t *testing.T) {
	env := newTestEnv(t)
	env.user("challenger")
	env.user("opponent")
	fresh := env.createDuel("challenger", "opponent", 1000)["id"].(string)

	// Вызов, созданный больше суток назад, должен закрываться по сроку.
	stale, err := env.store.CreateDuel(context.Background(), duel.Duel{
		ChallengerID: env.userID("challenger"), OpponentID: env.userID("opponent"),
		DistanceM: 1000, Status: duel.StatusPending,
		CreatedAt: env.now.Add(-duel.AcceptTTL - time.Hour),
	})
	if err != nil {
		t.Fatalf("создание просроченной дуэли: %v", err)
	}

	rec := env.do(http.MethodGet, "/v1/duels?status=pending", "challenger", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("список: код %d, тело %s", rec.Code, rec.Body)
	}
	items := decode[struct {
		Items []map[string]any `json:"items"`
	}](t, rec).Items
	if len(items) != 1 || items[0]["id"] != fresh {
		t.Fatalf("в pending должен остаться только свежий вызов: %v", items)
	}

	stored, err := env.store.Duel(context.Background(), stale.ID)
	if err != nil || stored.Status != duel.StatusExpired {
		t.Fatalf("просроченная дуэль = %+v (err=%v)", stored, err)
	}

	all := decode[struct {
		Items []map[string]any `json:"items"`
	}](t, env.do(http.MethodGet, "/v1/duels", "challenger", nil)).Items
	if len(all) != 2 {
		t.Fatalf("без фильтра должно быть 2 дуэли, получено %d", len(all))
	}

	if rec := env.do(http.MethodGet, "/v1/duels?status=странный", "challenger", nil); rec.Code != http.StatusBadRequest {
		t.Fatalf("неизвестный статус: код %d, ожидался 400", rec.Code)
	}
}

func TestDuelExpiredActionsRejected(t *testing.T) {
	env := newTestEnv(t)
	env.user("challenger")
	env.user("opponent")
	stale, err := env.store.CreateDuel(context.Background(), duel.Duel{
		ChallengerID: env.userID("challenger"), OpponentID: env.userID("opponent"),
		DistanceM: 1000, Status: duel.StatusPending,
		CreatedAt: env.now.Add(-duel.AcceptTTL - time.Hour),
	})
	if err != nil {
		t.Fatalf("создание просроченной дуэли: %v", err)
	}

	rec := env.do(http.MethodPost, "/v1/duels/"+stale.ID+"/accept", "opponent", nil)
	if rec.Code != http.StatusConflict {
		t.Fatalf("код %d, ожидался 409 (%s)", rec.Code, rec.Body)
	}
	if got := decode[map[string]any](t, rec)["code"]; got != "duel_expired" {
		t.Fatalf("код ошибки = %v", got)
	}
	stored, err := env.store.Duel(context.Background(), stale.ID)
	if err != nil || stored.Status != duel.StatusExpired {
		t.Fatalf("статус = %+v (err=%v)", stored, err)
	}
}
