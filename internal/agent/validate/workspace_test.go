package validate

import "testing"

func TestWorkspaceName(t *testing.T) {
	for name, good := range map[string]bool{
		"a": true, "my-shop_2": true, "a--b": true, "abcdefghijklmnopqrstuvwx": true,
		"": false, "-a": false, "_a": false, "2a": false, "a-": false, "a_": false, "a.b": false, "A": false, "a/b": false, "abcdefghijklmnopqrstuvwxy": false,
	} {
		if (WorkspaceName(name) == nil) != good {
			t.Errorf("%q: %v", name, WorkspaceName(name))
		}
	}
}
