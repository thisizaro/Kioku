//go:build integration

package postgres

// QA probes for T1.7 store methods: each case runs on memstore and Postgres and must agree.

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/thisizaro/kioku/internal/store"
	"github.com/thisizaro/kioku/internal/store/memstore"
	"github.com/thisizaro/kioku/internal/store/storetest"
)

var probeAt = time.Date(2026, 12, 8, 18, 30, 0, 0, time.UTC) // 2026-12-09 00:00 IST

func bothStores(t *testing.T, f func(t *testing.T, db store.DB)) {
	t.Run("memstore", func(t *testing.T) { f(t, memstore.New()) })
	t.Run("postgres", func(t *testing.T) { f(t, open(t)) })
}

func probeUser(t *testing.T, db store.DB, name string) store.User {
	t.Helper()
	u := storetest.NewUser(name)
	if err := db.InTx(context.Background(), func(ctx context.Context, tx store.Tx) error { return tx.CreateUser(ctx, u) }); err != nil {
		t.Fatal(err)
	}
	return u
}

func probeWord(t *testing.T, db store.DB, w store.Word) store.Word {
	t.Helper()
	var got store.Word
	err := db.InTx(context.Background(), func(ctx context.Context, tx store.Tx) error {
		var err error
		if got, _, err = tx.UpsertWord(ctx, w, probeAt); err != nil {
			return err
		}
		return tx.CreateCard(ctx, store.Card{ID: uuid.New(), UserID: w.UserID, WordID: got.ID, Due: probeAt})
	})
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// CreateCard for a word that belongs to another user.
func TestProbeCreateCardForeignWord(t *testing.T) {
	bothStores(t, func(t *testing.T, db store.DB) {
		a, b := probeUser(t, db, "a"), probeUser(t, db, "b")
		w := probeWord(t, db, storetest.NewWord(a.ID, "探す", "to look for", uuid.Nil))
		err := db.InTx(context.Background(), func(ctx context.Context, tx store.Tx) error {
			return tx.CreateCard(ctx, store.Card{ID: uuid.New(), UserID: b.ID, WordID: w.ID, Due: probeAt})
		})
		if !errors.Is(err, store.ErrNotFound) {
			t.Errorf("card for another user's word: err = %v, want ErrNotFound", err)
		}
	})
}

// UpsertWord twice for one key in one transaction reports the second as known.
func TestProbeUpsertTwiceInOneTx(t *testing.T) {
	bothStores(t, func(t *testing.T, db store.DB) {
		u := probeUser(t, db, "a")
		_ = db.InTx(context.Background(), func(ctx context.Context, tx store.Tx) error {
			_, first, err := tx.UpsertWord(ctx, storetest.NewWord(u.ID, "探す", "x", uuid.Nil), probeAt)
			if err != nil {
				t.Fatal(err)
			}
			got, second, err := tx.UpsertWord(ctx, storetest.NewWord(u.ID, "探す", "x", uuid.Nil), probeAt)
			if err != nil || !first || second || got.Encounters != 1 {
				t.Errorf("first %v, second %v, encounters %d, err %v", first, second, got.Encounters, err)
			}
			return nil
		})
	})
}

// Exec mode: text[] elements with array syntax, jsonb tags with quotes, timestamps at IST midnight.
func TestProbeExecModeParams(t *testing.T) {
	bothStores(t, func(t *testing.T, db store.DB) {
		u := probeUser(t, db, "a")
		odd := []string{`a,b`, `{x}`, `"q"`, `back\slash`, `null`, `NULL`, ` sp `, ``}
		for i, r := range odd {
			w := storetest.NewWord(u.ID, "w"+string(rune('a'+i)), "m", uuid.Nil)
			w.ReadingNorm = r
			w.Tags = []string{`"quoted"`, `back\slash`, "ナルト", `{}`}
			probeWord(t, db, w)
		}
		_ = db.InTx(context.Background(), func(ctx context.Context, tx store.Tx) error {
			for _, r := range odd {
				found, _, err := tx.SearchWords(ctx, u.ID, store.WordQuery{Readings: []string{r}}, 20)
				if err != nil {
					t.Fatalf("%q: %v", r, err)
				}
				if len(found) != 1 || found[0].Word.ReadingNorm != r {
					t.Errorf("reading %q: %d results", r, len(found))
				}
				if len(found) == 1 && !slices.Equal(found[0].Word.Tags, []string{`"quoted"`, `back\slash`, "ナルト", `{}`}) {
					t.Errorf("tags %q", found[0].Word.Tags)
				}
				if len(found) == 1 && !found[0].Card.Due.Equal(probeAt) {
					t.Errorf("due %v", found[0].Card.Due)
				}
			}
			return nil
		})
	})
}

// ILIKE escaping of backslash and the combinations with % and _.
func TestProbeMeaningEscapes(t *testing.T) {
	bothStores(t, func(t *testing.T, db store.DB) {
		u := probeUser(t, db, "a")
		for k, m := range map[string]string{"一": `a\b`, "二": `100%`, "三": `x_y`, "四": `plain`} {
			probeWord(t, db, storetest.NewWord(u.ID, k, m, uuid.Nil))
		}
		_ = db.InTx(context.Background(), func(ctx context.Context, tx store.Tx) error {
			for q, want := range map[string]int{`\`: 1, `\%`: 0, `a\b`: 1, `%`: 1, `_`: 1, `\_`: 0, `%%`: 0, `PLAIN`: 1} {
				found, _, err := tx.SearchWords(ctx, u.ID, store.WordQuery{Meaning: q}, 20)
				if err != nil || len(found) != want {
					t.Errorf("%q: %d results, want %d, %v", q, len(found), want, err)
				}
			}
			return nil
		})
	})
}

// A NUL byte in a query or a word is refused the same way by both stores (DEC-0037).
func TestProbeNulByte(t *testing.T) {
	bothStores(t, func(t *testing.T, db store.DB) {
		u := probeUser(t, db, "a")
		err := db.InTx(context.Background(), func(ctx context.Context, tx store.Tx) error {
			_, _, err := tx.SearchWords(ctx, u.ID, store.WordQuery{Meaning: "a\x00b"}, 8)
			return err
		})
		if !errors.Is(err, store.ErrInvalidText) {
			t.Errorf("search with NUL: %v", err)
		}
		err = db.InTx(context.Background(), func(ctx context.Context, tx store.Tx) error {
			_, _, err := tx.UpsertWord(ctx, storetest.NewWord(u.ID, "探す", "to\x00look", uuid.Nil), probeAt)
			return err
		})
		if !errors.Is(err, store.ErrInvalidText) {
			t.Errorf("word with NUL: %v", err)
		}
	})
}

// Meaning case folding beyond ASCII must agree between the stores.
func TestProbeMeaningFolding(t *testing.T) {
	bothStores(t, func(t *testing.T, db store.DB) {
		u := probeUser(t, db, "a")
		for k, m := range map[string]string{"一": "Café", "二": "straße", "三": "ΣΟΦΙΑ", "四": "Kelvin"} {
			probeWord(t, db, storetest.NewWord(u.ID, k, m, uuid.Nil))
		}
		_ = db.InTx(context.Background(), func(ctx context.Context, tx store.Tx) error {
			for _, q := range []string{"CAFÉ", "STRASSE", "σοφια", "Kelvin"} {
				found, _, err := tx.SearchWords(ctx, u.ID, store.WordQuery{Meaning: q}, 20)
				t.Logf("%q: %d %v", q, len(found), err)
			}
			return nil
		})
	})
}
