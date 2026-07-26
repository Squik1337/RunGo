// Package api реализует HTTP-слой сервиса: маршруты из docs/api/openapi.yaml,
// разбор запросов и вызов доменной логики трекинга и территорий.
package api

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Squik1337/RunGo/backend/internal/auth"
	"github.com/Squik1337/RunGo/backend/internal/geo"
	"github.com/Squik1337/RunGo/backend/internal/platform/httpx"
	"github.com/Squik1337/RunGo/backend/internal/territory"
	"github.com/Squik1337/RunGo/backend/internal/tracking"
)

// Options — зависимости и настройки HTTP-слоя.
type Options struct {
	Store             Store
	Issuer            *auth.Issuer
	TelegramBotToken  string
	Rules             territory.Rules
	FreeDailyCaptures int
	Now               func() time.Time
}

// Server обслуживает REST API.
type Server struct {
	store             Store
	issuer            *auth.Issuer
	telegramBotToken  string
	processor         *territory.Processor
	rules             territory.Rules
	freeDailyCaptures int
	now               func() time.Time
}

// NewServer собирает сервер с маршрутами.
func NewServer(opts Options) *Server {
	if opts.Now == nil {
		opts.Now = func() time.Time { return time.Now().UTC() }
	}
	if opts.Rules.ToleranceM <= 0 {
		opts.Rules = territory.DefaultRules()
	}
	if opts.FreeDailyCaptures <= 0 {
		opts.FreeDailyCaptures = 5
	}
	return &Server{
		store:             opts.Store,
		issuer:            opts.Issuer,
		telegramBotToken:  opts.TelegramBotToken,
		processor:         territory.NewProcessor(opts.Rules),
		rules:             opts.Rules,
		freeDailyCaptures: opts.FreeDailyCaptures,
		now:               opts.Now,
	}
}

// Handler возвращает маршрутизатор со всеми эндпоинтами.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/health", s.health)
	mux.HandleFunc("POST /v1/auth/register", s.register)
	mux.HandleFunc("POST /v1/auth/login", s.login)
	mux.HandleFunc("POST /v1/auth/refresh", s.refresh)
	mux.HandleFunc("POST /v1/auth/telegram", s.telegramLogin)
	mux.Handle("GET /v1/users/me", s.authenticated(s.currentUser))
	mux.Handle("POST /v1/runs", s.authenticated(s.createRun))
	mux.Handle("GET /v1/runs/{runId}", s.authenticated(s.getRun))
	mux.Handle("POST /v1/runs/{runId}/points", s.authenticated(s.uploadPoints))
	mux.Handle("POST /v1/runs/{runId}/finish", s.authenticated(s.finishRun))
	mux.Handle("POST /v1/duels", s.authenticated(s.createDuel))
	mux.Handle("GET /v1/duels", s.authenticated(s.listDuels))
	mux.Handle("POST /v1/duels/{duelId}/accept", s.authenticated(s.acceptDuel))
	mux.Handle("POST /v1/duels/{duelId}/decline", s.authenticated(s.declineDuel))
	mux.Handle("POST /v1/duels/{duelId}/runs", s.authenticated(s.submitDuelRun))
	mux.Handle("GET /v1/territories", s.authenticated(s.listTerritories))
	mux.Handle("GET /v1/leaderboard", s.authenticated(s.leaderboard))
	return mux
}

// authenticated проверяет access-токен из заголовка Authorization.
func (s *Server) authenticated(next func(http.ResponseWriter, *http.Request, string)) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, ok := bearerToken(r)
		if !ok {
			httpx.Fail(w, http.StatusUnauthorized, "unauthorized", "требуется access-токен")
			return
		}
		claims, err := s.issuer.Parse(raw, auth.KindAccess)
		if err != nil {
			httpx.Fail(w, http.StatusUnauthorized, "unauthorized", "токен недействителен или истёк")
			return
		}
		next(w, r, claims.UserID)
	})
}

func bearerToken(r *http.Request) (string, bool) {
	header := r.Header.Get("Authorization")
	if len(header) < 8 || !strings.EqualFold(header[:7], "bearer ") {
		return "", false
	}
	token := strings.TrimSpace(header[7:])
	return token, token != ""
}

