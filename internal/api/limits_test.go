package api

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"bulwarkcp/internal/auth"
)

// deadlines is a connection that remembers how long it may take to send the body.
type deadlines struct {
	*httptest.ResponseRecorder
	read time.Time
}

func (d *deadlines) SetReadDeadline(t time.Time) error { d.read = t; return nil }

// visit is a request from the internet, or from this server when ip is empty.
func (a *testAPI) visit(ip, path, body string) *deadlines {
	r := httptest.NewRequest(http.MethodPost, "http://localhost:8443/api"+path, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	if ip != "" {
		r = r.WithContext(context.WithValue(r.Context(), trustKey{}, true))
		r.Header.Set("X-Real-IP", ip)
		r.Header.Set("X-Forwarded-Proto", "https")
	}
	w := &deadlines{ResponseRecorder: httptest.NewRecorder()}
	a.h.ServeHTTP(w, r)
	return w
}

func TestFloodOfWebhooksKeepsNobodyOut(t *testing.T) {
	a := newTestAPI(t)
	owner := a.as(auth.RoleOwner)
	login := fmt.Sprintf(`{"email":%q,"password":%q}`, owner.user.Email, testPassword)
	for i := range hooksPerMinute { // a customer's whole /64 is one source
		if w := a.visit(fmt.Sprintf("2001:db8::%x", i+1), "/hooks/1", "{}"); w.Code != 401 {
			t.Fatalf("call %d: %d %s", i, w.Code, w.Body)
		}
	}
	if w := a.visit("2001:db8::ffff", "/hooks/1", "{}"); w.Code != 429 {
		t.Errorf("another address of the same source: %d", w.Code)
	}
	if w := a.visit("2001:db8:0:1::1", "/hooks/1", "{}"); w.Code != 401 {
		t.Errorf("another source: %d", w.Code)
	}
	for i := range limiterKeys + 1 {
		a.hooks.allow(fmt.Sprint("x", i), 1)
	}
	if w := a.visit("2001:db8:0:2::1", "/hooks/1", "{}"); w.Code != 429 {
		t.Fatalf("the list of sources has no end: %d", w.Code)
	}
	if w := a.visit("2001:db8::1", "/login", login); w.Code != 200 {
		t.Errorf("sign-in after many webhooks: %d %s", w.Code, w.Body)
	}

	for i := range limiterKeys + 1 { // sign-ins from everywhere
		a.sources.allow(fmt.Sprint("x", i), 1)
	}
	if w := a.visit("", "/login", login); w.Code != 200 {
		t.Errorf("sign-in through a tunnel: %d %s", w.Code, w.Body)
	}
	owner.want(200, "", "POST", "/reauth", map[string]string{"password": testPassword})
}

func TestSlowWebhooksHoldNobodyUp(t *testing.T) {
	a := newTestAPI(t)
	big := strings.Repeat("x", smallBody+1)
	a.slots.localHook <- struct{}{} // taken by a slow sender on this server
	started := time.Now()
	w := a.visit("203.0.113.1", "/hooks/1", big)
	if w.Code != 401 || time.Since(started) > slotWait/2 {
		t.Errorf("a webhook from the internet: %d after %s", w.Code, time.Since(started))
	}
	if left := w.read.Sub(started); left <= 0 || left > hookTime+time.Second {
		t.Errorf("a webhook has %s to send its body", left)
	}
	if len(a.slots.hook) != 0 {
		t.Error("the slot was not given back")
	}
	if w := a.visit("203.0.113.1", "/login", `{}`); !w.read.IsZero() {
		t.Error("a person got the deadline of a webhook")
	}
	stacks := permissions["CreateStack"]
	if s := a.slots.of(stacks, false); s == a.slots.hook || s == a.slots.localHook {
		t.Error("people share their slots with webhooks")
	}
}
