// Package migrations embeds the goose SQL migrations so that the binary can
// apply them on startup and sqlc can read them as the schema.
package migrations

import "embed"

// FS holds every migration file.
//
//go:embed *.sql
var FS embed.FS