func (s *Server) health(w http.ResponseWriter, _ *http.Request) {
	httpx.JSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) register(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Email    string `json:"email"`
		Password string `json:"password"`
		Username string `json:"username"`
	}
	if !httpx.Decode(w, r, &req) {
		return
	}
	if !strings.Contains(req.Email, "@") || req.Username == "" {
		httpx.Fail(w, http.StatusUnprocessableEntity, "validation_failed", "нужны корректный email и username")
		return
	}
	hash, err := auth.HashPassword(req.Password)
	if err != nil {
		httpx.Fail(w, http.StatusUnprocessableEntity, "validation_failed", err.Error())
		return
	}

	user, err := s.store.CreateUser(r.Context(), User{
		Email:        strings.ToLower(req.Email),
		PasswordHash: hash,
		Username:     req.Username,
	})
	if errors.Is(err, ErrConflict) {
		httpx.Fail(w, http.StatusConflict, "already_exists", "email или username уже заняты")
		return
	}
	if err != nil {
		httpx.Fail(w, http.StatusInternalServerError, "internal", err.Error())
		return
	}
	s.respondWithTokens(w, http.StatusCreated, user)
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Email    string `json:"email"`
		Password string `json:"password"`
	}
	if !httpx.Decode(w, r, &req) {
		return
	}

	user, err := s.store.UserByEmail(r.Context(), req.Email)
	if errors.Is(err, ErrNotFound) {
		httpx.Fail(w, http.StatusUnauthorized, "invalid_credentials", "неверный email или пароль")
		return
	}
	if err != nil {
		httpx.Fail(w, http.StatusInternalServerError, "internal", err.Error())
		return
	}
	if auth.VerifyPassword(user.PasswordHash, req.Password) != nil {
		httpx.Fail(w, http.StatusUnauthorized, "invalid_credentials", "неверный email или пароль")
		return
	}
	s.respondWithTokens(w, http.StatusOK, user)
}

func (s *Server) refresh(w http.ResponseWriter, r *http.Request) {
	var req struct {
		RefreshToken string `json:"refresh_token"`
	}
	if !httpx.Decode(w, r, &req) {
		return
	}
	claims, err := s.issuer.Parse(req.RefreshToken, auth.KindRefresh)
	if err != nil {
		httpx.Fail(w, http.StatusUnauthorized, "unauthorized", "refresh-токен недействителен")
		return
	}
	user, err := s.store.User(r.Context(), claims.UserID)
	if err != nil {
		httpx.Fail(w, http.StatusUnauthorized, "unauthorized", "пользователь не найден")
		return
	}
	s.respondWithTokens(w, http.StatusOK, user)
}

func (s *Server) telegramLogin(w http.ResponseWriter, r *http.Request) {
	var req struct {
		InitData string `json:"init_data"`
	}
	if !httpx.Decode(w, r, &req) {
		return
	}
	tgUser, err := auth.VerifyTelegramInitData(req.InitData, s.telegramBotToken, s.now())
	if err != nil {
		httpx.Fail(w, http.StatusUnauthorized, "invalid_init_data", "подпись Telegram не подтверждена")
		return
	}

	ctx := r.Context()
	user, err := s.store.UserByTelegramID(ctx, tgUser.ID)
	if errors.Is(err, ErrNotFound) {
		user, err = s.store.CreateUser(ctx, User{
			Username:   telegramUsername(tgUser),
			TelegramID: tgUser.ID,
			AvatarURL:  tgUser.PhotoURL,
		})
	}
	if err != nil {
		httpx.Fail(w, http.StatusInternalServerError, "internal", err.Error())
		return
	}
	s.respondWithTokens(w, http.StatusOK, user)
}

// telegramUsername подбирает уникальное имя: у Telegram-аккаунта может не быть
// username, поэтому используется идентификатор.
func telegramUsername(u auth.TelegramUser) string {
	if u.Username != "" {
		return u.Username
	}
	return "tg" + strconv.FormatInt(u.ID, 10)
}

func (s *Server) respondWithTokens(w http.ResponseWriter, status int, user User) {
	tokens, err := s.issuer.Issue(user.ID)
	if err != nil {
		httpx.Fail(w, http.StatusInternalServerError, "internal", err.Error())
		return
	}
	httpx.JSON(w, status, map[string]any{
		"access_token":  tokens.AccessToken,
		"refresh_token": tokens.RefreshToken,
		"expires_in":    tokens.ExpiresIn,
		"user":          userResponse(user),
	})
}

