package api

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/Squik1337/RunGo/backend/internal/duel"
	"github.com/Squik1337/RunGo/backend/internal/platform/httpx"
)

func (s *Server) createDuel(w http.ResponseWriter, r *http.Request, userID string) {
	var req struct {
		OpponentUsername string `json:"opponent_username"`
		DistanceM        int    `json:"distance_m"`
	}
	if !httpx.Decode(w, r, &req) {
		return
	}

	ctx := r.Context()
	opponent, err := s.store.UserByUsername(ctx, req.OpponentUsername)
	if errors.Is(err, ErrNotFound) {
		httpx.Fail(w, http.StatusNotFound, "not_found", "соперник не найден")
		return
	}
	if err != nil {
		httpx.Fail(w, http.StatusInternalServerError, "internal", err.Error())
		return
	}

	created, err := duel.New(userID, opponent.ID, req.DistanceM, s.now())
	if err != nil {
		httpx.Fail(w, http.StatusUnprocessableEntity, "validation_failed", err.Error())
		return
	}
	stored, err := s.store.CreateDuel(ctx, created)
	if err != nil {
		httpx.Fail(w, http.StatusInternalServerError, "internal", err.Error())
		return
	}
	httpx.JSON(w, http.StatusCreated, duelResponse(stored))
}

func (s *Server) listDuels(w http.ResponseWriter, r *http.Request, userID string) {
	status := duel.Status(r.URL.Query().Get("status"))
	switch status {
	case "", duel.StatusPending, duel.StatusAccepted, duel.StatusFinished,
		duel.StatusDeclined, duel.StatusExpired:
	default:
		httpx.Fail(w, http.StatusBadRequest, "validation_failed", "неизвестный статус дуэли")
		return
	}

	ctx := r.Context()
	duels, err := s.store.DuelsForUser(ctx, userID, status)
	if err != nil {
		httpx.Fail(w, http.StatusInternalServerError, "internal", err.Error())
		return
	}

	now := s.now()
	items := make([]map[string]any, 0, len(duels))
	for _, d := range duels {
		if d.Expired(now) {
			expired, err := s.expire(ctx, d, now)
			if err != nil {
				httpx.Fail(w, http.StatusInternalServerError, "internal", err.Error())
				return
			}
			// Просроченные дуэли не попадают в выборку по активному статусу.
			if status != "" && status != duel.StatusExpired {
				continue
			}
			d = expired
		}
		items = append(items, duelResponse(d))
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"items": items})
}

// expire фиксирует истечение срока дуэли в хранилище.
func (s *Server) expire(ctx context.Context, d duel.Duel, now time.Time) (duel.Duel, error) {
	d = duel.Expire(d, now)
	if err := s.store.UpdateDuel(ctx, d); err != nil {
		return duel.Duel{}, err
	}
	return d, nil
}

func (s *Server) acceptDuel(w http.ResponseWriter, r *http.Request, userID string) {
	s.transitionDuel(w, r, userID, duel.Accept)
}

func (s *Server) declineDuel(w http.ResponseWriter, r *http.Request, userID string) {
	s.transitionDuel(w, r, userID, duel.Decline)
}

// transitionDuel применяет переход статуса, доступный участнику дуэли.
func (s *Server) transitionDuel(w http.ResponseWriter, r *http.Request, userID string,
	apply func(duel.Duel, string, time.Time) (duel.Duel, error)) {
	d, ok := s.participantDuel(w, r, userID)
	if !ok {
		return
	}

	updated, err := apply(d, userID, s.now())
	if err != nil {
		failDuel(w, err)
		return
	}
	if err := s.store.UpdateDuel(r.Context(), updated); err != nil {
		httpx.Fail(w, http.StatusInternalServerError, "internal", err.Error())
		return
	}
	httpx.JSON(w, http.StatusOK, duelResponse(updated))
}

