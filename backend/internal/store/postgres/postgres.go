// Package postgres реализует api.Store на PostgreSQL с расширением PostGIS.
package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Squik1337/RunGo/backend/internal/api"
	"github.com/Squik1337/RunGo/backend/internal/geo"
	"github.com/Squik1337/RunGo/backend/internal/territory"
)

// Store — хранилище на пуле подключений pgx.
type Store struct {
	pool *pgxpool.Pool
}

// New открывает пул подключений и проверяет доступность базы.
func New(ctx context.Context, databaseURL string) (*Store, error) {
	pool, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		return nil, fmt.Errorf("не удалось создать пул подключений: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("база недоступна: %w", err)
	}
	return &Store{pool: pool}, nil
}

// NewWithPool оборачивает существующий пул (используется в тестах).
func NewWithPool(pool *pgxpool.Pool) *Store {
	return &Store{pool: pool}
}

// Close закрывает пул подключений.
func (s *Store) Close() {
	s.pool.Close()
}

// translate приводит ошибки драйвера к ошибкам слоя данных.
func translate(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return api.ErrNotFound
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		return api.ErrConflict
	}
	return err
}

const userColumns = `id::text, coalesce(email, ''), coalesce(password_hash, ''), username,
	coalesce(telegram_id, 0), coalesce(avatar_url, ''), total_area_m2, duel_wins, is_pro`

func scanUser(row pgx.Row) (api.User, error) {
	var u api.User
	err := row.Scan(&u.ID, &u.Email, &u.PasswordHash, &u.Username,
		&u.TelegramID, &u.AvatarURL, &u.TotalAreaM2, &u.DuelWins, &u.IsPro)
	if err != nil {
		return api.User{}, translate(err)
	}
	return u, nil
}

// CreateUser создаёт пользователя. Пустые email и telegram_id пишутся как NULL,
// чтобы не конфликтовать с уникальными индексами.
func (s *Store) CreateUser(ctx context.Context, user api.User) (api.User, error) {
	row := s.pool.QueryRow(ctx, `
		INSERT INTO users (email, password_hash, username, telegram_id, avatar_url)
		VALUES (lower(nullif($1, '')), nullif($2, ''), $3, nullif($4, 0)::bigint, nullif($5, ''))
		RETURNING `+userColumns,
		user.Email, user.PasswordHash, user.Username, user.TelegramID, user.AvatarURL)
	return scanUser(row)
}

// User возвращает пользователя по идентификатору.
func (s *Store) User(ctx context.Context, id string) (api.User, error) {
	row := s.pool.QueryRow(ctx,
		`SELECT `+userColumns+` FROM users WHERE id = $1 AND deleted_at IS NULL`, id)
	return scanUser(row)
}

// UserByEmail ищет пользователя по email без учёта регистра.
func (s *Store) UserByEmail(ctx context.Context, email string) (api.User, error) {
	row := s.pool.QueryRow(ctx,
		`SELECT `+userColumns+` FROM users WHERE lower(email) = lower($1) AND deleted_at IS NULL`, email)
	return scanUser(row)
}

// UserByTelegramID ищет пользователя по Telegram ID.
func (s *Store) UserByTelegramID(ctx context.Context, telegramID int64) (api.User, error) {
	row := s.pool.QueryRow(ctx,
		`SELECT `+userColumns+` FROM users WHERE telegram_id = $1 AND deleted_at IS NULL`, telegramID)
	return scanUser(row)
}

// UserByUsername ищет пользователя по имени.
func (s *Store) UserByUsername(ctx context.Context, username string) (api.User, error) {
	row := s.pool.QueryRow(ctx,
		`SELECT `+userColumns+` FROM users WHERE username = $1 AND deleted_at IS NULL`, username)
	return scanUser(row)
}

// AddDuelWin увеличивает счётчик побед в дуэлях.
func (s *Store) AddDuelWin(ctx context.Context, userID string) error {
	tag, err := s.pool.Exec(ctx,
		`UPDATE users SET duel_wins = duel_wins + 1, updated_at = now() WHERE id = $1`, userID)
	if err != nil {
		return translate(err)
	}
	if tag.RowsAffected() == 0 {
		return api.ErrNotFound
	}
	return nil
}

