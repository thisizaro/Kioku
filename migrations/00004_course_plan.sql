-- Course plans for M3, from ARCHITECTURE 7.2, and the plan_unit_id links deferred from 00001 (DEC-0029).

-- +goose Up
CREATE TABLE course_plans (
  id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  user_id     uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  title       text NOT NULL,
  goal        text NOT NULL,
  start_date  date NOT NULL,                      -- local date
  status      text NOT NULL DEFAULT 'active' CHECK (status IN ('active','archived')),
  created_at  timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX course_plans_one_active ON course_plans(user_id) WHERE status = 'active';
CREATE TABLE plan_units (
  id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  plan_id         uuid NOT NULL REFERENCES course_plans(id) ON DELETE CASCADE,
  week            int  NOT NULL,                  -- 1-based
  situation       text NOT NULL,                  -- "Ordering food"
  grammar_points  jsonb NOT NULL DEFAULT '[]'::jsonb,
  target_words    int  NOT NULL DEFAULT 20,
  can_do          text NOT NULL,                  -- "I can order food and ask for the bill"
  checkpoint      text NOT NULL DEFAULT '',       -- how the end-of-week conversation test works
  status          text NOT NULL DEFAULT 'upcoming' CHECK (status IN ('upcoming','current','done')),
  completed_at    timestamptz,
  UNIQUE (plan_id, week)
);

ALTER TABLE sessions ADD COLUMN plan_unit_id uuid REFERENCES plan_units(id) ON DELETE SET NULL;
ALTER TABLE words ADD COLUMN plan_unit_id uuid REFERENCES plan_units(id) ON DELETE SET NULL;
CREATE INDEX words_plan_unit ON words(plan_unit_id) WHERE plan_unit_id IS NOT NULL;
CREATE INDEX sessions_plan_unit ON sessions(plan_unit_id) WHERE plan_unit_id IS NOT NULL;

-- +goose Down
ALTER TABLE words DROP COLUMN plan_unit_id;
ALTER TABLE sessions DROP COLUMN plan_unit_id;
DROP TABLE plan_units;
DROP TABLE course_plans;
