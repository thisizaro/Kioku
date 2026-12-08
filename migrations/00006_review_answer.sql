-- Claude grades its own lessons, so a review keeps the learner's actual answer as evidence the
-- learner can check later (weekly report). Null when Claude sent none, and for older reviews.

-- +goose Up
ALTER TABLE review_logs ADD COLUMN answer text;

-- +goose Down
ALTER TABLE review_logs DROP COLUMN answer;
