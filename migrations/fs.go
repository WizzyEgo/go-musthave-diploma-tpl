// Package migrations содержит SQL-миграции схемы накопительной системы лояльности.
package migrations

import "embed"

// FS — встроенные SQL-файлы миграций goose.
//
//go:embed *.sql
var FS embed.FS
