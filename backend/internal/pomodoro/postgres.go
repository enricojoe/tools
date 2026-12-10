package pomodoro

import (
	"context"
	"fmt"
	"time"

	"github.com/jmoiron/sqlx"

	"backend/internal/database"
)

// PostgresRepository is a Repository backed by the pomodoro_sessions table
// (migrations/00001_create_pomodoro_sessions.sql and
// 00002_add_pomodoro_owner.sql).
type PostgresRepository struct {
	db *sqlx.DB
}

// NewPostgresRepository returns a PostgresRepository using db.
func NewPostgresRepository(db *sqlx.DB) *PostgresRepository {
	return &PostgresRepository{db: db}
}

// Add inserts s.
func (r *PostgresRepository) Add(ctx context.Context, s Session) error {
	const q = `
		INSERT INTO pomodoro_sessions (id, kind, duration_seconds, label, completed_at, owner_id)
		VALUES (:id, :kind, :duration_seconds, :label, :completed_at, :owner_id)`
	ctx, cancel := context.WithTimeout(ctx, database.QueryTimeout)
	defer cancel()
	if _, err := r.db.NamedExecContext(ctx, q, s); err != nil {
		return fmt.Errorf("insert pomodoro session: %w", err)
	}
	return nil
}

// Between returns owner's sessions completed in [from, to), oldest first (ties
// in insertion order). The result is never nil.
func (r *PostgresRepository) Between(ctx context.Context, owner string, from, to time.Time) ([]Session, error) {
	const q = `
		SELECT id, kind, duration_seconds, label, completed_at, owner_id
		FROM pomodoro_sessions
		WHERE owner_id = $1 AND completed_at >= $2 AND completed_at < $3
		ORDER BY completed_at, created_at`
	ctx, cancel := context.WithTimeout(ctx, database.QueryTimeout)
	defer cancel()
	out := []Session{}
	if err := r.db.SelectContext(ctx, &out, q, owner, from, to); err != nil {
		return nil, fmt.Errorf("list pomodoro sessions: %w", err)
	}
	return out, nil
}
