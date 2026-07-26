package postgres

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Squik1337/RunGo/backend/internal/api"
	"github.com/Squik1337/RunGo/backend/internal/geo"
	"github.com/Squik1337/RunGo/backend/internal/territory"
)

var now = time.Date(2026, 7, 26, 9, 0, 0, 0, time.UTC)

// newTestStore поднимает схему в отдельной базе. Тесты требуют PostGIS и
// пропускаются, если RUNGO_TEST_DATABASE_URL не задан.
func newTestStore(t *testing.T) *Store {
	t.Helper()
	dsn := os.Getenv("RUNGO_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("RUNGO_TEST_DATABASE_URL не задан: интеграционные тесты пропущены")
	}

	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("не удалось подключиться к базе: %v", err)
	}
	t.Cleanup(pool.Close)

	applyMigrations(t, pool)
	return NewWithPool(pool)
}

func applyMigrations(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	ctx := context.Background()
	dir := filepath.Join("..", "..", "..", "migrations")
	files, err := filepath.Glob(filepath.Join(dir, "*.up.sql"))
	if err != nil || len(files) == 0 {
		t.Fatalf("не найдены миграции в %s: %v", dir, err)
	}

	// Каждый тест начинается с чистой схемы, поэтому она пересоздаётся целиком.
	if _, err := pool.Exec(ctx, `DROP SCHEMA public CASCADE; CREATE SCHEMA public`); err != nil {
		t.Fatalf("пересоздание схемы: %v", err)
	}
	for _, file := range files {
		sql, err := os.ReadFile(file)
		if err != nil {
			t.Fatalf("чтение %s: %v", file, err)
		}
		if _, err := pool.Exec(ctx, string(sql)); err != nil {
			t.Fatalf("накат %s: %v", file, err)
		}
	}
}

func createUser(t *testing.T, store *Store, username string) api.User {
	t.Helper()
	user, err := store.CreateUser(context.Background(), api.User{
		Email:        username + "@example.com",
		PasswordHash: "hash-" + username,
		Username:     username,
	})
	if err != nil {
		t.Fatalf("создание пользователя %s: %v", username, err)
	}
	return user
}

func squarePolygon(center geo.Point, sideM float64) geo.Polygon {
	plane := geo.NewPlane(center)
	half := sideM / 2
	corners := []geo.XY{{X: -half, Y: -half}, {X: half, Y: -half}, {X: half, Y: half}, {X: -half, Y: half}}
	ring := make([]geo.Point, 0, len(corners))
	for _, c := range corners {
		ring = append(ring, plane.Unproject(c))
	}
	return geo.Polygon{Ring: ring}
}

func TestUserLifecycle(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	user := createUser(t, store, "runner")

	if user.ID == "" || user.Email != "runner@example.com" {
		t.Fatalf("пользователь = %+v", user)
	}
	if _, err := store.CreateUser(ctx, api.User{
		Email: "RUNNER@example.com", PasswordHash: "x", Username: "other",
	}); !errors.Is(err, api.ErrConflict) {
		t.Fatalf("дубль email: err = %v, ожидался ErrConflict", err)
	}

	byEmail, err := store.UserByEmail(ctx, "RUNNER@example.com")
	if err != nil || byEmail.ID != user.ID {
		t.Fatalf("поиск по email: %+v, err=%v", byEmail, err)
	}
	if _, err := store.UserByEmail(ctx, "ghost@example.com"); !errors.Is(err, api.ErrNotFound) {
		t.Fatalf("несуществующий email: err = %v", err)
	}

	tg, err := store.CreateUser(ctx, api.User{Username: "tg_user", TelegramID: 4242})
	if err != nil {
		t.Fatalf("создание Telegram-пользователя: %v", err)
	}
	if tg.Email != "" || tg.TelegramID != 4242 {
		t.Fatalf("Telegram-пользователь = %+v", tg)
	}
	found, err := store.UserByTelegramID(ctx, 4242)
	if err != nil || found.ID != tg.ID {
		t.Fatalf("поиск по Telegram ID: %+v, err=%v", found, err)
	}

	if err := store.AddCapturedArea(ctx, user.ID, 12_345.5); err != nil {
		t.Fatalf("обновление площади: %v", err)
	}
	updated, err := store.User(ctx, user.ID)
	if err != nil || updated.TotalAreaM2 != 12_345.5 {
		t.Fatalf("площадь = %+v, err=%v", updated, err)
	}
	if err := store.AddCapturedArea(ctx, "00000000-0000-0000-0000-000000000000", 1); !errors.Is(err, api.ErrNotFound) {
		t.Fatalf("неизвестный пользователь: err = %v", err)
	}
}

