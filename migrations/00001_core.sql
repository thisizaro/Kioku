-- Tables for M1, from ARCHITECTURE 7.2. DEC-0029: no pgcrypto, plan_unit_id arrives in 00003.

-- +goose Up
CREATE TABLE users (
  id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  display_name  text NOT NULL,
  timezone      text NOT NULL DEFAULT 'Asia/Kolkata',
  created_at    timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE learner_profiles (
  user_id               uuid PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
  native_language       text NOT NULL DEFAULT 'English',
  level                 text,                     -- absolute_beginner | beginner | upper_beginner | lower_intermediate | intermediate
  goal                  text,                     -- free text: "basic conversation"
  goal_deadline         date,
  romaji                boolean NOT NULL DEFAULT true,
  teaching_notes        text NOT NULL DEFAULT '', -- how to teach this person (up to 2000 chars)
  interests             jsonb NOT NULL DEFAULT '[]'::jsonb,   -- string array
  transcription_quirks  jsonb NOT NULL DEFAULT '[]'::jsonb,   -- string array, e.g. "'Asta' is often transcribed as ashita"
  review_cap_text       int  NOT NULL DEFAULT 15,
  review_cap_voice      int  NOT NULL DEFAULT 10,
  onboarded_at          timestamptz,
  updated_at            timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE api_tokens (
  id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  user_id       uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  label         text NOT NULL,                    -- "claude-connector", "dashboard"
  token_hash    text NOT NULL UNIQUE,             -- hex(HMAC-SHA256(pepper, token))
  created_at    timestamptz NOT NULL DEFAULT now(),
  last_used_at  timestamptz,
  revoked_at    timestamptz
);

CREATE TABLE sessions (
  id                      uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  user_id                 uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  status                  text NOT NULL DEFAULT 'open' CHECK (status IN ('open','closed','auto_closed')),
  mode                    text NOT NULL DEFAULT 'text' CHECK (mode IN ('text','voice','mixed')),
  started_at              timestamptz NOT NULL DEFAULT now(),
  last_activity_at        timestamptz NOT NULL DEFAULT now(),
  ended_at                timestamptz,
  local_date              date NOT NULL,                  -- learner-local date of started_at
  minutes                 int,
  summary                 text,
  next_plan               text,
  good_sentences          jsonb NOT NULL DEFAULT '[]'::jsonb,  -- up to 5 strings
  longest_jp_stretch_min  numeric(5,1),
  english_switches        int
);
CREATE INDEX sessions_user_date ON sessions(user_id, local_date DESC);
CREATE INDEX sessions_user_open ON sessions(user_id) WHERE status = 'open';

CREATE TABLE words (
  id                uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  user_id           uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  surface           text NOT NULL,          -- as written: 探す
  surface_norm      text NOT NULL,          -- normalised key (section 9.1)
  reading           text NOT NULL,          -- さがす (kana as given)
  reading_norm      text NOT NULL,          -- hiragana, for search
  meaning           text NOT NULL,          -- "to look for, to search"
  part_of_speech    text,
  example_ja        text,
  example_en        text,
  tags              jsonb NOT NULL DEFAULT '[]'::jsonb,
  source            text NOT NULL DEFAULT 'conversation',
  encounters        int  NOT NULL DEFAULT 1,   -- times re-introduced by add_words
  first_session_id  uuid REFERENCES sessions(id) ON DELETE SET NULL,
  created_at        timestamptz NOT NULL DEFAULT now(),
  updated_at        timestamptz NOT NULL DEFAULT now(),
  UNIQUE (user_id, surface_norm)
);
CREATE INDEX words_user_reading ON words(user_id, reading_norm);

-- One card per word in v0 (direction = production: meaning to Japanese, spoken or typed).
CREATE TABLE cards (
  id               uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  user_id          uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  word_id          uuid NOT NULL UNIQUE REFERENCES words(id) ON DELETE CASCADE,
  -- go-fsrs v4 Card fields:
  due              timestamptz NOT NULL,
  stability        double precision NOT NULL DEFAULT 0,
  difficulty       double precision NOT NULL DEFAULT 0,
  scheduled_days   bigint NOT NULL DEFAULT 0,
  reps             bigint NOT NULL DEFAULT 0,
  lapses           bigint NOT NULL DEFAULT 0,
  state            smallint NOT NULL DEFAULT 0,   -- 0 New, 1 Learning, 2 Review, 3 Relearning
  last_review      timestamptz,
  remaining_steps  int NOT NULL DEFAULT 0,
  suspended        boolean NOT NULL DEFAULT false
);
CREATE INDEX cards_user_due ON cards(user_id, due) WHERE suspended = false;

CREATE TABLE review_logs (
  id               uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  user_id          uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  card_id          uuid NOT NULL REFERENCES cards(id) ON DELETE CASCADE,
  session_id       uuid REFERENCES sessions(id) ON DELETE SET NULL,
  result           text NOT NULL CHECK (result IN ('recalled','recalled_with_hint','failed')),
  mode             text NOT NULL CHECK (mode IN ('production','woven','recognition_voice')),
  rating           smallint NOT NULL,        -- go-fsrs Rating: 1 Again, 2 Hard, 3 Good
  note             text,
  reviewed_at      timestamptz NOT NULL DEFAULT now(),
  -- go-fsrs ReviewLog snapshot (keeps the door open to parameter optimisation later):
  state            smallint NOT NULL,
  due              timestamptz NOT NULL,
  stability        double precision NOT NULL,
  difficulty       double precision NOT NULL,
  scheduled_days   bigint NOT NULL,
  remaining_steps  int NOT NULL
);
-- one graded review per card per lesson session
CREATE UNIQUE INDEX review_logs_once_per_session ON review_logs(card_id, session_id) WHERE session_id IS NOT NULL;
CREATE INDEX review_logs_user_time ON review_logs(user_id, reviewed_at DESC);

-- +goose Down
DROP TABLE review_logs;
DROP TABLE cards;
DROP TABLE words;
DROP TABLE sessions;
DROP TABLE api_tokens;
DROP TABLE learner_profiles;
DROP TABLE users;
