package server

import (
	"slices"
	"testing"

	"bulwarkcp/internal/agent/ops"
)

func TestParseExtensions(t *testing.T) {
	const offered = "php8.4-solr - PHP extension for Apache Solr\nphp8.4-solr-dbgsym - debug symbols\nphp8.4-fpm - server\nphp8.4-mysql - MySQL - and more\nphp8.40-xml - other\n"
	got := parseExtensions(offered, "8.4", phpSet{"php8.4-mysql": "1", "php8.4-old": "1", "php8.4-common": "1"})
	want := []ops.PHPExtension{
		{Name: "mysql", Description: "MySQL - and more", Installed: true, Needed: true}, {Name: "old", Installed: true}, {Name: "solr", Description: "PHP extension for Apache Solr"},
	}
	if !slices.Equal(got, want) {
		t.Errorf("%+v", got)
	}
	if others := removedWith("Remv php8.4-solr [1]\nRemv php8.4-xml [2]\nInst x\n", "php8.4-xml"); !slices.Equal(others, []string{"php8.4-solr"}) {
		t.Errorf("%v", others)
	}
}