func TestRunLifecycleWithPoints(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	user := createUser(t, store, "runner")

	clientRunID := "11111111-1111-1111-1111-111111111111"
	run, err := store.CreateRun(ctx, api.Run{
		UserID: user.ID, ClientRunID: clientRunID,
		Status: "active", StartedAt: now, Source: "app_android",
	})
	if err != nil {
		t.Fatalf("создание пробежки: %v", err)
	}

	// Идемпотентность офлайн-синхронизации обеспечена uq_runs_client_id.
	if _, err := store.CreateRun(ctx, api.Run{
		UserID: user.ID, ClientRunID: clientRunID,
		Status: "active", StartedAt: now, Source: "app_android",
	}); !errors.Is(err, api.ErrConflict) {
		t.Fatalf("дубль client_run_id: err = %v, ожидался ErrConflict", err)
	}
	existing, err := store.RunByClientID(ctx, user.ID, clientRunID)
	if err != nil || existing.ID != run.ID {
		t.Fatalf("поиск по client_run_id: %+v, err=%v", existing, err)
	}

	points := []geo.Point{
		{Lat: 55.75, Lon: 37.62, TimeS: 0, AltitudeM: 140, AccuracyM: 5, SpeedMPS: 3, HeartRate: 150, Cadence: 170},
		{Lat: 55.7505, Lon: 37.6205, TimeS: 10, AccuracyM: 4, SpeedMPS: 3.2},
	}
	accepted, err := store.AppendPoints(ctx, run.ID, points)
	if err != nil || accepted != 2 {
		t.Fatalf("вставка точек: accepted=%d, err=%v", accepted, err)
	}
	// Повторная отправка тех же точек отбрасывается по (run_id, recorded_at).
	if accepted, err = store.AppendPoints(ctx, run.ID, points); err != nil || accepted != 0 {
		t.Fatalf("повторная вставка: accepted=%d, err=%v", accepted, err)
	}

	stored, err := store.Run(ctx, run.ID)
	if err != nil {
		t.Fatalf("чтение пробежки: %v", err)
	}
	if len(stored.Points) != 2 {
		t.Fatalf("точек = %d, ожидалось 2", len(stored.Points))
	}
	first := stored.Points[0]
	if diff := first.Lat - points[0].Lat; diff > 1e-9 || diff < -1e-9 {
		t.Fatalf("широта = %f, ожидалась %f", first.Lat, points[0].Lat)
	}
	if stored.Points[1].TimeS != 10 {
		t.Fatalf("время второй точки = %f, ожидалось 10", stored.Points[1].TimeS)
	}
	if first.HeartRate != 150 || first.Cadence != 170 {
		t.Fatalf("датчики не сохранились: %+v", first)
	}

	finishedAt := now.Add(30 * time.Minute)
	stored.Status = "finished"
	stored.FinishedAt = &finishedAt
	stored.DistanceM = 5000
	stored.DurationS = 1800
	stored.AvgPaceSPerKM = 360
	stored.MaxSpeedMPS = 4.2
	stored.CapturedAreaM2 = 40_000
	stored.IsSuspicious = true
	stored.AntiCheatReason = "speed_limit"
	if err := store.FinishRun(ctx, stored); err != nil {
		t.Fatalf("завершение пробежки: %v", err)
	}

	finished, err := store.Run(ctx, run.ID)
	if err != nil {
		t.Fatalf("чтение завершённой пробежки: %v", err)
	}
	if finished.Status != "finished" || finished.FinishedAt == nil ||
		finished.DistanceM != 5000 || finished.CapturedAreaM2 != 40_000 ||
		!finished.IsSuspicious || finished.AntiCheatReason != "speed_limit" {
		t.Fatalf("метрики не сохранились: %+v", finished)
	}

	if _, err := store.Run(ctx, "00000000-0000-0000-0000-000000000000"); !errors.Is(err, api.ErrNotFound) {
		t.Fatalf("неизвестная пробежка: err = %v", err)
	}
	if _, err := store.AppendPoints(ctx, "00000000-0000-0000-0000-000000000000", points); !errors.Is(err, api.ErrNotFound) {
		t.Fatalf("точки для неизвестной пробежки: err = %v", err)
	}
	if err := store.FinishRun(ctx, api.Run{ID: "00000000-0000-0000-0000-000000000000", Status: "finished"}); !errors.Is(err, api.ErrNotFound) {
		t.Fatalf("завершение неизвестной пробежки: err = %v", err)
	}
}

