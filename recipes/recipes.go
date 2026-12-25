// Package recipes embeds the app catalog. internal/recipes reads it.
package recipes

import "embed"

//go:embed docker/*.yaml
var Files embed.FS
