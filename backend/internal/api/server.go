// Package api реализует HTTP-слой сервиса: маршруты из docs/api/openapi.yaml,
// разбор запросов и вызов доменной логики трекинга и территорий.
package api

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Squik1337/RunGo/backend/internal/geo"
	"github.com/Squik1337/RunGo/backend/internal/platform/httpx"
	"github.com/Squik1337/RunGo/backend/internal/territory"
	"github.com/Squik1337/RunGo/backend/internal/tracking"
)

// Options — зависимости и настройки HTTP-слоя.
type Options struct {
	Store             Store
	Rules             territory.Rules
	FreeDailyCaptures int
	Now               func() time.Time
}

// Server обслуживает REST API.
type Server struct {
	store     Store
	processor *territory.Processor
	rules     territory.Rules
	now       func() time.Time
}

// NewServer собирает сервер с маршрутами.
func NewServer(opts Options) *Server {
	if opts.Now == nil {
		opts.Now = func() time.Time { return time.Now().UTC() }
	}
	if opts.Rules.ToleranceM <= 0 {
		opts.Rules = territory.DefaultRules()
	}
	return &Server{
		store:     opts.Store,
		processor: territory.NewProcessor(opts.Rules),
		rules:     opts.Rules,
		now:       opts.Now,
	}
}

// Handler возвращает маршрутизатор со всеми эндпоинтами.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/health", s.health)
	mux.Handle("POST /v1/runs", s.authenticated(s.createRun))
	mux.Handle("GET /v1/runs/{runId}", s.authenticated(s.getRun))
	mux.Handle("POST /v1/runs/{runId}/points", s.authenticated(s.uploadPoints))
	mux.Handle("POST /v1/runs/{runId}/finish", s.authenticated(s.finishRun))
	mux.Handle("GET /v1/territories", s.authenticated(s.listTerritories))
	mux.Handle("GET /v1/leaderboard", s.authenticated(s.leaderboard))
	return mux
}

// authenticated извлекает пользователя из запроса. Пока auth-service не готов,
// используется заголовок X-User-ID; подпись JWT проверяется на его месте.
func (s *Server) authenticated(next func(http.ResponseWriter, *http.Request, string)) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		userID := r.Header.Get("X-User-ID")
		if userID == "" {
			httpx.Fail(w, http.StatusUnauthorized, "unauthorized", "требуется авторизация")
			return
		}
		next(w, r, userID)
	})
}

func (s *Server) health(w http.ResponseWriter, _ *http.Request) {
	httpx.JSON(w, http.StatusOK, map[string]string{"status": "ok"})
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

	// Идемпотентность офлайн-синхронизации: повторная отправка того же
	// client_run_id возвращает уже созданную пробежку с кодом 200.
	if existing, err := s.store.RunByClientID(userID, req.ClientRunID); err == nil {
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
	run, err := s.store.CreateRun(Run{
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

	accepted, err := s.store.AppendPoints(run.ID, points)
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

	stats, err := s.store.Stats(userID)
	if err != nil {
		httpx.Fail(w, http.StatusInternalServerError, "internal", err.Error())
		return
	}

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
		if err := s.store.UpdateRun(run); err != nil {
			httpx.Fail(w, http.StatusInternalServerError, "internal", err.Error())
			return
		}
		httpx.JSON(w, http.StatusAccepted, runResponse(run))
		return
	}

	track := tracking.Preprocess(report.AcceptedPoints, 3)
	metrics := tracking.Compute(report.AcceptedPoints)
	run.DistanceM = metrics.DistanceM
	run.DurationS = metrics.DurationS
	run.AvgPaceSPerKM = metrics.AvgPaceSPerKM
	run.Status = "finished"

	// Подозрительные пробежки не приносят территорий до проверки.
	if report.Verdict == tracking.VerdictClean {
		if err := s.applyTerritories(userID, run.ID, track, &run, &stats); err != nil {
			httpx.Fail(w, http.StatusInternalServerError, "internal", err.Error())
			return
		}
	}

	if err := s.store.UpdateRun(run); err != nil {
		httpx.Fail(w, http.StatusInternalServerError, "internal", err.Error())
		return
	}
	stats.RunsLast7Day++
	if err := s.store.SaveStats(stats); err != nil {
		httpx.Fail(w, http.StatusInternalServerError, "internal", err.Error())
		return
	}
	httpx.JSON(w, http.StatusAccepted, runResponse(run))
}

func (s *Server) applyTerritories(userID, runID string, track []geo.Point, run *Run, stats *UserStats) error {
	nearby, err := s.store.TerritoriesInBBox(bboxOfTrack(track))
	if err != nil {
		return err
	}

	now := s.now()
	res := s.processor.Process(userID, track, nearby, now)
	expiresAt := s.processor.ExpiresAt(now)

	for _, c := range res.NewCaptures {
		if err := s.store.SaveTerritory(territory.Territory{
			OwnerID:    userID,
			Polygon:    c.Polygon,
			AreaM2:     c.AreaM2,
			CapturedAt: now,
			ExpiresAt:  expiresAt,
		}); err != nil {
			return err
		}
	}
	for _, rc := range res.Recaptures {
		if err := s.store.ReplaceOwner(rc.TerritoryID, userID, now, expiresAt); err != nil {
			return err
		}
	}
	for _, id := range res.Refreshed {
		if err := s.store.ExtendTerritory(id, expiresAt); err != nil {
			return err
		}
	}

	run.CapturedAreaM2 = res.TotalAreaM2
	stats.TotalAreaM2 += res.TotalAreaM2
	stats.UserID = userID
	if stats.Username == "" {
		stats.Username = userID
	}
	return nil
}

func (s *Server) listTerritories(w http.ResponseWriter, r *http.Request, _ string) {
	bbox, err := parseBBox(r.URL.Query().Get("bbox"))
	if err != nil {
		httpx.Fail(w, http.StatusBadRequest, "validation_failed", err.Error())
		return
	}
	items, err := s.store.TerritoriesInBBox(bbox)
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

	entries, err := s.store.Leaderboard(limit)
	if err != nil {
		httpx.Fail(w, http.StatusInternalServerError, "internal", err.Error())
		return
	}
	items := make([]map[string]any, 0, len(entries))
	for i, e := range entries {
		score := territory.Score(territory.Stats{
			TotalAreaM2:  e.TotalAreaM2,
			DuelWins:     e.DuelWins,
			RunsLast7Day: e.RunsLast7Day,
		})
		rank := territory.RankFor(score)
		items = append(items, map[string]any{
			"place": i + 1,
			"user": map[string]any{
				"id":            e.UserID,
				"username":      e.Username,
				"total_area_m2": e.TotalAreaM2,
				"rank": map[string]any{
					"level":        rank.Level,
					"name":         rank.Name,
					"progress_pct": rank.ProgressPct,
				},
			},
			"score": score,
		})
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"items": items, "next_cursor": nil})
}

func (s *Server) ownedRun(w http.ResponseWriter, r *http.Request, userID string) (Run, bool) {
	run, err := s.store.Run(r.PathValue("runId"))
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
