// Package dbspec embeds the migrations.
package dbspec

import "embed"

//go:embed migrations/*.sql
var Migrations embed.FS