func (s *Server) submitDuelRun(w http.ResponseWriter, r *http.Request, userID string) {
	d, ok := s.participantDuel(w, r, userID)
	if !ok {
		return
	}

	var req struct {
		RunID string `json:"run_id"`
	}
	if !httpx.Decode(w, r, &req) {
		return
	}

	ctx := r.Context()
	run, err := s.store.Run(ctx, req.RunID)
	if errors.Is(err, ErrNotFound) || (err == nil && run.UserID != userID) {
		httpx.Fail(w, http.StatusNotFound, "not_found", "пробежка не найдена")
		return
	}
	if err != nil {
		httpx.Fail(w, http.StatusInternalServerError, "internal", err.Error())
		return
	}

	opponentResult, err := s.opponentResult(ctx, d, userID)
	if err != nil {
		httpx.Fail(w, http.StatusInternalServerError, "internal", err.Error())
		return
	}

	updated, err := duel.Submit(d, userID, resultOf(run), opponentResult, s.now())
	if err != nil {
		failDuel(w, err)
		return
	}
	if err := s.store.UpdateDuel(ctx, updated); err != nil {
		httpx.Fail(w, http.StatusInternalServerError, "internal", err.Error())
		return
	}
	if updated.WinnerID != "" {
		if err := s.store.AddDuelWin(ctx, updated.WinnerID); err != nil {
			httpx.Fail(w, http.StatusInternalServerError, "internal", err.Error())
			return
		}
	}
	httpx.JSON(w, http.StatusOK, duelResponse(updated))
}

// opponentResult читает уже засчитанную пробежку второго участника, если она есть.
func (s *Server) opponentResult(ctx context.Context, d duel.Duel, userID string) (duel.Result, error) {
	runID := d.RunOpponentID
	if userID == d.OpponentID {
		runID = d.RunChallengerID
	}
	if runID == "" {
		return duel.Result{}, nil
	}
	run, err := s.store.Run(ctx, runID)
	if err != nil {
		return duel.Result{}, err
	}
	return resultOf(run), nil
}

func resultOf(run Run) duel.Result {
	return duel.Result{
		RunID:        run.ID,
		DistanceM:    run.DistanceM,
		DurationS:    run.DurationS,
		IsSuspicious: run.IsSuspicious,
		Finished:     run.Status == "finished",
	}
}

// participantDuel загружает дуэль и проверяет, что запрос делает её участник.
func (s *Server) participantDuel(w http.ResponseWriter, r *http.Request, userID string) (duel.Duel, bool) {
	d, err := s.store.Duel(r.Context(), r.PathValue("duelId"))
	if errors.Is(err, ErrNotFound) || (err == nil && !d.IsParticipant(userID)) {
		httpx.Fail(w, http.StatusNotFound, "not_found", "дуэль не найдена")
		return duel.Duel{}, false
	}
	if err != nil {
		httpx.Fail(w, http.StatusInternalServerError, "internal", err.Error())
		return duel.Duel{}, false
	}
	if d.Expired(s.now()) {
		if _, err := s.expire(r.Context(), d, s.now()); err != nil {
			httpx.Fail(w, http.StatusInternalServerError, "internal", err.Error())
			return duel.Duel{}, false
		}
		httpx.Fail(w, http.StatusConflict, "duel_expired", "срок дуэли истёк")
		return duel.Duel{}, false
	}
	return d, true
}

// failDuel переводит ошибки правил дуэли в HTTP-ответы.
func failDuel(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, duel.ErrNotParticipant):
		httpx.Fail(w, http.StatusForbidden, "forbidden", err.Error())
	case errors.Is(err, duel.ErrWrongStatus), errors.Is(err, duel.ErrAlreadySubmitted):
		httpx.Fail(w, http.StatusConflict, "duel_conflict", err.Error())
	case errors.Is(err, duel.ErrRunNotEligible):
		httpx.Fail(w, http.StatusUnprocessableEntity, "run_not_eligible", err.Error())
	default:
		httpx.Fail(w, http.StatusUnprocessableEntity, "validation_failed", err.Error())
	}
}

func duelResponse(d duel.Duel) map[string]any {
	resp := map[string]any{
		"id":            d.ID,
		"challenger_id": d.ChallengerID,
		"opponent_id":   d.OpponentID,
		"distance_m":    d.DistanceM,
		"status":        string(d.Status),
		"created_at":    d.CreatedAt,
		"deadline":      d.Deadline(),
	}
	if d.WinnerID != "" {
		resp["winner_id"] = d.WinnerID
	}
	if d.RunChallengerID != "" {
		resp["run_challenger_id"] = d.RunChallengerID
	}
	if d.RunOpponentID != "" {
		resp["run_opponent_id"] = d.RunOpponentID
	}
	if d.FinishedAt != nil {
		resp["finished_at"] = *d.FinishedAt
	}
	return resp
}
