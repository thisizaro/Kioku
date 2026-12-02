-- Indexes for the streak, last result and last lesson queries (M1 review, DEC-0040).
-- Without them start_session and end_session slow down as the history grows.

-- +goose Up
CREATE INDEX review_logs_session ON review_logs(session_id) WHERE session_id IS NOT NULL;
CREATE INDEX review_logs_card_time ON review_logs(card_id, reviewed_at DESC);
CREATE INDEX words_first_session ON words(first_session_id) WHERE first_session_id IS NOT NULL;
CREATE INDEX sessions_user_ended ON sessions(user_id, ended_at DESC) WHERE status <> 'open';

-- +goose Down
DROP INDEX sessions_user_ended;
DROP INDEX words_first_session;
DROP INDEX review_logs_card_time;
DROP INDEX review_logs_session;
