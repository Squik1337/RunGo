package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Squik1337/RunGo/backend/internal/geo"
	"github.com/Squik1337/RunGo/backend/internal/territory"
)

var startedAt = time.Date(2026, 7, 26, 8, 0, 0, 0, time.UTC)

type testEnv struct {
	t       *testing.T
	handler http.Handler
	store   *MemoryStore
}

func newTestEnv(t *testing.T) *testEnv {
	t.Helper()
	store := NewMemoryStore()
	srv := NewServer(Options{
		Store: store,
		Rules: territory.DefaultRules(),
		Now:   func() time.Time { return startedAt.Add(time.Hour) },
	})
	return &testEnv{t: t, handler: srv.Handler(), store: store}
}

func (e *testEnv) do(method, path, userID string, body any) *httptest.ResponseRecorder {
	e.t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			e.t.Fatalf("не удалось сериализовать тело: %v", err)
		}
	}
	req := httptest.NewRequest(method, path, &buf)
	if userID != "" {
		req.Header.Set("X-User-ID", userID)
	}
	rec := httptest.NewRecorder()
	e.handler.ServeHTTP(rec, req)
	return rec
}

func decode[T any](t *testing.T, rec *httptest.ResponseRecorder) T {
	t.Helper()
	var out T
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("не удалось разобрать ответ %q: %v", rec.Body.String(), err)
	}
	return out
}

// squareTrackPoints строит замкнутый маршрут-квадрат вокруг центра.
func squareTrackPoints(center geo.Point, sideM float64, pointsPerSide int) []map[string]any {
	plane := geo.NewPlane(center)
	half := sideM / 2
	corners := []geo.XY{
		{X: -half, Y: -half}, {X: half, Y: -half}, {X: half, Y: half},
		{X: -half, Y: half}, {X: -half, Y: -half},
	}
	stepS := sideM / float64(pointsPerSide) / 3
	var out []map[string]any
	elapsed := 0.0
	add := func(v geo.XY) {
		p := plane.Unproject(v)
		out = append(out, map[string]any{
			"lat":         p.Lat,
			"lon":         p.Lon,
			"recorded_at": startedAt.Add(time.Duration(elapsed * float64(time.Second))),
			"accuracy_m":  5,
			"cadence":     170,
			"heart_rate":  150,
		})
		elapsed += stepS
	}
	for i := 1; i < len(corners); i++ {
		a, b := corners[i-1], corners[i]
		for s := 0; s < pointsPerSide; s++ {
			t := float64(s) / float64(pointsPerSide)
			add(geo.XY{X: a.X + t*(b.X-a.X), Y: a.Y + t*(b.Y-a.Y)})
		}
	}
	add(corners[0])
	return out
}

func (e *testEnv) recordRun(userID, clientRunID string, points []map[string]any) map[string]any {
	e.t.Helper()
	rec := e.do(http.MethodPost, "/v1/runs", userID, map[string]any{
		"client_run_id": clientRunID,
		"started_at":    startedAt,
		"source":        "app_android",
	})
	if rec.Code != http.StatusCreated {
		e.t.Fatalf("создание пробежки: код %d, тело %s", rec.Code, rec.Body)
	}
	run := decode[map[string]any](e.t, rec)
	runID := run["id"].(string)

	rec = e.do(http.MethodPost, "/v1/runs/"+runID+"/points", userID, map[string]any{"points": points})
	if rec.Code != http.StatusAccepted {
		e.t.Fatalf("загрузка точек: код %d, тело %s", rec.Code, rec.Body)
	}

	rec = e.do(http.MethodPost, "/v1/runs/"+runID+"/finish", userID, map[string]any{
		"finished_at": startedAt.Add(20 * time.Minute),
	})
	if rec.Code != http.StatusAccepted {
		e.t.Fatalf("завершение пробежки: код %d, тело %s", rec.Code, rec.Body)
	}
	return decode[map[string]any](e.t, rec)
}

func TestHealth(t *testing.T) {
	env := newTestEnv(t)
	rec := env.do(http.MethodGet, "/v1/health", "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("код = %d, ожидался 200", rec.Code)
	}
}

func TestAuthRequired(t *testing.T) {
	env := newTestEnv(t)
	rec := env.do(http.MethodGet, "/v1/leaderboard", "", nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("код = %d, ожидался 401", rec.Code)
	}
	if got := decode[map[string]any](t, rec)["code"]; got != "unauthorized" {
		t.Fatalf("код ошибки = %v, ожидался unauthorized", got)
	}
}