func TestTerritoryGeometryAndCaptures(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	owner := createUser(t, store, "owner")
	raider := createUser(t, store, "raider")

	polygon := squarePolygon(geo.Point{Lat: 55.75, Lon: 37.62}, 200)
	id, err := store.SaveTerritory(ctx, territory.Territory{
		OwnerID: owner.ID, Polygon: polygon, AreaM2: 40_000,
		CapturedAt: now, ExpiresAt: now.Add(7 * 24 * time.Hour),
	})
	if err != nil {
		t.Fatalf("сохранение территории: %v", err)
	}

	inside, err := store.TerritoriesInBBox(ctx, api.BBox{MinLon: 37.6, MinLat: 55.74, MaxLon: 37.64, MaxLat: 55.76})
	if err != nil {
		t.Fatalf("выборка по bbox: %v", err)
	}
	if len(inside) != 1 {
		t.Fatalf("территорий в bbox = %d, ожидалась 1", len(inside))
	}
	got := inside[0]
	if got.ID != id || got.OwnerID != owner.ID || got.AreaM2 != 40_000 {
		t.Fatalf("территория = %+v", got)
	}
	if len(got.Polygon.Ring) != len(polygon.Ring) {
		t.Fatalf("вершин = %d, ожидалось %d (без замыкающей)", len(got.Polygon.Ring), len(polygon.Ring))
	}
	for i, p := range got.Polygon.Ring {
		if diff := p.Lat - polygon.Ring[i].Lat; diff > 1e-9 || diff < -1e-9 {
			t.Fatalf("вершина %d: широта %f, ожидалась %f", i, p.Lat, polygon.Ring[i].Lat)
		}
	}
	if area := geo.PolygonArea(got.Polygon); area < 39_000 || area > 41_000 {
		t.Fatalf("геометрия искажена: площадь %.0f м²", area)
	}

	far, err := store.TerritoriesInBBox(ctx, api.BBox{MinLon: 10, MinLat: 10, MaxLon: 11, MaxLat: 11})
	if err != nil || len(far) != 0 {
		t.Fatalf("вне bbox: %d территорий, err=%v", len(far), err)
	}

	if err := store.RecordCapture(ctx, api.Capture{
		TerritoryID: id, ToUserID: owner.ID, CapturedAt: now,
	}); err != nil {
		t.Fatalf("журнал захвата: %v", err)
	}
	if err := store.ReplaceOwner(ctx, id, raider.ID, now.Add(time.Hour), now.Add(8*24*time.Hour)); err != nil {
		t.Fatalf("перезахват: %v", err)
	}
	if err := store.RecordCapture(ctx, api.Capture{
		TerritoryID: id, FromUserID: owner.ID, ToUserID: raider.ID,
		PerimeterCoveredPct: 72.5, CapturedAt: now.Add(time.Hour),
	}); err != nil {
		t.Fatalf("журнал перезахвата: %v", err)
	}

	after, err := store.TerritoriesInBBox(ctx, api.BBox{MinLon: 37.6, MinLat: 55.74, MaxLon: 37.64, MaxLat: 55.76})
	if err != nil || len(after) != 1 || after[0].OwnerID != raider.ID {
		t.Fatalf("владелец после перезахвата: %+v, err=%v", after, err)
	}

	newExpiry := now.Add(14 * 24 * time.Hour)
	if err := store.ExtendTerritory(ctx, id, newExpiry); err != nil {
		t.Fatalf("продление: %v", err)
	}
	extended, err := store.TerritoriesInBBox(ctx, api.BBox{MinLon: 37.6, MinLat: 55.74, MaxLon: 37.64, MaxLat: 55.76})
	if err != nil || !extended[0].ExpiresAt.Equal(newExpiry) {
		t.Fatalf("срок = %v, ожидался %v (err=%v)", extended[0].ExpiresAt, newExpiry, err)
	}

	ownerCaptures, err := store.CapturesSince(ctx, owner.ID, now.Add(-time.Hour))
	if err != nil || ownerCaptures != 1 {
		t.Fatalf("захватов владельца = %d, err=%v", ownerCaptures, err)
	}
	raiderCaptures, err := store.CapturesSince(ctx, raider.ID, now.Add(2*time.Hour))
	if err != nil || raiderCaptures != 0 {
		t.Fatalf("захваты вне окна = %d, err=%v", raiderCaptures, err)
	}

	missing := "00000000-0000-0000-0000-000000000000"
	if err := store.ReplaceOwner(ctx, missing, raider.ID, now, now); !errors.Is(err, api.ErrNotFound) {
		t.Fatalf("перезахват неизвестной территории: err = %v", err)
	}
	if err := store.ExtendTerritory(ctx, missing, now); !errors.Is(err, api.ErrNotFound) {
		t.Fatalf("продление неизвестной территории: err = %v", err)
	}
	if _, err := store.SaveTerritory(ctx, territory.Territory{
		OwnerID: owner.ID, AreaM2: 200, ExpiresAt: now,
		Polygon: geo.Polygon{Ring: []geo.Point{{Lat: 1, Lon: 1}}},
	}); err == nil {
		t.Fatal("полигон из одной вершины должен отклоняться")
	}
}

