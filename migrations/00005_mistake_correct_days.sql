-- A mistake pattern is fixed after correct uses on three different local days, at most one per
-- lesson. These two columns remember the latest correct use that counted, so the rule needs no
-- scan of mistake_events. Both are null until a correct use counts, and again after an error.

-- +goose Up
ALTER TABLE mistake_patterns ADD COLUMN last_correct_at timestamptz;
ALTER TABLE mistake_patterns ADD COLUMN last_correct_session_id uuid REFERENCES sessions(id) ON DELETE SET NULL;

-- +goose Down
ALTER TABLE mistake_patterns DROP COLUMN last_correct_session_id;
ALTER TABLE mistake_patterns DROP COLUMN last_correct_at;
