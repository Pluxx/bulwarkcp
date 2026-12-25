// Package languages knows the language packs of the web interface. English needs none and is the default.
package languages

import (
	"context"
	"slices"
	"strings"

	"bulwarkcp/internal/store"
	"bulwarkcp/internal/store/db"
)

const setting = "languages"

// Packs are the codes of the files in web/src/lib/i18n/locales. An owner chooses which of them people can use.
var Packs = []string{"de", "es", "fr", "it", "ja", "ko", "nl", "ru", "zh"}

func Known(code string) bool { return slices.Contains(Packs, code) }

// Enabled returns the chosen packs. If they can't be read, the panel stays English.
func Enabled(ctx context.Context, st *store.Store) []string {
	value, err := st.Setting(ctx, setting)
	if err != nil {
		return []string{}
	}
	return clean(strings.Split(value, ","))
}

// Save keeps the known ones, sorted and each once.
func Save(ctx context.Context, q *db.Queries, codes []string) error {
	return q.SetSetting(ctx, db.SetSettingParams{Key: setting, Value: strings.Join(clean(codes), ",")})
}

func clean(codes []string) []string {
	return slices.DeleteFunc(slices.Clone(Packs), func(pack string) bool { return !slices.Contains(codes, pack) })
}