func TestLeaderboardOrdersByScore(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	small := createUser(t, store, "small")
	big := createUser(t, store, "big")

	if err := store.AddCapturedArea(ctx, small.ID, 10_000); err != nil {
		t.Fatalf("площадь small: %v", err)
	}
	if err := store.AddCapturedArea(ctx, big.ID, 90_000); err != nil {
		t.Fatalf("площадь big: %v", err)
	}

	run, err := store.CreateRun(ctx, api.Run{
		UserID: big.ID, ClientRunID: "22222222-2222-2222-2222-222222222222",
		Status: "active", StartedAt: time.Now().UTC().Add(-time.Hour), Source: "app_android",
	})
	if err != nil {
		t.Fatalf("создание пробежки: %v", err)
	}
	finishedAt := time.Now().UTC()
	run.Status = "finished"
	run.FinishedAt = &finishedAt
	if err := store.FinishRun(ctx, run); err != nil {
		t.Fatalf("завершение пробежки: %v", err)
	}

	board, err := store.Leaderboard(ctx, 10)
	if err != nil {
		t.Fatalf("лидерборд: %v", err)
	}
	if len(board) != 2 {
		t.Fatalf("записей = %d, ожидалось 2", len(board))
	}
	if board[0].Username != "big" {
		t.Fatalf("первым должен быть big, получено %+v", board[0])
	}
	if board[0].RunsLast7Day != 1 || board[1].RunsLast7Day != 0 {
		t.Fatalf("активность за 7 дней: %d и %d", board[0].RunsLast7Day, board[1].RunsLast7Day)
	}

	limited, err := store.Leaderboard(ctx, 1)
	if err != nil || len(limited) != 1 {
		t.Fatalf("limit=1: записей %d, err=%v", len(limited), err)
	}
}

func TestNewFailsOnUnreachableDatabase(t *testing.T) {
	if _, err := New(context.Background(), "postgres://user@127.0.0.1:1/none?sslmode=disable&connect_timeout=1"); err == nil {
		t.Fatal("недоступная база должна приводить к ошибке")
	}
	if _, err := New(context.Background(), "не-dsn://"); err == nil {
		t.Fatal("некорректный DSN должен приводить к ошибке")
	}
}