func TestCreateRunIsIdempotent(t *testing.T) {
	env := newTestEnv(t)
	body := map[string]any{"client_run_id": "c-1", "started_at": startedAt}

	first := env.do(http.MethodPost, "/v1/runs", "runner", body)
	if first.Code != http.StatusCreated {
		t.Fatalf("первый вызов: код %d", first.Code)
	}
	second := env.do(http.MethodPost, "/v1/runs", "runner", body)
	if second.Code != http.StatusOK {
		t.Fatalf("повторный вызов: код %d, ожидался 200", second.Code)
	}
	if decode[map[string]any](t, first)["id"] != decode[map[string]any](t, second)["id"] {
		t.Fatal("повторная отправка должна возвращать ту же пробежку")
	}
}

func TestCreateRunValidation(t *testing.T) {
	env := newTestEnv(t)
	rec := env.do(http.MethodPost, "/v1/runs", "runner", map[string]any{"client_run_id": "c-1"})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("код = %d, ожидался 422", rec.Code)
	}

	req := httptest.NewRequest(http.MethodPost, "/v1/runs", strings.NewReader("{"))
	req.Header.Set("X-User-ID", "runner")
	rec = httptest.NewRecorder()
	env.handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("битый JSON: код = %d, ожидался 422", rec.Code)
	}
}

func TestRunLifecycleCapturesTerritory(t *testing.T) {
	env := newTestEnv(t)
	center := geo.Point{Lat: 55.75, Lon: 37.62}
	run := env.recordRun("runner", "c-1", squareTrackPoints(center, 200, 8))

	if run["status"] != "finished" {
		t.Fatalf("статус = %v, ожидался finished", run["status"])
	}
	if area := run["captured_area_m2"].(float64); area < 30_000 {
		t.Fatalf("захваченная площадь = %.0f м², ожидалось ~40000 м²", area)
	}
	if dist := run["distance_m"].(float64); dist < 700 || dist > 900 {
		t.Fatalf("дистанция = %.0f м, ожидалось ~800 м", dist)
	}

	rec := env.do(http.MethodGet, "/v1/territories?bbox=37.60,55.74,37.64,55.76", "runner", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("территории: код %d, тело %s", rec.Code, rec.Body)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/geo+json" {
		t.Fatalf("Content-Type = %q, ожидался application/geo+json", ct)
	}
	fc := decode[struct {
		Type     string `json:"type"`
		Features []struct {
			Geometry struct {
				Type        string        `json:"type"`
				Coordinates [][][]float64 `json:"coordinates"`
			} `json:"geometry"`
			Properties map[string]any `json:"properties"`
		} `json:"features"`
	}](t, rec)

	if fc.Type != "FeatureCollection" || len(fc.Features) != 1 {
		t.Fatalf("ожидался FeatureCollection с 1 территорией, получено %+v", fc)
	}
	feature := fc.Features[0]
	if feature.Geometry.Type != "Polygon" {
		t.Fatalf("геометрия = %s, ожидался Polygon", feature.Geometry.Type)
	}
	ring := feature.Geometry.Coordinates[0]
	if len(ring) < 4 || ring[0][0] != ring[len(ring)-1][0] || ring[0][1] != ring[len(ring)-1][1] {
		t.Fatal("контур GeoJSON должен быть явно замкнут")
	}
	if feature.Properties["owner_id"] != "runner" {
		t.Fatalf("владелец = %v, ожидался runner", feature.Properties["owner_id"])
	}
}

func TestRecaptureTransfersTerritory(t *testing.T) {
	env := newTestEnv(t)
	center := geo.Point{Lat: 55.75, Lon: 37.62}
	points := squareTrackPoints(center, 200, 8)

	env.recordRun("owner", "c-owner", points)
	env.recordRun("raider", "c-raider", points)

	items, err := env.store.TerritoriesInBBox(BBox{MinLon: 37.6, MinLat: 55.74, MaxLon: 37.64, MaxLat: 55.76})
	if err != nil {
		t.Fatalf("не удалось прочитать территории: %v", err)
	}
	if len(items) != 1 {
		t.Fatalf("территорий = %d, ожидалась 1 (перезахват, а не новая)", len(items))
	}
	if items[0].OwnerID != "raider" {
		t.Fatalf("владелец = %s, ожидался raider", items[0].OwnerID)
	}
}

