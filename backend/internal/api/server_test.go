package api

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Squik1337/RunGo/backend/internal/auth"
	"github.com/Squik1337/RunGo/backend/internal/geo"
	"github.com/Squik1337/RunGo/backend/internal/territory"
)

var startedAt = time.Date(2026, 7, 26, 8, 0, 0, 0, time.UTC)

const (
	testSecret   = "test-secret-not-a-real-key"
	testBotToken = "123456:test-bot-token"
)

type testEnv struct {
	t       *testing.T
	handler http.Handler
	store   *MemoryStore
	issuer  *auth.Issuer
	now     time.Time
	tokens  map[string]string
}

func newTestEnv(t *testing.T) *testEnv {
	t.Helper()
	now := startedAt.Add(time.Hour)
	issuer, err := auth.NewIssuer(testSecret, func() time.Time { return now })
	if err != nil {
		t.Fatalf("не удалось создать issuer: %v", err)
	}
	store := NewMemoryStore()
	srv := NewServer(Options{
		Store:            store,
		Issuer:           issuer,
		TelegramBotToken: testBotToken,
		Rules:            territory.DefaultRules(),
		Now:              func() time.Time { return now },
	})
	return &testEnv{
		t: t, handler: srv.Handler(), store: store,
		issuer: issuer, now: now, tokens: map[string]string{},
	}
}

// user регистрирует пользователя, запоминает его access-токен и возвращает id.
func (e *testEnv) user(username string) string {
	e.t.Helper()
	rec := e.do(http.MethodPost, "/v1/auth/register", "", map[string]any{
		"email":    username + "@example.com",
		"password": "password123",
		"username": username,
	})
	if rec.Code != http.StatusCreated {
		e.t.Fatalf("регистрация %s: код %d, тело %s", username, rec.Code, rec.Body)
	}
	resp := decode[authResponse](e.t, rec)
	e.tokens[username] = resp.AccessToken
	return resp.User.ID
}

type authResponse struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	ExpiresIn    int    `json:"expires_in"`
	User         struct {
		ID       string `json:"id"`
		Username string `json:"username"`
		Email    string `json:"email"`
	} `json:"user"`
}

