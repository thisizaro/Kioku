//go:build integration

package postgres

import (
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/thisizaro/kioku/internal/store"
	"github.com/thisizaro/kioku/internal/store/storetest"
)

func TestOnlyUniqueViolationIsDuplicate(t *testing.T) {
	db := open(t)
	err := db.InTx(context.Background(), func(ctx context.Context, tx store.Tx) error {
		return tx.CreateUser(ctx, storetest.NewUser("a\x00b"))
	})
	var pg *pgconn.PgError // it must come from the server, or this proves nothing
	if !errors.As(err, &pg) || errors.Is(err, store.ErrDuplicate) || errors.Is(err, store.ErrNotFound) {
		t.Errorf("err = %v", err)
	}
}

func TestPingHonoursContext(t *testing.T) {
	db := open(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := db.Ping(ctx); !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v", err)
	}
}

func TestIsolation(t *testing.T) {
	db := open(t)
	err := db.InTx(context.Background(), func(ctx context.Context, x store.Tx) error {
		var level string
		if err := x.(tx).QueryRow(ctx, "SHOW transaction_isolation").Scan(&level); err != nil {
			return err
		}
		if level != "read committed" {
			t.Errorf("isolation %s", level)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestSchemaConstraints(t *testing.T) {
	db := open(t)
	const u, w, s, c = "00000000-0000-0000-0000-000000000001", "00000000-0000-0000-0000-00000000000a", "00000000-0000-0000-0000-00000000000b", "00000000-0000-0000-0000-00000000000c"
	word := `INSERT INTO words(id,user_id,surface,surface_norm,reading,reading_norm,meaning) VALUES($1::uuid,'` + u + `','x','x','x','x','x')`
	review := `INSERT INTO review_logs(user_id,card_id,session_id,result,mode,rating,state,due,stability,difficulty,scheduled_days,remaining_steps)
		VALUES('` + u + `','` + c + `','` + s + `',$1,'woven',3,0,now(),1,1,1,0)`
	for _, step := range []struct {
		name, sql, arg, code string
	}{
		{"user", `INSERT INTO users(id,display_name) VALUES($1::uuid,'a')`, u, ""},
		{"word", word, w, ""},
		{"same word again", word, s, "23505"},
		{"session", `INSERT INTO sessions(id,user_id,local_date) VALUES($1::uuid,'` + u + `','2026-12-09')`, s, ""},
		{"session status", `INSERT INTO sessions(user_id,local_date,status) VALUES('` + u + `','2026-12-09',$1)`, "done", "23514"},
		{"card", `INSERT INTO cards(id,user_id,word_id,due) VALUES($1::uuid,'` + u + `','` + w + `',now())`, c, ""},
		{"review result", review, "easy", "23514"},
		{"review", review, "recalled", ""},
		{"second review in the session", review, "failed", "23505"},
		{"user delete cascades", `DELETE FROM users WHERE id = $1::uuid`, u, ""},
	} {
		_, err := db.pool.Exec(context.Background(), step.sql, step.arg)
		var pg *pgconn.PgError
		code := ""
		if errors.As(err, &pg) {
			code = pg.Code
		}
		if code != step.code || (err != nil && code == "") {
			t.Errorf("%s: %v, want code %q", step.name, err, step.code)
		}
	}
	for _, table := range []string{"words", "cards", "sessions", "review_logs"} {
		var n int
		if err := db.pool.QueryRow(context.Background(), "SELECT count(*) FROM "+table).Scan(&n); err != nil || n != 0 {
			t.Errorf("%s: %d rows after the cascade, %v", table, n, err)
		}
	}
}
