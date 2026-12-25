package main

import "testing"

func TestMisspeltExtensionsAreRefused(t *testing.T) {
	if err := knownExtensions("get:\n  x-role: admin\n  x-reauth: true"); err != nil {
		t.Error(err)
	}
	if knownExtensions("get:\n  x-reath: true") == nil {
		t.Error("accepted")
	}
}