func (s *Server) currentUser(w http.ResponseWriter, r *http.Request, userID string) {
	user, err := s.store.User(r.Context(), userID)
	if errors.Is(err, ErrNotFound) {
		httpx.Fail(w, http.StatusNotFound, "not_found", "пользователь не найден")
		return
	}
	if err != nil {
		httpx.Fail(w, http.StatusInternalServerError, "internal", err.Error())
		return
	}
	httpx.JSON(w, http.StatusOK, userResponse(user))
}

type createRunRequest struct {
	ClientRunID string    `json:"client_run_id"`
	StartedAt   time.Time `json:"started_at"`
	Source      string    `json:"source"`
}

func (s *Server) createRun(w http.ResponseWriter, r *http.Request, userID string) {
	var req createRunRequest
	if !httpx.Decode(w, r, &req) {
		return
	}
	if req.ClientRunID == "" || req.StartedAt.IsZero() {
		httpx.Fail(w, http.StatusUnprocessableEntity, "validation_failed",
			"client_run_id и started_at обязательны")
		return
	}

	ctx := r.Context()
	// Идемпотентность офлайн-синхронизации: повторная отправка того же
	// client_run_id возвращает уже созданную пробежку с кодом 200.
	if existing, err := s.store.RunByClientID(ctx, userID, req.ClientRunID); err == nil {
		httpx.JSON(w, http.StatusOK, runResponse(existing))
		return
	} else if !errors.Is(err, ErrNotFound) {
		httpx.Fail(w, http.StatusInternalServerError, "internal", err.Error())
		return
	}

	source := req.Source
	if source == "" {
		source = "app_android"
	}
	run, err := s.store.CreateRun(ctx, Run{
		UserID:      userID,
		ClientRunID: req.ClientRunID,
		Status:      "active",
		StartedAt:   req.StartedAt.UTC(),
		Source:      source,
	})
	if err != nil {
		httpx.Fail(w, http.StatusInternalServerError, "internal", err.Error())
		return
	}
	httpx.JSON(w, http.StatusCreated, runResponse(run))
}

func (s *Server) getRun(w http.ResponseWriter, r *http.Request, userID string) {
	run, ok := s.ownedRun(w, r, userID)
	if !ok {
		return
	}
	httpx.JSON(w, http.StatusOK, runResponse(run))
}

type trackPoint struct {
	Lat        float64   `json:"lat"`
	Lon        float64   `json:"lon"`
	RecordedAt time.Time `json:"recorded_at"`
	AltitudeM  float64   `json:"altitude_m"`
	AccuracyM  float64   `json:"accuracy_m"`
	SpeedMPS   float64   `json:"speed_mps"`
	HeartRate  int       `json:"heart_rate"`
	Cadence    int       `json:"cadence"`
}

func (s *Server) uploadPoints(w http.ResponseWriter, r *http.Request, userID string) {
	run, ok := s.ownedRun(w, r, userID)
	if !ok {
		return
	}
	if run.Status != "active" {
		httpx.Fail(w, http.StatusConflict, "run_not_active", "пробежка уже завершена")
		return
	}

	var req struct {
		Points []trackPoint `json:"points"`
	}
	if !httpx.Decode(w, r, &req) {
		return
	}
	if len(req.Points) == 0 {
		httpx.Fail(w, http.StatusUnprocessableEntity, "validation_failed", "points не может быть пустым")
		return
	}

	points := make([]geo.Point, 0, len(req.Points))
	for _, p := range req.Points {
		if p.Lat < -90 || p.Lat > 90 || p.Lon < -180 || p.Lon > 180 {
			httpx.Fail(w, http.StatusUnprocessableEntity, "validation_failed", "координаты вне допустимого диапазона")
			return
		}
		points = append(points, geo.Point{
			Lat:       p.Lat,
			Lon:       p.Lon,
			TimeS:     p.RecordedAt.Sub(run.StartedAt).Seconds(),
			AltitudeM: p.AltitudeM,
			AccuracyM: p.AccuracyM,
			SpeedMPS:  p.SpeedMPS,
			HeartRate: p.HeartRate,
			Cadence:   p.Cadence,
		})
	}

	accepted, err := s.store.AppendPoints(r.Context(), run.ID, points)
	if err != nil {
		httpx.Fail(w, http.StatusInternalServerError, "internal", err.Error())
		return
	}
	httpx.JSON(w, http.StatusAccepted, map[string]int{
		"accepted": accepted,
		"rejected": len(points) - accepted,
	})
}

