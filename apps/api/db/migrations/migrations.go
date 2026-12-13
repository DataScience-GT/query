// Package migrations embeds the goose migrations. The files are the one source
// of the schema: sqlc reads this directory, `queryctl migrate` applies it, and
// the database tests build their databases from it.
package migrations

import "embed"

// FS holds the migration files at its root.
//
//go:embed *.sql
var FS embed.FS

// Baseline is 00001_baseline.sql, the schema as Drizzle left it. A database that
// `drizzle-kit push` built already has it, and `queryctl migrate adopt` compares
// that database with what this makes. Its goose line is an SQL comment, so the
// text runs on a plain connection as it is.
//
//go:embed 00001_baseline.sql
var Baseline string
