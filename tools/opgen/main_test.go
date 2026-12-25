package main

import (
	"testing"

	"gopkg.in/yaml.v3"
)

func TestMisspeltKeysAreRefused(t *testing.T) {
	for text, ok := range map[string]bool{
		"password: {type: string, secret: true}": true,
		"password: {type: string, secert: true}": false,
		"path: {doc: Where it is, really}":       false, // the comma starts a second key
	} {
		var f fields
		if err := yaml.Unmarshal([]byte(text), &f); (err == nil) != ok {
			t.Errorf("%s: %v", text, err)
		}
	}
	var o orderedOps
	if yaml.Unmarshal([]byte("site.purge: {mutate: true}"), &o) == nil {
		t.Error("an operation with an unknown key was accepted")
	}
}