func (s *Server) finishRun(w http.ResponseWriter, r *http.Request, userID string) {
	run, ok := s.ownedRun(w, r, userID)
	if !ok {
		return
	}
	if run.Status != "active" {
		httpx.Fail(w, http.StatusConflict, "run_not_active", "пробежка уже завершена")
		return
	}

	var req struct {
		FinishedAt   time.Time `json:"finished_at"`
		MockLocation bool      `json:"mock_location"`
	}
	if !httpx.Decode(w, r, &req) {
		return
	}
	if req.FinishedAt.IsZero() {
		httpx.Fail(w, http.StatusUnprocessableEntity, "validation_failed", "finished_at обязателен")
		return
	}

	ctx := r.Context()
	report := tracking.Check(run.Points, tracking.Context{
		MockLocation:      req.MockLocation,
		SensorAvailable:   true,
		SensorCadenceSeen: cadenceSeen(run.Points),
	}, tracking.DefaultLimits())

	finishedAt := req.FinishedAt.UTC()
	run.FinishedAt = &finishedAt
	run.IsSuspicious = report.Verdict != tracking.VerdictClean
	run.AntiCheatReason = report.Reason

	if report.Verdict == tracking.VerdictInvalid {
		run.Status = "invalid"
		if err := s.store.FinishRun(ctx, run); err != nil {
			httpx.Fail(w, http.StatusInternalServerError, "internal", err.Error())
			return
		}
		httpx.JSON(w, http.StatusAccepted, runResponse(run))
		return
	}

	metrics := tracking.Compute(report.AcceptedPoints)
	run.DistanceM = metrics.DistanceM
	run.DurationS = metrics.DurationS
	run.AvgPaceSPerKM = metrics.AvgPaceSPerKM
	run.MaxSpeedMPS = metrics.MaxSpeedMPS
	run.ElevationGainM = metrics.ElevationGainM
	run.AvgHeartRate = metrics.AvgHeartRate
	run.AvgCadence = metrics.AvgCadence
	run.Status = "finished"

	limitReached := false
	// Подозрительные пробежки не приносят территорий до проверки.
	if report.Verdict == tracking.VerdictClean {
		track := tracking.Preprocess(report.AcceptedPoints, 3)
		reached, err := s.applyTerritories(ctx, userID, &run, track)
		if err != nil {
			httpx.Fail(w, http.StatusInternalServerError, "internal", err.Error())
			return
		}
		limitReached = reached
	}

	if err := s.store.FinishRun(ctx, run); err != nil {
		httpx.Fail(w, http.StatusInternalServerError, "internal", err.Error())
		return
	}
	if run.CapturedAreaM2 > 0 {
		if err := s.store.AddCapturedArea(ctx, userID, run.CapturedAreaM2); err != nil {
			httpx.Fail(w, http.StatusInternalServerError, "internal", err.Error())
			return
		}
	}

	resp := runResponse(run)
	if limitReached {
		resp["capture_limit_reached"] = true
	}
	httpx.JSON(w, http.StatusAccepted, resp)
}

