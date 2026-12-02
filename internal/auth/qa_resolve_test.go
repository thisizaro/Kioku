package auth

import (
	"context"
	"errors"
	"testing"

	"github.com/thisizaro/kioku/internal/store"
)

type brokenDB struct {
	store.DB
	fail string // "find" or "touch"
}

type brokenTx struct {
	store.Tx
	fail string
}

var errDown = errors.New("connection reset")

func (d brokenDB) InTx(ctx context.Context, f func(context.Context, store.Tx) error) error {
	return d.DB.InTx(ctx, func(ctx context.Context, tx store.Tx) error { return f(ctx, brokenTx{tx, d.fail}) })
}

func (t brokenTx) TokenByHash(ctx context.Context, h string) (store.Token, error) {
	if t.fail == "find" {
		return store.Token{}, errDown
	}
	return t.Tx.TokenByHash(ctx, h)
}

// A store failure is not "unauthorized": the server answers 503 so the client retries, instead
// of 401, which tells Claude the connector URL is wrong.
func TestProbeResolveKeepsStoreErrors(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	_, toks, err := f.service.CreateUser(ctx, "A", "Asia/Kolkata")
	if err != nil {
		t.Fatal(err)
	}
	s := &Service{DB: brokenDB{f.db, "find"}, Pepper: pepper, Clock: f.service.Clock}
	_, err = s.Resolve(ctx, toks[LabelConnector], LabelConnector)
	if err == nil || errors.Is(err, ErrUnauthorized) || !errors.Is(err, errDown) {
		t.Errorf("err = %v", err)
	}
}