// AddCapturedArea увеличивает суммарную площадь и пересчитывает счётчик захватов.
func (s *Store) AddCapturedArea(ctx context.Context, userID string, areaM2 float64) error {
	tag, err := s.pool.Exec(ctx, `
		UPDATE users
		SET total_area_m2 = total_area_m2 + $2,
		    captures_count = captures_count + 1,
		    updated_at = now()
		WHERE id = $1`, userID, areaM2)
	if err != nil {
		return translate(err)
	}
	if tag.RowsAffected() == 0 {
		return api.ErrNotFound
	}
	return nil
}

// Leaderboard возвращает топ пользователей. Рейтинг считается в SQL по той же
// формуле, что и territory.Score, чтобы сортировка шла по индексируемым полям.
func (s *Store) Leaderboard(ctx context.Context, limit int) ([]api.User, error) {
	rows, err := s.pool.Query(ctx, `
		WITH activity AS (
			SELECT user_id, count(*) AS runs_7d
			FROM runs
			WHERE status = 'finished' AND finished_at > now() - interval '7 days'
			GROUP BY user_id
		)
		SELECT `+userColumns+`, coalesce(a.runs_7d, 0)::int
		FROM users u
		LEFT JOIN activity a ON a.user_id = u.id
		WHERE u.deleted_at IS NULL
		ORDER BY u.total_area_m2 * 0.5 + u.duel_wins * 10
		         + least(coalesce(a.runs_7d, 0), 7) * 5 DESC, u.username
		LIMIT $1`, limit)
	if err != nil {
		return nil, translate(err)
	}
	defer rows.Close()

	var out []api.User
	for rows.Next() {
		var u api.User
		if err := rows.Scan(&u.ID, &u.Email, &u.PasswordHash, &u.Username, &u.TelegramID,
			&u.AvatarURL, &u.TotalAreaM2, &u.DuelWins, &u.IsPro, &u.RunsLast7Day); err != nil {
			return nil, translate(err)
		}
		out = append(out, u)
	}
	return out, translate(rows.Err())
}

// CreateRun создаёт пробежку.
func (s *Store) CreateRun(ctx context.Context, run api.Run) (api.Run, error) {
	err := s.pool.QueryRow(ctx, `
		INSERT INTO runs (user_id, client_run_id, status, started_at, source)
		VALUES ($1, $2, $3, $4, $5)
		RETURNING id::text`,
		run.UserID, run.ClientRunID, run.Status, run.StartedAt, run.Source).Scan(&run.ID)
	if err != nil {
		return api.Run{}, translate(err)
	}
	return run, nil
}

const runColumns = `id::text, user_id::text, client_run_id::text, status, started_at, finished_at,
	source, distance_m, duration_s, coalesce(avg_pace_s_per_km, 0), coalesce(max_speed_mps, 0),
	coalesce(elevation_gain_m, 0), coalesce(avg_heart_rate, 0), coalesce(avg_cadence, 0),
	captured_area_m2, is_suspicious, coalesce(anticheat_reason, '')`

func (s *Store) scanRun(ctx context.Context, row pgx.Row) (api.Run, error) {
	var run api.Run
	err := row.Scan(&run.ID, &run.UserID, &run.ClientRunID, &run.Status, &run.StartedAt,
		&run.FinishedAt, &run.Source, &run.DistanceM, &run.DurationS, &run.AvgPaceSPerKM,
		&run.MaxSpeedMPS, &run.ElevationGainM, &run.AvgHeartRate, &run.AvgCadence,
		&run.CapturedAreaM2, &run.IsSuspicious, &run.AntiCheatReason)
	if err != nil {
		return api.Run{}, translate(err)
	}
	points, err := s.points(ctx, run.ID, run.StartedAt)
	if err != nil {
		return api.Run{}, err
	}
	run.Points = points
	return run, nil
}