// applyTerritories сохраняет результат обработки пробежки. Возвращает признак
// того, что часть петель не зачлась из-за суточного лимита free-тарифа.
func (s *Server) applyTerritories(ctx context.Context, userID string, run *Run, track []geo.Point) (bool, error) {
	nearby, err := s.store.TerritoriesInBBox(ctx, bboxOfTrack(track))
	if err != nil {
		return false, err
	}

	now := s.now()
	res := s.processor.Process(userID, track, nearby, now)
	expiresAt := s.processor.ExpiresAt(now)

	user, err := s.store.User(ctx, userID)
	if err != nil {
		return false, err
	}
	remaining, err := s.remainingCaptures(ctx, user, now)
	if err != nil {
		return false, err
	}

	limitReached := false
	for _, rc := range res.Recaptures {
		if remaining <= 0 {
			limitReached = true
			break
		}
		if err := s.store.ReplaceOwner(ctx, rc.TerritoryID, userID, now, expiresAt); err != nil {
			return false, err
		}
		if err := s.store.RecordCapture(ctx, Capture{
			TerritoryID:         rc.TerritoryID,
			FromUserID:          rc.PreviousOwnerID,
			ToUserID:            userID,
			RunID:               run.ID,
			PerimeterCoveredPct: rc.PerimeterCoveredPct,
			CapturedAt:          now,
		}); err != nil {
			return false, err
		}
		run.CapturedAreaM2 += rc.AreaM2
		remaining--
	}

	for _, c := range res.NewCaptures {
		if remaining <= 0 {
			limitReached = true
			break
		}
		id, err := s.store.SaveTerritory(ctx, territory.Territory{
			OwnerID:    userID,
			Polygon:    c.Polygon,
			AreaM2:     c.AreaM2,
			CapturedAt: now,
			ExpiresAt:  expiresAt,
		})
		if err != nil {
			return false, err
		}
		if err := s.store.RecordCapture(ctx, Capture{
			TerritoryID: id,
			ToUserID:    userID,
			RunID:       run.ID,
			CapturedAt:  now,
		}); err != nil {
			return false, err
		}
		run.CapturedAreaM2 += c.AreaM2
		remaining--
	}

	// Продление своих территорий не расходует лимит.
	for _, id := range res.Refreshed {
		if err := s.store.ExtendTerritory(ctx, id, expiresAt); err != nil {
			return false, err
		}
	}
	return limitReached, nil
}

// remainingCaptures считает остаток суточного лимита захватов. Pro-подписка
// лимита не имеет.
func (s *Server) remainingCaptures(ctx context.Context, user User, now time.Time) (int, error) {
	if user.IsPro {
		return int(^uint(0) >> 1), nil
	}
	used, err := s.store.CapturesSince(ctx, user.ID, now.Add(-24*time.Hour))
	if err != nil {
		return 0, err
	}
	return s.freeDailyCaptures - used, nil
}

func (s *Server) listTerritories(w http.ResponseWriter, r *http.Request, _ string) {
	bbox, err := parseBBox(r.URL.Query().Get("bbox"))
	if err != nil {
		httpx.Fail(w, http.StatusBadRequest, "validation_failed", err.Error())
		return
	}
	items, err := s.store.TerritoriesInBBox(r.Context(), bbox)
	if err != nil {
		httpx.Fail(w, http.StatusInternalServerError, "internal", err.Error())
		return
	}

	now := s.now()
	features := make([]map[string]any, 0, len(items))
	for _, t := range items {
		if t.Expired(now) {
			continue
		}
		features = append(features, map[string]any{
			"type":       "Feature",
			"geometry":   geoJSONPolygon(t.Polygon),
			"properties": territoryProperties(t),
		})
	}
	w.Header().Set("Content-Type", "application/geo+json")
	httpx.JSON(w, http.StatusOK, map[string]any{
		"type":     "FeatureCollection",
		"features": features,
	})
}

func (s *Server) leaderboard(w http.ResponseWriter, r *http.Request, _ string) {
	limit := 20
	if v := r.URL.Query().Get("limit"); v != "" {
		parsed, err := strconv.Atoi(v)
		if err != nil || parsed < 1 || parsed > 100 {
			httpx.Fail(w, http.StatusBadRequest, "validation_failed", "limit должен быть в диапазоне 1..100")
			return
		}
		limit = parsed
	}

	entries, err := s.store.Leaderboard(r.Context(), limit)
	if err != nil {
		httpx.Fail(w, http.StatusInternalServerError, "internal", err.Error())
		return
	}
	items := make([]map[string]any, 0, len(entries))
	for i, e := range entries {
		items = append(items, map[string]any{
			"place": i + 1,
			"user":  userResponse(e),
			"score": ScoreOf(e),
		})
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"items": items, "next_cursor": nil})
}

func (s *Server) ownedRun(w http.ResponseWriter, r *http.Request, userID string) (Run, bool) {
	run, err := s.store.Run(r.Context(), r.PathValue("runId"))
	if errors.Is(err, ErrNotFound) || (err == nil && run.UserID != userID) {
		httpx.Fail(w, http.StatusNotFound, "not_found", "пробежка не найдена")
		return Run{}, false
	}
	if err != nil {
		httpx.Fail(w, http.StatusInternalServerError, "internal", err.Error())
		return Run{}, false
	}
	return run, true
}