func TestFinishRejectsMockLocation(t *testing.T) {
	env := newTestEnv(t)
	rec := env.do(http.MethodPost, "/v1/runs", "cheater", map[string]any{
		"client_run_id": "c-1", "started_at": startedAt,
	})
	runID := decode[map[string]any](t, rec)["id"].(string)
	env.do(http.MethodPost, "/v1/runs/"+runID+"/points", "cheater",
		map[string]any{"points": squareTrackPoints(geo.Point{Lat: 55.75, Lon: 37.62}, 200, 8)})

	rec = env.do(http.MethodPost, "/v1/runs/"+runID+"/finish", "cheater", map[string]any{
		"finished_at":   startedAt.Add(10 * time.Minute),
		"mock_location": true,
	})
	run := decode[map[string]any](t, rec)
	if run["status"] != "invalid" || run["anticheat_reason"] != "mock_location" {
		t.Fatalf("ожидался invalid/mock_location, получено %v/%v", run["status"], run["anticheat_reason"])
	}
	if run["captured_area_m2"].(float64) != 0 {
		t.Fatal("невалидная пробежка не должна давать территорий")
	}
}

func TestUploadPointsValidation(t *testing.T) {
	env := newTestEnv(t)
	rec := env.do(http.MethodPost, "/v1/runs", "runner", map[string]any{
		"client_run_id": "c-1", "started_at": startedAt,
	})
	runID := decode[map[string]any](t, rec)["id"].(string)

	if rec := env.do(http.MethodPost, "/v1/runs/"+runID+"/points", "runner",
		map[string]any{"points": []any{}}); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("пустой список: код %d, ожидался 422", rec.Code)
	}

	bad := []map[string]any{{"lat": 120.0, "lon": 37.6, "recorded_at": startedAt}}
	if rec := env.do(http.MethodPost, "/v1/runs/"+runID+"/points", "runner",
		map[string]any{"points": bad}); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("некорректные координаты: код %d, ожидался 422", rec.Code)
	}

	if rec := env.do(http.MethodPost, "/v1/runs/unknown/points", "runner",
		map[string]any{"points": bad}); rec.Code != http.StatusNotFound {
		t.Fatalf("чужая пробежка: код %d, ожидался 404", rec.Code)
	}
}

func TestPointsRejectedAfterFinish(t *testing.T) {
	env := newTestEnv(t)
	points := squareTrackPoints(geo.Point{Lat: 55.75, Lon: 37.62}, 200, 8)
	env.recordRun("runner", "c-1", points)

	runs, _ := env.store.Leaderboard(10)
	if len(runs) == 0 {
		t.Fatal("ожидалась статистика бегуна")
	}
	var runID string
	for id := range env.store.runs {
		runID = id
	}

	if rec := env.do(http.MethodPost, "/v1/runs/"+runID+"/points", "runner",
		map[string]any{"points": points}); rec.Code != http.StatusConflict {
		t.Fatalf("код = %d, ожидался 409", rec.Code)
	}
	if rec := env.do(http.MethodPost, "/v1/runs/"+runID+"/finish", "runner",
		map[string]any{"finished_at": startedAt}); rec.Code != http.StatusConflict {
		t.Fatalf("повторное завершение: код = %d, ожидался 409", rec.Code)
	}
}

func TestGetRunHidesOtherUsersRuns(t *testing.T) {
	env := newTestEnv(t)
	rec := env.do(http.MethodPost, "/v1/runs", "runner", map[string]any{
		"client_run_id": "c-1", "started_at": startedAt,
	})
	runID := decode[map[string]any](t, rec)["id"].(string)

	if rec := env.do(http.MethodGet, "/v1/runs/"+runID, "runner", nil); rec.Code != http.StatusOK {
		t.Fatalf("владелец: код %d, ожидался 200", rec.Code)
	}
	if rec := env.do(http.MethodGet, "/v1/runs/"+runID, "stranger", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("чужой пользователь: код %d, ожидался 404", rec.Code)
	}
}

