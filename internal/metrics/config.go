package metrics

import (
	"cmp"
	"context"
	"encoding/json"
	"slices"
	"strings"

	"bulwarkcp/internal/store"
	"bulwarkcp/internal/store/db"
)

const selectionKey = "metrics.enabled"

// MaxEnabled bounds a sample.
const MaxEnabled = 500

type Site struct {
	ID   int64
	Name string
}

// Options is what the collector can't see for itself.
type Options struct {
	Selected []string // nil: the defaults
	Sites    []Site
	Stacks   []string
	selected map[string]bool
}

func (o *Options) enabled(m Metric) bool {
	if o.Selected == nil {
		return m.Default
	}
	if o.selected == nil {
		o.selected = map[string]bool{}
		for _, id := range o.Selected {
			o.selected[id] = true
		}
	}
	return o.selected[m.ID]
}

// Equal reports whether both lead to the same metrics.
func (o *Options) Equal(p *Options) bool {
	return (o.Selected == nil) == (p.Selected == nil) && slices.Equal(o.Selected, p.Selected) && slices.Equal(o.Sites, p.Sites) && slices.Equal(o.Stacks, p.Stacks)
}

// Load reads the selection and the names of sites and stacks.
func Load(ctx context.Context, s *store.Store) (Options, error) {
	var o Options
	raw, err := s.Setting(ctx, selectionKey)
	if err != nil {
		return o, err
	}
	if raw != "" {
		if err := json.Unmarshal([]byte(raw), &o.Selected); err != nil {
			return o, err
		}
	}
	sites, err := s.MetricSites(ctx)
	if err != nil {
		return o, err
	}
	for _, site := range sites {
		o.Sites = append(o.Sites, Site(site))
	}
	o.Stacks, err = s.MetricStacks(ctx)
	return o, err
}

// Select stores which metrics are recorded.
func Select(ctx context.Context, s *store.Store, ids []string) error {
	if ids == nil {
		ids = []string{}
	}
	raw, err := json.Marshal(ids)
	if err != nil {
		return err
	}
	return s.SetSetting(ctx, db.SetSettingParams{Key: selectionKey, Value: string(raw)})
}

// Forget drops the metrics of a deleted site or stack, so that a new one with its name isn't recorded unasked.
// owner is "site.<name>" or "stack.<name>".
func Forget(ctx context.Context, s *store.Store, owner string) error {
	o, err := Load(ctx, s)
	if err != nil {
		return err
	}
	before := len(o.Selected)
	o.Selected = slices.DeleteFunc(o.Selected, func(id string) bool { return strings.HasPrefix(id, owner+".") })
	if len(o.Selected) == before {
		return nil
	}
	return Select(ctx, s, o.Selected)
}

func sortedValues[V any](m map[string]V, key func(V) string) []V {
	out := make([]V, 0, len(m))
	for _, v := range m {
		out = append(out, v)
	}
	slices.SortFunc(out, func(a, b V) int { return cmp.Compare(key(a), key(b)) })
	return out
}