func userResponse(user User) map[string]any {
	rank := territory.RankFor(ScoreOf(user))
	resp := map[string]any{
		"id":            user.ID,
		"username":      user.Username,
		"total_area_m2": user.TotalAreaM2,
		"duel_wins":     user.DuelWins,
		"is_pro":        user.IsPro,
		"rank": map[string]any{
			"level":        rank.Level,
			"name":         rank.Name,
			"progress_pct": rank.ProgressPct,
		},
	}
	if user.Email != "" {
		resp["email"] = user.Email
	}
	if user.AvatarURL != "" {
		resp["avatar_url"] = user.AvatarURL
	}
	return resp
}

func runResponse(run Run) map[string]any {
	resp := map[string]any{
		"id":                run.ID,
		"client_run_id":     run.ClientRunID,
		"status":            run.Status,
		"started_at":        run.StartedAt,
		"distance_m":        run.DistanceM,
		"duration_s":        int(run.DurationS),
		"captured_area_m2":  run.CapturedAreaM2,
		"source":            run.Source,
		"is_suspicious":     run.IsSuspicious,
		"avg_pace_s_per_km": run.AvgPaceSPerKM,
	}
	if run.FinishedAt != nil {
		resp["finished_at"] = *run.FinishedAt
	}
	if run.AntiCheatReason != "" {
		resp["anticheat_reason"] = run.AntiCheatReason
	}
	return resp
}

func territoryProperties(t territory.Territory) map[string]any {
	return map[string]any{
		"id":          t.ID,
		"owner_id":    t.OwnerID,
		"area_m2":     t.AreaM2,
		"captured_at": t.CapturedAt,
		"expires_at":  t.ExpiresAt,
	}
}

func geoJSONPolygon(p geo.Polygon) map[string]any {
	ring := make([][]float64, 0, len(p.Ring)+1)
	for _, pt := range p.Ring {
		ring = append(ring, []float64{pt.Lon, pt.Lat})
	}
	if len(p.Ring) > 0 {
		ring = append(ring, []float64{p.Ring[0].Lon, p.Ring[0].Lat})
	}
	return map[string]any{"type": "Polygon", "coordinates": [][][]float64{ring}}
}

func parseBBox(raw string) (BBox, error) {
	parts := strings.Split(raw, ",")
	if len(parts) != 4 {
		return BBox{}, errors.New("bbox должен иметь вид minLon,minLat,maxLon,maxLat")
	}
	values := make([]float64, 4)
	for i, p := range parts {
		v, err := strconv.ParseFloat(strings.TrimSpace(p), 64)
		if err != nil {
			return BBox{}, errors.New("bbox содержит нечисловое значение")
		}
		values[i] = v
	}
	bbox := BBox{MinLon: values[0], MinLat: values[1], MaxLon: values[2], MaxLat: values[3]}
	if bbox.MinLon > bbox.MaxLon || bbox.MinLat > bbox.MaxLat {
		return BBox{}, errors.New("минимальные координаты bbox больше максимальных")
	}
	return bbox, nil
}

func bboxOfTrack(track []geo.Point) BBox {
	if len(track) == 0 {
		return BBox{}
	}
	bbox := BBox{
		MinLon: track[0].Lon, MaxLon: track[0].Lon,
		MinLat: track[0].Lat, MaxLat: track[0].Lat,
	}
	for _, p := range track[1:] {
		bbox.MinLon = min(bbox.MinLon, p.Lon)
		bbox.MaxLon = max(bbox.MaxLon, p.Lon)
		bbox.MinLat = min(bbox.MinLat, p.Lat)
		bbox.MaxLat = max(bbox.MaxLat, p.Lat)
	}
	// Запас, чтобы захватить территории, чей контур выходит за границы трека.
	const paddingDeg = 0.01
	bbox.MinLon -= paddingDeg
	bbox.MaxLon += paddingDeg
	bbox.MinLat -= paddingDeg
	bbox.MaxLat += paddingDeg
	return bbox
}

func cadenceSeen(points []geo.Point) bool {
	for _, p := range points {
		if p.Cadence > 0 {
			return true
		}
	}
	return false
}
