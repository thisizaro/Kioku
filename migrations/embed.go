// Package migrations holds the goose SQL migrations, embedded in the binary.
package migrations

import "embed"

// FS contains every migration.
//
//go:embed *.sql
var FS embed.FS
