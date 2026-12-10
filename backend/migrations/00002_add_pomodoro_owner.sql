-- +goose Up
-- Sessions belong to the browser that logged them (a hash of its anonymous
-- cookie). Rows that exist before this migration keep '' and are no longer
-- returned to any browser.
ALTER TABLE pomodoro_sessions ADD COLUMN owner_id TEXT NOT NULL DEFAULT '';

-- The list endpoint reads one owner's day at a time.
CREATE INDEX pomodoro_sessions_owner_completed_at_idx ON pomodoro_sessions (owner_id, completed_at);
DROP INDEX pomodoro_sessions_completed_at_idx;

-- +goose Down
-- WARNING: one-way privacy downgrade. This drops owner_id for good, so
-- ownership can't be restored by migrating up again, and the old global list
-- would show every visitor's sessions and labels to everyone. Don't run this in
-- production unless you mean it.
CREATE INDEX pomodoro_sessions_completed_at_idx ON pomodoro_sessions (completed_at);
DROP INDEX pomodoro_sessions_owner_completed_at_idx;
ALTER TABLE pomodoro_sessions DROP COLUMN owner_id;
