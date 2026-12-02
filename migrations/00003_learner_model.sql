-- Mistake patterns for M2, from ARCHITECTURE 7.2 (00002 holds the M1 indexes, DEC-0040).

-- +goose Up
CREATE TABLE mistake_patterns (
  id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  user_id         uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  pattern_key     text NOT NULL,          -- kebab-case, e.g. 'particle-ni-vs-de'
  category        text NOT NULL,
  description     text NOT NULL,          -- "Uses に instead of で for the place of an action"
  example_wrong   text,                   -- the learner's own words
  example_right   text,
  error_count     int NOT NULL DEFAULT 0,
  correct_streak  int NOT NULL DEFAULT 0, -- correct uses since the last error
  relapses        int NOT NULL DEFAULT 0,
  status          text NOT NULL DEFAULT 'active' CHECK (status IN ('active','improving','fixed')),
  first_seen_at   timestamptz NOT NULL DEFAULT now(),
  last_seen_at    timestamptz NOT NULL DEFAULT now(),
  UNIQUE (user_id, pattern_key)
);
CREATE TABLE mistake_events (
  id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  pattern_id  uuid NOT NULL REFERENCES mistake_patterns(id) ON DELETE CASCADE,
  session_id  uuid REFERENCES sessions(id) ON DELETE SET NULL,
  kind        text NOT NULL CHECK (kind IN ('error','correct_use')),
  wrong       text,
  "right"     text,                   -- quoted: RIGHT is reserved in Postgres (ARCHITECTURE 7.2 left it bare)
  created_at  timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX mistake_patterns_user_seen ON mistake_patterns(user_id, last_seen_at DESC);

-- +goose Down
DROP TABLE mistake_events;
DROP TABLE mistake_patterns;