// points читает трек пробежки, переводя абсолютное время в секунды от старта.
func (s *Store) points(ctx context.Context, runID string, startedAt time.Time) ([]geo.Point, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT ST_Y(point::geometry), ST_X(point::geometry), recorded_at,
		       coalesce(altitude_m, 0), coalesce(accuracy_m, 0), coalesce(speed_mps, 0),
		       coalesce(heart_rate, 0), coalesce(cadence, 0)
		FROM run_points
		WHERE run_id = $1
		ORDER BY recorded_at`, runID)
	if err != nil {
		return nil, translate(err)
	}
	defer rows.Close()

	var out []geo.Point
	for rows.Next() {
		var (
			p          geo.Point
			recordedAt time.Time
		)
		if err := rows.Scan(&p.Lat, &p.Lon, &recordedAt, &p.AltitudeM, &p.AccuracyM,
			&p.SpeedMPS, &p.HeartRate, &p.Cadence); err != nil {
			return nil, translate(err)
		}
		p.TimeS = recordedAt.Sub(startedAt).Seconds()
		out = append(out, p)
	}
	return out, translate(rows.Err())
}

// Run возвращает пробежку вместе с треком.
func (s *Store) Run(ctx context.Context, id string) (api.Run, error) {
	row := s.pool.QueryRow(ctx, `SELECT `+runColumns+` FROM runs WHERE id = $1`, id)
	return s.scanRun(ctx, row)
}

// RunByClientID ищет пробежку по клиентскому идентификатору.
func (s *Store) RunByClientID(ctx context.Context, userID, clientRunID string) (api.Run, error) {
	row := s.pool.QueryRow(ctx,
		`SELECT `+runColumns+` FROM runs WHERE user_id = $1 AND client_run_id = $2`,
		userID, clientRunID)
	return s.scanRun(ctx, row)
}

// AppendPoints вставляет точки пачкой; дубликаты по времени отбрасываются
// уникальным индексом (run_id, recorded_at).
func (s *Store) AppendPoints(ctx context.Context, runID string, points []geo.Point) (int, error) {
	var startedAt time.Time
	if err := s.pool.QueryRow(ctx, `SELECT started_at FROM runs WHERE id = $1`, runID).
		Scan(&startedAt); err != nil {
		return 0, translate(err)
	}

	batch := &pgx.Batch{}
	for _, p := range points {
		batch.Queue(`
			INSERT INTO run_points (run_id, recorded_at, point, altitude_m, accuracy_m,
			                        speed_mps, heart_rate, cadence)
			VALUES ($1, $2, ST_SetSRID(ST_MakePoint($3, $4), 4326)::geography,
			        $5, $6, $7, nullif($8, 0), nullif($9, 0))
			ON CONFLICT (run_id, recorded_at) DO NOTHING`,
			runID, startedAt.Add(time.Duration(p.TimeS*float64(time.Second))),
			p.Lon, p.Lat, p.AltitudeM, p.AccuracyM, p.SpeedMPS, p.HeartRate, p.Cadence)
	}

	results := s.pool.SendBatch(ctx, batch)
	accepted := 0
	var firstErr error
	for range points {
		tag, err := results.Exec()
		if err != nil && firstErr == nil {
			firstErr = err
			continue
		}
		accepted += int(tag.RowsAffected())
	}
	if err := results.Close(); err != nil && firstErr == nil {
		firstErr = err
	}
	if firstErr != nil {
		return 0, translate(firstErr)
	}
	return accepted, nil
}

// FinishRun сохраняет метрики и статус завершённой пробежки.
func (s *Store) FinishRun(ctx context.Context, run api.Run) error {
	tag, err := s.pool.Exec(ctx, `
		UPDATE runs
		SET status = $2, finished_at = $3, distance_m = $4, duration_s = $5,
		    avg_pace_s_per_km = nullif($6, 0), max_speed_mps = nullif($7, 0),
		    elevation_gain_m = nullif($8, 0), avg_heart_rate = nullif($9, 0),
		    avg_cadence = nullif($10, 0), captured_area_m2 = $11,
		    is_suspicious = $12, anticheat_reason = nullif($13, '')
		WHERE id = $1`,
		run.ID, run.Status, run.FinishedAt, run.DistanceM, int(run.DurationS),
		run.AvgPaceSPerKM, run.MaxSpeedMPS, run.ElevationGainM, run.AvgHeartRate,
		run.AvgCadence, run.CapturedAreaM2, run.IsSuspicious, run.AntiCheatReason)
	if err != nil {
		return translate(err)
	}
	if tag.RowsAffected() == 0 {
		return api.ErrNotFound
	}
	return nil
}

// TerritoriesInBBox выбирает территории, пересекающие прямоугольник, через
// GIST-индекс по geom.
func (s *Store) TerritoriesInBBox(ctx context.Context, bbox api.BBox) ([]territory.Territory, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id::text, coalesce(owner_id::text, ''), area_m2, captured_at, expires_at,
		       ST_AsText(geom)
		FROM territories
		WHERE geom && ST_MakeEnvelope($1, $2, $3, $4, 4326)`,
		bbox.MinLon, bbox.MinLat, bbox.MaxLon, bbox.MaxLat)
	if err != nil {
		return nil, translate(err)
	}
	defer rows.Close()

	var out []territory.Territory
	for rows.Next() {
		var (
			t   territory.Territory
			wkt string
		)
		if err := rows.Scan(&t.ID, &t.OwnerID, &t.AreaM2, &t.CapturedAt, &t.ExpiresAt, &wkt); err != nil {
			return nil, translate(err)
		}
		ring, err := parsePolygonWKT(wkt)
		if err != nil {
			return nil, err
		}
		t.Polygon = geo.Polygon{Ring: ring}
		out = append(out, t)
	}
	return out, translate(rows.Err())
}

