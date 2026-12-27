package server

import (
	"slices"
	"testing"
	"time"

	"bulwarkcp/internal/agent/ops"
)

func TestWorkerUnits(t *testing.T) {
	site := ops.Site{Name: "shop", Kind: "static", Workers: []ops.Worker{{Name: "queue", Command: []string{"./run"}, Count: 2}, {Name: "mail", Command: []string{"sh"}, Count: 1}}}
	want := []string{"bulwarkcp-site-shop-worker-queue@1.service", "bulwarkcp-site-shop-worker-queue@2.service", "bulwarkcp-site-shop-worker-mail@1.service"}
	if got := workerUnits(site); !slices.Equal(got, want) {
		t.Errorf("got %v", got)
	}
	planned, err := planWorkers(site)
	if err != nil || len(planned) != 2 || planned[0].Exec[0] != "/srv/sites/shop/app/run" {
		t.Errorf("planned %+v: %v", planned, err)
	}
	for name, change := range map[string]func(*ops.Site){"suspended": func(s *ops.Site) { s.Suspended = true }, "maintenance": func(s *ops.Site) { s.Maintenance = true }} {
		off := site
		off.Workers = []ops.Worker{{Name: "gone", Command: []string{"no-such-program"}, Count: 1}} // must not hold up the suspension either
		change(&off)
		if planned, err := planWorkers(off); err != nil || len(planned)+len(workerUnits(off)) != 0 {
			t.Errorf("%s: workers run: %v %v", name, planned, err)
		}
	}
	for _, command := range []string{"no-such-program", "../../other/app/run", "/bin/sh", "/srv/sites/other/app/run"} {
		site.Workers = []ops.Worker{{Name: "queue", Command: []string{command}, Count: 1}}
		if _, err := planWorkers(site); err == nil {
			t.Errorf("%s was accepted", command)
		}
	}
}

func TestIsSteady(t *testing.T) {
	now := time.Unix(1000, 0)
	for name, c := range map[string]struct {
		state map[string]string
		want  bool
	}{
		"runs":         {map[string]string{"ActiveState": "active", "ActiveEnterTimestamp": "@970", "NRestarts": "3"}, true},
		"just started": {map[string]string{"ActiveState": "active", "ActiveEnterTimestamp": "@971", "NRestarts": "3"}, false},
		"waits":        {map[string]string{"ActiveState": "activating", "ActiveEnterTimestamp": "@100", "NRestarts": "3"}, false},
		"never ended":  {map[string]string{"ActiveState": "active", "ActiveEnterTimestamp": "@100", "NRestarts": "0"}, false},
		"gone":         {nil, false},
	} {
		if got := isSteady(c.state, now); got != c.want {
			t.Errorf("%s: %v", name, got)
		}
	}
}
