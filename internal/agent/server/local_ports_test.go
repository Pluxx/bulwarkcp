package server

import (
	"reflect"
	"slices"
	"testing"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/render"
)

const testPasswd = `root:x:0:0:root:/root:/bin/bash
www-data:x:33:33:www-data:/var/www:/usr/sbin/nologin
s_shop:x:1001:1001::/srv/sites/shop:/usr/sbin/nologin
s_miller:x:1002:1002:Sam Miller:/home/s_miller:/bin/bash
c_game:x:70000:70000:BulwarkCP stack:/srv/stacks/game:/usr/sbin/nologin
c_shop:x:1004:1004::/srv/sites/shop:/bin/bash
s_x:x:1005:1005::/srv/sites/shop:/bin/bash
`

func TestParseTenants(t *testing.T) {
	const subuid = "s_miller:100000:65536\nc_game:100000000:65536\n70000:200000000:10\nc_game:1000:5\nc_game:x:y\nbroken\n"
	got, err := parseTenants(testPasswd, subuid)
	want := []tenant{
		{name: "s_shop", uid: 1001},
		{name: "c_game", stack: true, uid: 70000, extra: []render.UIDRange{{First: 100000000, Last: 100065535}, {First: 200000000, Last: 200000009}}},
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, %v", got, err)
	}
	if !got[1].has(100000500) || got[1].has(100065536) || got[0].has(70000) {
		t.Error("a process counts for the wrong tenant")
	}
	for _, uid := range []string{"0", "", "-1", "x"} {
		if got, err := parseTenants("s_shop:x:"+uid+":1::/srv/sites/shop:/x\n", ""); err == nil {
			t.Errorf("user ID %q was accepted: %+v", uid, got)
		}
	}
}

func TestPortClaims(t *testing.T) {
	claims := portClaims{"s_shop": {{Protocol: "tcp", Port: 3000}}, "c_game": {{Protocol: "udp", Port: 9000}, {Protocol: "tcp", Port: 9001}}}
	for _, c := range []struct {
		user, protocol string
		port           int
		ok             bool
	}{
		{"s_shop", "tcp", 3000, true}, {"s_other", "tcp", 3000, false}, {"c_game", "tcp", 3000, false}, {"s_other", "tcp", 9000, true},
		{"c_other", "udp", 9000, false}, {"c_shop", "tcp", 3000, false}, {"s_shop", "tcp", 5432, false}, {"c_game", "udp", 8443, false}, {"s_shop", "tcp", 17422, false}, {"s_other", "tcp", 8080, true},
	} {
		if err := claims.check(c.user, []publishedPort{{Protocol: "tcp", Port: 4000}, {Protocol: c.protocol, Port: c.port}}); (err == nil) != c.ok {
			t.Errorf("%+v: %v", c, err)
		}
	}
	if got := sitePorts(ops.Site{Kind: "proxy", Port: 9001}); got != nil {
		t.Errorf("a proxy owns %v", got)
	}
	got := joinPortLists([]publishedPort{{Protocol: "tcp", Port: 1}}, []publishedPort{{Protocol: "tcp", Port: 1}, {Protocol: "udp", Port: 1}})
	if !slices.Equal(got, []publishedPort{{Protocol: "tcp", Port: 1}, {Protocol: "udp", Port: 1}}) {
		t.Errorf("joined: %v", got)
	}
}

func TestLocalPorts(t *testing.T) {
	all, err := parseTenants(testPasswd, "c_game:100000000:65536\n")
	if err != nil {
		t.Fatal(err)
	}
	claims := portClaims{"s_shop": {{Protocol: "tcp", Port: 8080}, {Protocol: "tcp", Port: 3306}, {Protocol: "tcp", Port: 17422}, {Protocol: "tcp", Port: 2222}}, "s_gone": {{Protocol: "tcp", Port: 3000}}}
	got := localPorts(claims, all, []int{2222}, 0)
	want := render.LocalPorts{
		Sites:  []render.UIDRange{{First: 1001, Last: 1001}},
		Stacks: []render.UIDRange{{First: 70000, Last: 70000}, {First: 100000000, Last: 100065535}},
		Ports:  []render.OwnedPort{{UID: 1001, Protocol: "tcp", Port: 8080}},
		SSH:    []int{2222},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v", got)
	}
}