func (e *testEnv) do(method, path, username string, body any) *httptest.ResponseRecorder {
	e.t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			e.t.Fatalf("не удалось сериализовать тело: %v", err)
		}
	}
	req := httptest.NewRequest(method, path, &buf)
	if token, ok := e.tokens[username]; ok {
		req.Header.Set("Authorization", "Bearer "+token)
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

// recordRun проводит полный цикл: создание, точки, завершение.
func (e *testEnv) recordRun(username, clientRunID string, points []map[string]any) map[string]any {
	e.t.Helper()
	runID := e.startRun(username, clientRunID)
	e.uploadPoints(username, runID, points)

	rec := e.do(http.MethodPost, "/v1/runs/"+runID+"/finish", username, map[string]any{
		"finished_at": startedAt.Add(20 * time.Minute),
	})
	if rec.Code != http.StatusAccepted {
		e.t.Fatalf("завершение пробежки: код %d, тело %s", rec.Code, rec.Body)
	}
	return decode[map[string]any](e.t, rec)
}

func (e *testEnv) startRun(username, clientRunID string) string {
	e.t.Helper()
	rec := e.do(http.MethodPost, "/v1/runs", username, map[string]any{
		"client_run_id": clientRunID,
		"started_at":    startedAt,
		"source":        "app_android",
	})
	if rec.Code != http.StatusCreated {
		e.t.Fatalf("создание пробежки: код %d, тело %s", rec.Code, rec.Body)
	}
	return decode[map[string]any](e.t, rec)["id"].(string)
}

func (e *testEnv) uploadPoints(username, runID string, points []map[string]any) {
	e.t.Helper()
	rec := e.do(http.MethodPost, "/v1/runs/"+runID+"/points", username,
		map[string]any{"points": points})
	if rec.Code != http.StatusAccepted {
		e.t.Fatalf("загрузка точек: код %d, тело %s", rec.Code, rec.Body)
	}
}

func TestHealth(t *testing.T) {
	env := newTestEnv(t)
	if rec := env.do(http.MethodGet, "/v1/health", "", nil); rec.Code != http.StatusOK {
		t.Fatalf("код = %d, ожидался 200", rec.Code)
	}
}

func TestRegisterLoginRefresh(t *testing.T) {
	env := newTestEnv(t)
	env.user("runner")

	login := env.do(http.MethodPost, "/v1/auth/login", "", map[string]any{
		"email": "RUNNER@example.com", "password": "password123",
	})
	if login.Code != http.StatusOK {
		t.Fatalf("вход: код %d, тело %s", login.Code, login.Body)
	}
	tokens := decode[authResponse](t, login)
	if tokens.AccessToken == "" || tokens.RefreshToken == "" {
		t.Fatal("вход должен возвращать пару токенов")
	}
	if tokens.ExpiresIn != int(auth.AccessTokenTTL.Seconds()) {
		t.Fatalf("expires_in = %d", tokens.ExpiresIn)
	}

	refresh := env.do(http.MethodPost, "/v1/auth/refresh", "", map[string]any{
		"refresh_token": tokens.RefreshToken,
	})
	if refresh.Code != http.StatusOK {
		t.Fatalf("обновление токена: код %d, тело %s", refresh.Code, refresh.Body)
	}

	// Access-токен нельзя предъявить как refresh.
	bad := env.do(http.MethodPost, "/v1/auth/refresh", "", map[string]any{
		"refresh_token": tokens.AccessToken,
	})
	if bad.Code != http.StatusUnauthorized {
		t.Fatalf("access как refresh: код %d, ожидался 401", bad.Code)
	}
}

func TestRegisterValidationAndConflict(t *testing.T) {
	env := newTestEnv(t)
	env.user("runner")

	cases := []struct {
		name string
		body map[string]any
		code int
	}{
		{"без email", map[string]any{"password": "password123", "username": "a"}, http.StatusUnprocessableEntity},
		{"короткий пароль", map[string]any{"email": "a@b.c", "password": "123", "username": "a"}, http.StatusUnprocessableEntity},
		{"дубль email", map[string]any{"email": "runner@example.com", "password": "password123", "username": "other"}, http.StatusConflict},
		{"дубль username", map[string]any{"email": "other@example.com", "password": "password123", "username": "runner"}, http.StatusConflict},
	}
	for _, c := range cases {
		if rec := env.do(http.MethodPost, "/v1/auth/register", "", c.body); rec.Code != c.code {
			t.Fatalf("%s: код %d, ожидался %d (%s)", c.name, rec.Code, c.code, rec.Body)
		}
	}
}

func TestLoginWrongCredentials(t *testing.T) {
	env := newTestEnv(t)
	env.user("runner")

	for _, body := range []map[string]any{
		{"email": "runner@example.com", "password": "wrong-password"},
		{"email": "ghost@example.com", "password": "password123"},
	} {
		rec := env.do(http.MethodPost, "/v1/auth/login", "", body)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("код %d, ожидался 401 (%s)", rec.Code, rec.Body)
		}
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

	env.tokens["broken"] = "не-токен"
	if rec := env.do(http.MethodGet, "/v1/leaderboard", "broken", nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("битый токен: код %d, ожидался 401", rec.Code)
	}
}

func TestTelegramLoginCreatesUserOnce(t *testing.T) {
	env := newTestEnv(t)
	initData := telegramInitData(t, testBotToken, 555, "tg_runner", env.now)

	first := env.do(http.MethodPost, "/v1/auth/telegram", "", map[string]any{"init_data": initData})
	if first.Code != http.StatusOK {
		t.Fatalf("вход через Telegram: код %d, тело %s", first.Code, first.Body)
	}
	created := decode[authResponse](t, first)
	if created.User.Username != "tg_runner" {
		t.Fatalf("username = %q", created.User.Username)
	}

	second := env.do(http.MethodPost, "/v1/auth/telegram", "", map[string]any{"init_data": initData})
	if decode[authResponse](t, second).User.ID != created.User.ID {
		t.Fatal("повторный вход должен возвращать того же пользователя")
	}

	forged := env.do(http.MethodPost, "/v1/auth/telegram", "", map[string]any{
		"init_data": telegramInitData(t, "другой-токен", 555, "tg_runner", env.now),
	})
	if forged.Code != http.StatusUnauthorized {
		t.Fatalf("подделка подписи: код %d, ожидался 401", forged.Code)
	}
}

// telegramInitData собирает подписанные данные Telegram Mini App.
func telegramInitData(t *testing.T, botToken string, id int64, username string, now time.Time) string {
	t.Helper()
	user, err := json.Marshal(map[string]any{"id": id, "username": username, "first_name": "Test"})
	if err != nil {
		t.Fatalf("не удалось собрать user: %v", err)
	}
	values := url.Values{
		"auth_date": {strconv.FormatInt(now.Unix(), 10)},
		"query_id":  {"AAH"},
		"user":      {string(user)},
	}

	pairs := make([]string, 0, len(values))
	for key := range values {
		pairs = append(pairs, key+"="+values.Get(key))
	}
	sort.Strings(pairs)

	secret := hmac.New(sha256.New, []byte("WebAppData"))
	secret.Write([]byte(botToken))
	mac := hmac.New(sha256.New, secret.Sum(nil))
	mac.Write([]byte(strings.Join(pairs, "\n")))

	values.Set("hash", hex.EncodeToString(mac.Sum(nil)))
	return values.Encode()
}

func TestCurrentUser(t *testing.T) {
	env := newTestEnv(t)
	id := env.user("runner")

	rec := env.do(http.MethodGet, "/v1/users/me", "runner", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("код %d, тело %s", rec.Code, rec.Body)
	}
	resp := decode[map[string]any](t, rec)
	if resp["id"] != id || resp["username"] != "runner" {
		t.Fatalf("неожиданный профиль: %v", resp)
	}
	if rank, ok := resp["rank"].(map[string]any); !ok || rank["name"] != "iron" {
		t.Fatalf("ранг новичка = %v", resp["rank"])
	}
}

func TestCreateRunIsIdempotent(t *testing.T) {
	env := newTestEnv(t)
	env.user("runner")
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
	env.user("runner")

	rec := env.do(http.MethodPost, "/v1/runs", "runner", map[string]any{"client_run_id": "c-1"})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("код = %d, ожидался 422", rec.Code)
	}

	req := httptest.NewRequest(http.MethodPost, "/v1/runs", strings.NewReader("{"))
	req.Header.Set("Authorization", "Bearer "+env.tokens["runner"])
	rec = httptest.NewRecorder()
	env.handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("битый JSON: код = %d, ожидался 422", rec.Code)
	}
}

