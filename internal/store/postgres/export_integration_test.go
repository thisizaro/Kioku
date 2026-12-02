//go:build integration

package postgres

import (
	"testing"

	"github.com/thisizaro/kioku/internal/store"
	"github.com/thisizaro/kioku/internal/store/storetest"
)

func TestExportContract(t *testing.T) {
	storetest.ExportContract(t, func(t *testing.T) store.DB { return open(t) })
}
