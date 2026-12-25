package api

import (
	"strings"
	"testing"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/auth"
)

func TestPHPExtensions(t *testing.T) {
	a, agent := newSystemAPI(t)
	agent.set("php.extensions", ops.PHPExtensionsOut{Extensions: []ops.PHPExtension{{Name: "solr", Description: "Search"}}})
	admin := a.as(auth.RoleAdmin)
	if body := admin.do("GET", "/system/php/8.4/extensions", nil).Body.String(); !strings.Contains(body, `"name":"solr"`) {
		t.Error(body)
	}
	admin.want(202, "", "POST", "/system/php/8.4/extensions", map[string]any{"name": "solr", "installed": true})
	admin.want(422, "invalid", "POST", "/system/php/8.4/extensions", map[string]any{"name": "a b;", "installed": true})
	admin.want(404, "not_found", "POST", "/system/php/x/extensions", map[string]any{"name": "solr", "installed": true})
	a.as(auth.RoleDeveloper).want(403, "forbidden", "GET", "/system/php/8.4/extensions", nil)
}