func TestRunLifecycleCapturesTerritory(t *testing.T) {
	env := newTestEnv(t)
	userID := env.user("runner")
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

	user, err := env.store.User(context.Background(), userID)
	if err != nil {
		t.Fatalf("не удалось прочитать пользователя: %v", err)
	}
	if user.TotalAreaM2 != run["captured_area_m2"].(float64) {
		t.Fatalf("агрегат площади = %.0f, ожидалось %.0f", user.TotalAreaM2, run["captured_area_m2"])
	}
	used, err := env.store.CapturesSince(context.Background(), userID, env.now.Add(-time.Hour))
	if err != nil || used != 1 {
		t.Fatalf("захватов в журнале = %d (err=%v), ожидался 1", used, err)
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
	if feature.Properties["owner_id"] != userID {
		t.Fatalf("владелец = %v, ожидался %s", feature.Properties["owner_id"], userID)
	}
}

func TestRecaptureTransfersTerritory(t *testing.T) {
	env := newTestEnv(t)
	env.user("owner")
	raiderID := env.user("raider")
	points := squareTrackPoints(geo.Point{Lat: 55.75, Lon: 37.62}, 200, 8)

	env.recordRun("owner", "c-owner", points)
	env.recordRun("raider", "c-raider", points)

	items, err := env.store.TerritoriesInBBox(context.Background(),
		BBox{MinLon: 37.6, MinLat: 55.74, MaxLon: 37.64, MaxLat: 55.76})
	if err != nil {
		t.Fatalf("не удалось прочитать территории: %v", err)
	}
	if len(items) != 1 {
		t.Fatalf("территорий = %d, ожидалась 1 (перезахват, а не новая)", len(items))
	}
	if items[0].OwnerID != raiderID {
		t.Fatalf("владелец = %s, ожидался %s", items[0].OwnerID, raiderID)
	}
}

func TestFreeDailyCaptureLimit(t *testing.T) {
	env := newTestEnv(t)
	env.user("runner")

	// Лимит по умолчанию — 5 захватов в сутки, делаем шесть разных петель.
	var lastRun map[string]any
	for i := 0; i < 6; i++ {
		center := geo.Point{Lat: 55.75 + float64(i)*0.02, Lon: 37.62}
		lastRun = env.recordRun("runner", "c-"+strconv.Itoa(i), squareTrackPoints(center, 200, 8))
	}

	if lastRun["capture_limit_reached"] != true {
		t.Fatalf("шестая пробежка должна упереться в лимит: %v", lastRun)
	}
	if area := lastRun["captured_area_m2"].(float64); area != 0 {
		t.Fatalf("после лимита площадь = %.0f, ожидался 0", area)
	}
	total, err := env.store.CapturesSince(context.Background(), env.userID("runner"), env.now.Add(-24*time.Hour))
	if err != nil {
		t.Fatalf("ошибка чтения журнала: %v", err)
	}
	if total != 5 {
		t.Fatalf("захватов = %d, ожидалось 5", total)
	}
}

// userID находит идентификатор зарегистрированного пользователя.
func (e *testEnv) userID(username string) string {
	e.t.Helper()
	rec := e.do(http.MethodGet, "/v1/users/me", username, nil)
	if rec.Code != http.StatusOK {
		e.t.Fatalf("профиль %s: код %d", username, rec.Code)
	}
	return decode[map[string]any](e.t, rec)["id"].(string)
}

func TestProUserIgnoresCaptureLimit(t *testing.T) {
	env := newTestEnv(t)
	id := env.user("pro")
	user, err := env.store.User(context.Background(), id)
	if err != nil {
		t.Fatalf("чтение пользователя: %v", err)
	}
	user.IsPro = true
	env.store.users[id] = user

	var lastRun map[string]any
	for i := 0; i < 6; i++ {
		center := geo.Point{Lat: 55.75 + float64(i)*0.02, Lon: 37.62}
		lastRun = env.recordRun("pro", "c-"+strconv.Itoa(i), squareTrackPoints(center, 200, 8))
	}
	if _, limited := lastRun["capture_limit_reached"]; limited {
		t.Fatal("Pro-подписка не должна упираться в суточный лимит")
	}
	if area := lastRun["captured_area_m2"].(float64); area < 30_000 {
		t.Fatalf("площадь = %.0f, ожидалось ~40000", area)
	}
}

func TestFinishRejectsMockLocation(t *testing.T) {
	env := newTestEnv(t)
	env.user("cheater")
	runID := env.startRun("cheater", "c-1")
	env.uploadPoints("cheater", runID, squareTrackPoints(geo.Point{Lat: 55.75, Lon: 37.62}, 200, 8))

	rec := env.do(http.MethodPost, "/v1/runs/"+runID+"/finish", "cheater", map[string]any{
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

func TestFinishValidation(t *testing.T) {
	env := newTestEnv(t)
	env.user("runner")
	runID := env.startRun("runner", "c-1")

	if rec := env.do(http.MethodPost, "/v1/runs/"+runID+"/finish", "runner",
		map[string]any{}); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("без finished_at: код %d, ожидался 422", rec.Code)
	}
}

func TestUploadPointsValidation(t *testing.T) {
	env := newTestEnv(t)
	env.user("runner")
	runID := env.startRun("runner", "c-1")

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
		t.Fatalf("неизвестная пробежка: код %d, ожидался 404", rec.Code)
	}
}

func TestDuplicatePointsAreSkipped(t *testing.T) {
	env := newTestEnv(t)
	env.user("runner")
	runID := env.startRun("runner", "c-1")
	points := squareTrackPoints(geo.Point{Lat: 55.75, Lon: 37.62}, 200, 4)

	env.uploadPoints("runner", runID, points)
	rec := env.do(http.MethodPost, "/v1/runs/"+runID+"/points", "runner",
		map[string]any{"points": points})
	resp := decode[map[string]int](t, rec)
	if resp["accepted"] != 0 || resp["rejected"] != len(points) {
		t.Fatalf("повторная отправка: %v", resp)
	}
}

func TestPointsRejectedAfterFinish(t *testing.T) {
	env := newTestEnv(t)
	env.user("runner")
	points := squareTrackPoints(geo.Point{Lat: 55.75, Lon: 37.62}, 200, 8)
	runID := env.startRun("runner", "c-1")
	env.uploadPoints("runner", runID, points)

	rec := env.do(http.MethodPost, "/v1/runs/"+runID+"/finish", "runner",
		map[string]any{"finished_at": startedAt.Add(20 * time.Minute)})
	if rec.Code != http.StatusAccepted {
		t.Fatalf("завершение: код %d", rec.Code)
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
	env.user("runner")
	env.user("stranger")
	runID := env.startRun("runner", "c-1")

	if rec := env.do(http.MethodGet, "/v1/runs/"+runID, "runner", nil); rec.Code != http.StatusOK {
		t.Fatalf("владелец: код %d, ожидался 200", rec.Code)
	}
	if rec := env.do(http.MethodGet, "/v1/runs/"+runID, "stranger", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("чужой пользователь: код %d, ожидался 404", rec.Code)
	}
}

func TestTerritoriesBBoxValidation(t *testing.T) {
	env := newTestEnv(t)
	env.user("runner")
	for _, bbox := range []string{"", "1,2,3", "a,2,3,4", "40,60,30,50"} {
		rec := env.do(http.MethodGet, "/v1/territories?bbox="+bbox, "runner", nil)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("bbox %q: код %d, ожидался 400", bbox, rec.Code)
		}
	}
}

func TestExpiredTerritoriesAreHidden(t *testing.T) {
	env := newTestEnv(t)
	env.user("runner")
	if _, err := env.store.SaveTerritory(context.Background(), territory.Territory{
		OwnerID: "owner",
		Polygon: geo.Polygon{Ring: []geo.Point{
			{Lat: 55.75, Lon: 37.62}, {Lat: 55.751, Lon: 37.62}, {Lat: 55.751, Lon: 37.621},
		}},
		AreaM2:    5_000,
		ExpiresAt: env.now.Add(-time.Hour),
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

func TestLeaderboardOrdersByScore(t *testing.T) {
	env := newTestEnv(t)
	env.user("small")
	env.user("big")
	env.recordRun("small", "c-small", squareTrackPoints(geo.Point{Lat: 55.75, Lon: 37.62}, 150, 8))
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

	for _, limit := range []string{"0", "abc", "500"} {
		if rec := env.do(http.MethodGet, "/v1/leaderboard?limit="+limit, "small", nil); rec.Code != http.StatusBadRequest {
			t.Fatalf("limit=%s: код %d, ожидался 400", limit, rec.Code)
		}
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
	coords := geoJSONPolygon(geo.Polygon{})["coordinates"].([][][]float64)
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
	if srv.freeDailyCaptures != 5 {
		t.Fatalf("лимит по умолчанию = %d, ожидалось 5", srv.freeDailyCaptures)
	}
}
