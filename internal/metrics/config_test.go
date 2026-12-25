package metrics

import (
	"slices"
	"testing"
)

func TestForget(t *testing.T) {
	s := newStore(t)
	if err := Select(t.Context(), s, []string{"cpu.used", "site.shop.memory", "site.shop2.memory", "stack.shop.memory"}); err != nil {
		t.Fatal(err)
	}
	if err := Forget(t.Context(), s, "site.shop"); err != nil {
		t.Fatal(err)
	}
	if o, err := Load(t.Context(), s); err != nil || !slices.Equal(o.Selected, []string{"cpu.used", "site.shop2.memory", "stack.shop.memory"}) {
		t.Errorf("%v %v", o.Selected, err)
	}
}
