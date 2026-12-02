package memstore

import (
	"testing"

	"github.com/thisizaro/kioku/internal/store"
	"github.com/thisizaro/kioku/internal/store/storetest"
)

func TestExportContract(t *testing.T) {
	storetest.ExportContract(t, func(*testing.T) store.DB { return New() })
}