// SaveTerritory сохраняет территорию, замыкая контур для валидного полигона.
func (s *Store) SaveTerritory(ctx context.Context, t territory.Territory) (string, error) {
	wkt, err := polygonWKT(t.Polygon)
	if err != nil {
		return "", err
	}
	var id string
	err = s.pool.QueryRow(ctx, `
		INSERT INTO territories (owner_id, geom, area_m2, captured_at, expires_at)
		VALUES ($1, ST_SetSRID(ST_GeomFromText($2), 4326), $3, $4, $5)
		RETURNING id::text`,
		nullString(t.OwnerID), wkt, t.AreaM2, t.CapturedAt, t.ExpiresAt).Scan(&id)
	if err != nil {
		return "", translate(err)
	}
	return id, nil
}

// ReplaceOwner меняет владельца территории при перезахвате.
func (s *Store) ReplaceOwner(ctx context.Context, territoryID, newOwnerID string, capturedAt, expiresAt time.Time) error {
	tag, err := s.pool.Exec(ctx, `
		UPDATE territories SET owner_id = $2, captured_at = $3, expires_at = $4
		WHERE id = $1`, territoryID, newOwnerID, capturedAt, expiresAt)
	if err != nil {
		return translate(err)
	}
	if tag.RowsAffected() == 0 {
		return api.ErrNotFound
	}
	return nil
}

// ExtendTerritory продлевает срок удержания территории.
func (s *Store) ExtendTerritory(ctx context.Context, territoryID string, expiresAt time.Time) error {
	tag, err := s.pool.Exec(ctx,
		`UPDATE territories SET expires_at = $2 WHERE id = $1`, territoryID, expiresAt)
	if err != nil {
		return translate(err)
	}
	if tag.RowsAffected() == 0 {
		return api.ErrNotFound
	}
	return nil
}

// RecordCapture добавляет запись в журнал захватов.
func (s *Store) RecordCapture(ctx context.Context, capture api.Capture) error {
	_, err := s.pool.Exec(ctx, `
		INSERT INTO territory_captures (territory_id, from_user_id, to_user_id, run_id,
		                                perimeter_covered_pct, captured_at)
		VALUES ($1, $2, $3, $4, $5, $6)`,
		capture.TerritoryID, nullString(capture.FromUserID), capture.ToUserID,
		nullString(capture.RunID), capture.PerimeterCoveredPct, capture.CapturedAt)
	return translate(err)
}

// CapturesSince считает захваты пользователя за период.
func (s *Store) CapturesSince(ctx context.Context, userID string, since time.Time) (int, error) {
	var count int
	err := s.pool.QueryRow(ctx, `
		SELECT count(*)::int FROM territory_captures
		WHERE to_user_id = $1 AND captured_at >= $2`, userID, since).Scan(&count)
	return count, translate(err)
}

func nullString(v string) *string {
	if v == "" {
		return nil
	}
	return &v
}
