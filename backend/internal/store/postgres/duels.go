package postgres

import (
	"context"

	"github.com/jackc/pgx/v5"

	"github.com/Squik1337/RunGo/backend/internal/api"
	"github.com/Squik1337/RunGo/backend/internal/duel"
)

const duelColumns = `id::text, challenger_id::text, opponent_id::text, distance_m, status,
	coalesce(winner_id::text, ''), coalesce(run_challenger_id::text, ''),
	coalesce(run_opponent_id::text, ''), created_at, finished_at`

func scanDuel(row pgx.Row) (duel.Duel, error) {
	var d duel.Duel
	err := row.Scan(&d.ID, &d.ChallengerID, &d.OpponentID, &d.DistanceM, &d.Status,
		&d.WinnerID, &d.RunChallengerID, &d.RunOpponentID, &d.CreatedAt, &d.FinishedAt)
	if err != nil {
		return duel.Duel{}, translate(err)
	}
	return d, nil
}

// CreateDuel сохраняет новый вызов.
func (s *Store) CreateDuel(ctx context.Context, d duel.Duel) (duel.Duel, error) {
	row := s.pool.QueryRow(ctx, `
		INSERT INTO duels (challenger_id, opponent_id, distance_m, status, created_at)
		VALUES ($1, $2, $3, $4, $5)
		RETURNING `+duelColumns,
		d.ChallengerID, d.OpponentID, d.DistanceM, string(d.Status), d.CreatedAt)
	return scanDuel(row)
}

// Duel возвращает дуэль по идентификатору.
func (s *Store) Duel(ctx context.Context, id string) (duel.Duel, error) {
	return scanDuel(s.pool.QueryRow(ctx, `SELECT `+duelColumns+` FROM duels WHERE id = $1`, id))
}

// UpdateDuel сохраняет статус, результаты и победителя.
func (s *Store) UpdateDuel(ctx context.Context, d duel.Duel) error {
	tag, err := s.pool.Exec(ctx, `
		UPDATE duels
		SET status = $2, winner_id = $3::uuid, run_challenger_id = $4::uuid,
		    run_opponent_id = $5::uuid, finished_at = $6
		WHERE id = $1`,
		d.ID, string(d.Status), nullString(d.WinnerID), nullString(d.RunChallengerID),
		nullString(d.RunOpponentID), d.FinishedAt)
	if err != nil {
		return translate(err)
	}
	if tag.RowsAffected() == 0 {
		return api.ErrNotFound
	}
	return nil
}

// DuelsForUser возвращает дуэли пользователя, новые сверху. Пустой status
// означает выборку без фильтра.
func (s *Store) DuelsForUser(ctx context.Context, userID string, status duel.Status) ([]duel.Duel, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT `+duelColumns+`
		FROM duels
		WHERE (challenger_id = $1 OR opponent_id = $1)
		  AND ($2 = '' OR status = $2)
		ORDER BY created_at DESC, id`, userID, string(status))
	if err != nil {
		return nil, translate(err)
	}
	defer rows.Close()

	var out []duel.Duel
	for rows.Next() {
		d, err := scanDuel(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, translate(rows.Err())
}