func TestTerritoriesBBoxValidation(t *testing.T) {
	env := newTestEnv(t)
	for _, bbox := range []string{"", "1,2,3", "a,2,3,4", "40,60,30,50"} {
		rec := env.do(http.MethodGet, "/v1/territories?bbox="+bbox, "runner", nil)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("bbox %q: код %d, ожидался 400", bbox, rec.Code)
		}
	}
}

func TestLeaderboardOrdersByScore(t *testing.T) {
	env := newTestEnv(t)
	center := geo.Point{Lat: 55.75, Lon: 37.62}
	env.recordRun("small", "c-small", squareTrackPoints(center, 150, 8))
	env.recordRun("big", "c-big", squareTrackPoints(geo.Point{Lat: 56.0, Lon: 38.0}, 400, 8))

	rec := env.do(http.MethodGet, "/v1/leaderboard?limit=5", "small", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("код = %d, тело %s", rec.Code, rec.Body)
	}
	resp := decode[struct {
		Items []struct {
			Place int     `json:"place"`
			Score float64 `json:"score"`
			User  struct {
				Username string `json:"username"`
				Rank     struct {
					Name string `json:"name"`
				} `json:"rank"`
			} `json:"user"`
		} `json:"items"`
	}](t, rec)

	if len(resp.Items) != 2 {
		t.Fatalf("записей = %d, ожидалось 2", len(resp.Items))
	}
	if resp.Items[0].User.Username != "big" || resp.Items[0].Place != 1 {
		t.Fatalf("первым должен быть big, получено %+v", resp.Items[0])
	}
	if resp.Items[0].Score <= resp.Items[1].Score {
		t.Fatal("рейтинг должен быть отсортирован по убыванию")
	}
	if resp.Items[0].User.Rank.Name == "" {
		t.Fatal("ранг должен рассчитываться")
	}

	if rec := env.do(http.MethodGet, "/v1/leaderboard?limit=0", "small", nil); rec.Code != http.StatusBadRequest {
		t.Fatalf("limit=0: код %d, ожидался 400", rec.Code)
	}
	if rec := env.do(http.MethodGet, "/v1/leaderboard?limit=abc", "small", nil); rec.Code != http.StatusBadRequest {
		t.Fatalf("limit=abc: код %d, ожидался 400", rec.Code)
	}
}

func TestMemoryStoreAppendPointsSkipsDuplicates(t *testing.T) {
	store := NewMemoryStore()
	run, err := store.CreateRun(Run{UserID: "u", ClientRunID: "c", Status: "active"})
	if err != nil {
		t.Fatalf("не удалось создать пробежку: %v", err)
	}
	points := []geo.Point{{TimeS: 0}, {TimeS: 1}, {TimeS: 1}}

	accepted, err := store.AppendPoints(run.ID, points)
	if err != nil || accepted != 2 {
		t.Fatalf("принято %d точек (err=%v), ожидалось 2", accepted, err)
	}
	if _, err := store.AppendPoints("missing", points); err == nil {
		t.Fatal("ожидалась ошибка для неизвестной пробежки")
	}
	if err := store.UpdateRun(Run{ID: "missing"}); err == nil {
		t.Fatal("обновление неизвестной пробежки должно возвращать ошибку")
	}
	if _, err := store.RunByClientID("u", "unknown"); err == nil {
		t.Fatal("ожидалась ошибка для неизвестного client_run_id")
	}
}

