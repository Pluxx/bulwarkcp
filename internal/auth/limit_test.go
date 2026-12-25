package auth

import (
	"testing"

	"bulwarkcp/internal/store/db"
)

func TestLimits(t *testing.T) {
	owner := &Principal{User: db.User{Role: "owner"}}
	dev := &Principal{User: db.User{Role: "developer"}, sites: map[int64]bool{1: true, 2: true}}
	viewer := &Principal{User: db.User{Role: "viewer"}, sites: map[int64]bool{2: true, 3: true}}
	for name, c := range map[string]struct {
		p     *Principal
		role  Role
		sites [4]bool // access to site 0, 1, 2, 3
	}{
		"owner limited":        {owner.Limited([]int64{1}), RoleDeveloper, [4]bool{1: true}},
		"owner without sites":  {owner.Limited(nil), RoleDeveloper, [4]bool{}},
		"no new sites":         {dev.Limited([]int64{2, 3}), RoleDeveloper, [4]bool{2: true}},
		"viewer stays viewer":  {viewer.Limited([]int64{3}), RoleViewer, [4]bool{3: true}},
		"owner within dev":     {owner.Within(dev), RoleDeveloper, [4]bool{1: true, 2: true}},
		"dev within owner":     {dev.Within(owner), RoleDeveloper, [4]bool{1: true, 2: true}},
		"dev within viewer":    {dev.Within(viewer), RoleViewer, [4]bool{2: true}},
		"viewer within dev":    {viewer.Within(dev), RoleViewer, [4]bool{2: true}},
		"limited within owner": {owner.Limited([]int64{1}).Within(owner), RoleDeveloper, [4]bool{1: true}},
	} {
		if c.p.Role() != c.role || c.p.AllSites() {
			t.Errorf("%s: role %s", name, c.p.Role())
		}
		for id, want := range c.sites {
			if c.p.CanSite(int64(id)) != want {
				t.Errorf("%s: site %d: %v", name, id, !want)
			}
		}
	}
	agent := int64(1)
	for name, c := range map[string]struct {
		p    *Principal
		want bool
	}{
		"owner": {owner, false}, "developer": {dev, false}, "limited": {owner.Limited([]int64{1}), true}, "limited, approved": {owner.Limited(nil).Within(owner), true},
		"agent": {&Principal{User: dev.User, Token: &db.ApiToken{AgentID: &agent}}, true}, "own token": {&Principal{User: dev.User, Token: &db.ApiToken{}}, false},
	} {
		if c.p.Restricted() != c.want {
			t.Errorf("%s: restricted %v", name, !c.want)
		}
	}
	if !owner.AllSites() || !dev.CanSite(1) {
		t.Error("the original changed")
	}
}
