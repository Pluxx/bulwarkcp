package server

import (
	"errors"
	"fmt"
	"net"
	"syscall"
	"testing"

	"bulwarkcp/internal/agent/proto"
)

func TestFullSiteGetsAClearAnswer(t *testing.T) {
	for name, c := range map[string]struct {
		err  error
		code string
	}{
		"own write":     {fmt.Errorf("write x: %w", syscall.EDQUOT), "conflict"},
		"from a helper": {proto.Errorf("failed", "write /srv/sites/shop/app/x: disk quota exceeded"), "conflict"},
		"git":           {errors.New("git failed (exit 128): fatal: write error: Disk quota exceeded"), "conflict"},
		"npm":           {errors.New("npm failed (exit 1): npm error code EDQUOT"), "conflict"},
		"disk full":     {syscall.ENOSPC, "failed"},
	} {
		here, there := net.Pipe()
		go func() { reply(there, nil, c.err); there.Close() }()
		var r proto.Response
		err := proto.Read(here, &r)
		if err != nil || r.Error == nil || r.Error.Code != c.code || (r.Error.Message == siteFull) != (c.code == "conflict") {
			t.Errorf("%s: %+v %v", name, r.Error, err)
		}
	}
}

func TestRaisedLimitHasABound(t *testing.T) {
	const mb = 1 << 20
	for name, c := range map[string]struct {
		r    raise
		want int64
	}{
		"below its limit":        {raise{base: 100, used: 10, extra: 30}, 130},
		"at its limit":           {raise{base: 100, used: 100, extra: 30}, 130},
		"above, as it was lower": {raise{base: 100, used: 120, extra: 30}, 150},
		"filled earlier raises":  {raise{base: 100, used: 900, extra: 30}, 160},
	} {
		c.r.base, c.r.used, c.r.extra = c.r.base*mb, c.r.used*mb, c.r.extra*mb
		if got := c.r.limit(); got != c.want*mb {
			t.Errorf("%s: %d MB", name, got/mb)
		}
	}
}