func TestMemoryStoreTerritoryOperations(t *testing.T) {
	store := NewMemoryStore()
	poly := geo.Polygon{Ring: []geo.Point{
		{Lat: 55.75, Lon: 37.62}, {Lat: 55.751, Lon: 37.62}, {Lat: 55.751, Lon: 37.621},
	}}
	if err := store.SaveTerritory(territory.Territory{
		OwnerID:   "owner",
		Polygon:   poly,
		AreaM2:    5_000,
		ExpiresAt: startedAt.Add(time.Hour),
	}); err != nil {
		t.Fatalf("сохранение территории: %v", err)
	}

	items, err := store.TerritoriesInBBox(BBox{MinLon: 37.6, MinLat: 55.74, MaxLon: 37.64, MaxLat: 55.76})
	if err != nil || len(items) != 1 {
		t.Fatalf("получено %d территорий (err=%v), ожидалась 1", len(items), err)
	}
	id := items[0].ID

	if err := store.ReplaceOwner(id, "raider", startedAt, startedAt.Add(2*time.Hour)); err != nil {
		t.Fatalf("перезахват: %v", err)
	}
	if err := store.ExtendTerritory(id, startedAt.Add(3*time.Hour)); err != nil {
		t.Fatalf("продление: %v", err)
	}
	items, _ = store.TerritoriesInBBox(BBox{MinLon: 37.6, MinLat: 55.74, MaxLon: 37.64, MaxLat: 55.76})
	if items[0].OwnerID != "raider" || !items[0].ExpiresAt.Equal(startedAt.Add(3*time.Hour)) {
		t.Fatalf("территория обновлена неверно: %+v", items[0])
	}

	if err := store.ReplaceOwner("missing", "x", startedAt, startedAt); err == nil {
		t.Fatal("ожидалась ошибка для неизвестной территории")
	}
	if err := store.ExtendTerritory("missing", startedAt); err == nil {
		t.Fatal("ожидалась ошибка для неизвестной территории")
	}

	outside, _ := store.TerritoriesInBBox(BBox{MinLon: 0, MinLat: 0, MaxLon: 1, MaxLat: 1})
	if len(outside) != 0 {
		t.Fatalf("вне bbox территорий быть не должно, получено %d", len(outside))
	}
}

func TestExpiredTerritoriesAreHidden(t *testing.T) {
	env := newTestEnv(t)
	if err := env.store.SaveTerritory(territory.Territory{
		ID:        "stale",
		OwnerID:   "owner",
		Polygon:   geo.Polygon{Ring: []geo.Point{{Lat: 55.75, Lon: 37.62}, {Lat: 55.751, Lon: 37.62}, {Lat: 55.751, Lon: 37.621}}},
		AreaM2:    5_000,
		ExpiresAt: startedAt.Add(-time.Hour),
	}); err != nil {
		t.Fatalf("сохранение территории: %v", err)
	}

	rec := env.do(http.MethodGet, "/v1/territories?bbox=37.60,55.74,37.64,55.76", "runner", nil)
	fc := decode[struct {
		Features []map[string]any `json:"features"`
	}](t, rec)
	if len(fc.Features) != 0 {
		t.Fatalf("просроченные территории не должны отдаваться, получено %d", len(fc.Features))
	}
}

func TestStatsDefaults(t *testing.T) {
	store := NewMemoryStore()
	st, err := store.Stats("newbie")
	if err != nil {
		t.Fatalf("ошибка: %v", err)
	}
	if st.UserID != "newbie" || st.TotalAreaM2 != 0 {
		t.Fatalf("ожидались пустые агрегаты, получено %+v", st)
	}
	if err := store.SaveStats(UserStats{UserID: "newbie", Username: "newbie", TotalAreaM2: 10}); err != nil {
		t.Fatalf("сохранение агрегатов: %v", err)
	}
	if st, _ = store.Stats("newbie"); st.TotalAreaM2 != 10 {
		t.Fatalf("агрегаты не сохранились: %+v", st)
	}
}

func TestBBoxContains(t *testing.T) {
	bbox := BBox{MinLon: 1, MinLat: 2, MaxLon: 3, MaxLat: 4}
	if !bbox.Contains(geo.Point{Lat: 3, Lon: 2}) {
		t.Fatal("точка внутри должна попадать в bbox")
	}
	if bbox.Contains(geo.Point{Lat: 5, Lon: 2}) {
		t.Fatal("точка вне bbox не должна попадать")
	}
}

func TestBBoxOfEmptyTrack(t *testing.T) {
	if got := bboxOfTrack(nil); got != (BBox{}) {
		t.Fatalf("ожидался пустой bbox, получено %+v", got)
	}
}

func TestGeoJSONPolygonEmptyRing(t *testing.T) {
	got := geoJSONPolygon(geo.Polygon{})
	coords := got["coordinates"].([][][]float64)
	if len(coords) != 1 || len(coords[0]) != 0 {
		t.Fatalf("ожидался пустой контур, получено %v", coords)
	}
}

func TestNewServerDefaults(t *testing.T) {
	srv := NewServer(Options{Store: NewMemoryStore()})
	if srv.now == nil {
		t.Fatal("функция времени должна подставляться по умолчанию")
	}
	if srv.rules.RecaptureThresholdPct != territory.RecaptureThresholdPct {
		t.Fatalf("правила по умолчанию не применились: %+v", srv.rules)
	}
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/health", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("health вернул %d", rec.Code)
	}
}
