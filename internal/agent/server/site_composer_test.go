package server

import "testing"

func TestDocrootFrom(t *testing.T) {
	for in, want := range map[[2]string]string{
		{"public", "."}: "public", {".", "."}: ".", {"current/public", "current"}: "public", {"shop", "shop"}: ".", {"public", "backend"}: ".", {"shop2/public", "shop"}: ".",
	} {
		if got := docrootFrom(in[0], in[1]); got != want {
			t.Errorf("%v: %q", in, got)
		}
	}
}
