package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/auth"
	"bulwarkcp/internal/jobs"
	"bulwarkcp/internal/store/db"
)

const vpnServerKey = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="

func newVPNAPI(t *testing.T) (*testAPI, *systemAgent) {
	t.Helper()
	a, agent := newSystemAPI(t)
	agent.set("vpn.status", ops.VpnStatusOut{
		Up: true, Network: "10.77.0.0/24", PublicKey: vpnServerKey, Addresses: []string{"1.2.3.4"}, Warnings: []string{"port_closed"},
		Devices: []ops.VPNPeer{{Host: 2, HandshakeAt: 99, Received: 5, Sent: 6}},
	})
	for key, value := range map[string]string{"feature.vpn": "1", "vpn_network": "10.77.0.0/24", jobs.SettingHostname: "panel.example.com", "panel_applied": `{"hostname":"panel.example.com","certificate":"p"}`} {
		a.setting(key, value)
	}
	return a, agent
}

func (a *testAPI) setting(key, value string) {
	a.t.Helper()
	if err := a.Store.SetSetting(a.t.Context(), db.SetSettingParams{Key: key, Value: value}); err != nil {
		a.t.Fatal(err)
	}
}

// through sends a request that nginx got from this address.
func (p *person) through(ip, method, path string, body any) *httptest.ResponseRecorder {
	raw, _ := json.Marshal(body)
	r := httptest.NewRequest(method, "https://panel.example.com/api"+path, strings.NewReader(string(raw)))
	r = r.WithContext(context.WithValue(r.Context(), trustKey{}, true))
	for k, v := range map[string]string{"Content-Type": "application/json", "X-Real-IP": ip, "X-Forwarded-Proto": "https", "X-CSRF-Token": p.csrf} {
		r.Header.Set(k, v)
	}
	r.AddCookie(&http.Cookie{Name: auth.CookieName(true), Value: p.cookie.Value})
	w := httptest.NewRecorder()
	p.api.h.ServeHTTP(w, r)
	return w
}

func TestVPNDevices(t *testing.T) {
	a, _ := newVPNAPI(t)
	owner, admin := a.as(auth.RoleOwner), a.as(auth.RoleAdmin)
	phone := map[string]any{"name": "Phone", "everything": false}
	admin.want(403, "", "POST", "/vpn/devices", phone)
	owner.want(422, "invalid", "POST", "/vpn/devices", map[string]any{"name": " ", "everything": false})
	owner.want(422, "invalid", "POST", "/vpn/devices", map[string]any{"name": "a\nPostUp = b", "everything": false})
	owner.want(422, "invalid", "POST", "/vpn/devices", map[string]any{"name": "Phone", "everything": true}) // the switch is off
	w := owner.do("POST", "/vpn/devices", phone)
	if w.Code != 201 || !strings.Contains(w.Header().Get("Cache-Control"), "no-store") {
		t.Fatal(w.Code, w.Header(), w.Body)
	}
	var added struct {
		ID     int64  `json:"id"`
		JobID  int64  `json:"job_id"`
		Config string `json:"config"`
		QR     string `json:"qr_svg"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &added); err != nil {
		t.Fatal(err)
	}
	for _, line := range []string{"Address = 10.77.0.2/32, ", "PublicKey = " + vpnServerKey, "AllowedIPs = 10.77.0.1/32, 1.2.3.4/32\n", "Endpoint = panel.example.com:51820\n"} {
		if !strings.Contains(added.Config, line) {
			t.Errorf("%q is missing in\n%s", line, added.Config)
		}
	}
	if strings.Contains(added.Config, "Phone") || strings.Contains(added.Config, "DNS") || !strings.HasPrefix(added.QR, "<svg") || added.JobID == 0 {
		t.Error(added.Config, added.QR)
	}
	private := strings.TrimSpace(strings.SplitN(strings.SplitN(added.Config, "PrivateKey = ", 2)[1], "\n", 2)[0])
	preshared := strings.TrimSpace(strings.SplitN(strings.SplitN(added.Config, "PresharedKey = ", 2)[1], "\n", 2)[0])
	a.nowhere(private, preshared)

	got := admin.want(200, "", "GET", "/vpn", nil)
	device := got["devices"].([]any)[0].(map[string]any)
	if device["address"] != "10.77.0.2" || device["handshake_at"] != float64(99) || got["current"] != float64(0) || got["endpoint"] != "panel.example.com" || got["up"] != true {
		t.Error(got)
	}
	a.as(auth.RoleDeveloper).want(403, "", "GET", "/vpn", nil)
	laptop := owner.want(201, "", "POST", "/vpn/devices", map[string]any{"name": "Laptop", "everything": false})
	if !strings.Contains(laptop["config"].(string), "10.77.0.3/32") {
		t.Error("two devices share an address")
	}
	path := "/vpn/devices/" + strconv.FormatInt(added.ID, 10)
	admin.want(403, "", "DELETE", path, nil)
	owner.want(404, "", "DELETE", "/vpn/devices/999", nil)
	owner.want(202, "", "DELETE", path, nil)
}

// nowhere: neither key may be readable in any table.
func (a *testAPI) nowhere(secrets ...string) {
	a.t.Helper()
	rows, err := a.Store.DB.QueryContext(a.t.Context(), "SELECT name FROM sqlite_master WHERE type = 'table'")
	if err != nil {
		a.t.Fatal(err)
	}
	defer rows.Close()
	var tables []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			a.t.Fatal(err)
		}
		tables = append(tables, name)
	}
	if err := rows.Err(); err != nil {
		a.t.Fatal(err)
	}
	for _, table := range tables {
		text := a.dump(table)
		for _, secret := range secrets {
			if strings.Contains(text, secret) {
				a.t.Errorf("a key is readable in %s", table)
			}
		}
	}
}

func (a *testAPI) dump(table string) string {
	a.t.Helper()
	rows, err := a.Store.DB.QueryContext(a.t.Context(), `SELECT * FROM "`+table+`"`)
	if err != nil {
		a.t.Fatal(err)
	}
	defer rows.Close()
	columns, err := rows.Columns()
	if err != nil {
		a.t.Fatal(err)
	}
	var b strings.Builder
	for rows.Next() {
		values, into := make([][]byte, len(columns)), make([]any, len(columns))
		for i := range values {
			into[i] = &values[i]
		}
		if err := rows.Scan(into...); err != nil {
			a.t.Fatal(err)
		}
		for _, v := range values {
			b.Write(v)
			b.WriteByte('\n')
		}
	}
	if err := rows.Err(); err != nil {
		a.t.Fatal(err)
	}
	return b.String()
}

func TestVPNHasALimit(t *testing.T) {
	a, _ := newVPNAPI(t)
	owner := a.as(auth.RoleOwner)
	for host := int64(2); host <= 51; host++ {
		if _, err := a.Store.AddVpnDevice(t.Context(), db.AddVpnDeviceParams{Name: "x", PublicKey: strconv.FormatInt(host, 10), PresharedEnc: []byte{1}, Host: host}); err != nil {
			t.Fatal(err)
		}
	}
	owner.want(409, "too_many", "POST", "/vpn/devices", map[string]any{"name": "one more", "everything": false})
}

func TestVPNSettings(t *testing.T) {
	a, _ := newVPNAPI(t)
	owner := a.as(auth.RoleOwner)
	body := func(change map[string]any) map[string]any {
		in := map[string]any{"port": 51820, "internet": true, "panel": true, "dns": "9.9.9.9", "endpoint": "panel.example.com"}
		for k, v := range change {
			in[k] = v
		}
		return in
	}
	for name, change := range map[string]map[string]any{
		"low port": {"port": 443}, "port of a service": {"port": 3306}, "private DNS": {"dns": "10.0.0.1"}, "DNS with more": {"dns": "9.9.9.9\nPostUp = x"},
		"endpoint with a port": {"endpoint": "a.example.com:1"}, "endpoint with more": {"endpoint": "a.example.com\nPostUp = x"},
	} {
		if w := owner.do("PUT", "/vpn", body(change)); w.Code != 422 {
			t.Error(name, w.Code, w.Body)
		}
	}
	a.as(auth.RoleAdmin).want(403, "", "PUT", "/vpn", body(nil))
	owner.want(202, "", "PUT", "/vpn", body(map[string]any{"endpoint": ""}))
	owner.want(202, "", "PUT", "/vpn", body(nil))
	a.setting("feature.vpn", "0")
	owner.want(403, "feature_off", "PUT", "/vpn", body(nil))
	owner.want(403, "feature_off", "GET", "/vpn", nil)
}

func TestVPNEndpoint(t *testing.T) {
	a, agent := newVPNAPI(t)
	owner := a.as(auth.RoleOwner)
	shown := func() any { return owner.want(200, "", "GET", "/vpn", nil)["endpoint"] }
	if got := shown(); got != "panel.example.com" {
		t.Error("published:", got)
	}
	a.setting("panel_applied", "")
	if got := shown(); got != "1.2.3.4" {
		t.Error("not published:", got)
	}
	// What the page got as the standard and sends back stays the standard.
	for entered, want := range map[string]string{"1.2.3.4": "", "vpn.example.com": "vpn.example.com"} {
		if got, err := a.ownEndpoint(asOwner(owner), entered); err != nil || got != want {
			t.Errorf("%q: %q %v", entered, got, err)
		}
	}
	agent.set("vpn.status", ops.VpnStatusOut{Up: true, Network: "10.77.0.0/24", PublicKey: vpnServerKey})
	if got := shown(); got != "" {
		t.Error("nothing known:", got)
	}
	settings := map[string]any{"port": 51999, "internet": true, "panel": false, "dns": "9.9.9.9", "endpoint": ""}
	owner.want(202, "", "PUT", "/vpn", settings)
	owner.want(409, "no_endpoint", "POST", "/vpn/devices", map[string]any{"name": "Phone", "everything": false})
	a.setting("vpn_endpoint", "vpn.example.com")
	if got := shown(); got != "vpn.example.com" {
		t.Error("entered:", got)
	}
}

func asOwner(p *person) context.Context {
	return context.WithValue(p.api.t.Context(), ctxKey{}, &request{who: &auth.Principal{User: p.user}, detail: map[string]any{}})
}

// ADR 052, decision 12.
func TestVPNKeepsPeopleIn(t *testing.T) {
	a, _ := newVPNAPI(t)
	a.setting("vpn_panel", "1")
	owner := a.as(auth.RoleOwner)
	ids := map[int64]string{}
	for _, host := range []int64{2, 3} {
		id, err := a.Store.AddVpnDevice(t.Context(), db.AddVpnDeviceParams{Name: "d", PublicKey: strconv.FormatInt(host, 10), PresharedEnc: []byte{1}, Host: host})
		if err != nil {
			t.Fatal(err)
		}
		ids[host] = strconv.FormatInt(id, 10)
	}
	settings := func(port int, panel bool) map[string]any {
		return map[string]any{"port": port, "internet": false, "panel": panel, "dns": "9.9.9.9", "endpoint": "panel.example.com"}
	}
	const inside, outside = "10.77.0.2", "203.0.113.7"
	for _, c := range []struct {
		name, ip, method, path string
		body                   any
		want                   int
	}{
		{"its own device", inside, "DELETE", "/vpn/devices/" + ids[2], nil, 409},
		{"the feature", inside, "PUT", "/features/vpn", map[string]any{"enabled": false}, 409},
		{"another port", inside, "PUT", "/vpn", settings(51999, true), 409},
		{"no panel", inside, "PUT", "/vpn", settings(51820, false), 409},
		{"nothing that cuts", inside, "PUT", "/vpn", settings(51820, true), 202},
		{"another device", inside, "DELETE", "/vpn/devices/" + ids[3], nil, 202},
		{"from outside", outside, "PUT", "/vpn", settings(51999, false), 202},
		{"the device from outside", outside, "DELETE", "/vpn/devices/" + ids[2], nil, 202},
		{"the feature from outside", outside, "PUT", "/features/vpn", map[string]any{"enabled": false}, 202},
	} {
		w := owner.through(c.ip, c.method, c.path, c.body)
		if w.Code != c.want || c.want == 409 && !strings.Contains(w.Body.String(), "through_vpn") {
			t.Errorf("%s: %d %s", c.name, w.Code, w.Body)
		}
	}
	w := owner.through(inside, "GET", "/vpn", nil)
	if !strings.Contains(w.Body.String(), `"current":`+ids[2]) {
		t.Error(w.Body)
	}
}

func TestPanelSettingsThroughVPN(t *testing.T) {
	a, _ := newVPNAPI(t)
	a.setting("vpn_panel", "1")
	owner := a.as(auth.RoleOwner)
	const inside = "10.77.0.2"
	var settings map[string]any
	if err := json.Unmarshal(owner.through(inside, "GET", "/settings", nil).Body.Bytes(), &settings); err != nil {
		t.Fatal(err)
	}
	put := func(ip string, networks ...string) (int, string) {
		settings["panel_ips"] = networks
		w := owner.through(ip, "PUT", "/settings", settings)
		return w.Code, w.Body.String()
	}
	if code, body := put(inside, "203.0.113.7"); code >= 300 {
		t.Error("a device can't change the settings:", code, body)
	}
	for _, network := range []string{"10.77.0.2", "10.77.0.0/24"} {
		if code, body := put("203.0.113.7", "203.0.113.7", network); code != 422 || !strings.Contains(body, "belongs to the VPN") {
			t.Error(network, code, body)
		}
	}
	a.setting("vpn_panel", "0")
	if code, body := put(inside, "203.0.113.7"); code != 422 {
		t.Error("the way of this device is closed already:", code, body)
	}
	if code, body := put(inside, "203.0.113.7", "10.0.0.0/8"); code != 422 {
		t.Error("a larger network doesn't open the panel for a device:", code, body)
	}
	if code, _ := put("198.51.100.9", "203.0.113.7"); code != 422 {
		t.Error("a stranger to the list locks themselves out:", code)
	}
}

// A server in a cloud network has only private addresses, and the provider maps a public one to it.
func TestVPNBehindNAT(t *testing.T) {
	a, agent := newVPNAPI(t)
	agent.set("vpn.status", ops.VpnStatusOut{Up: true, Network: "10.77.0.0/24", PublicKey: vpnServerKey})
	owner := a.as(auth.RoleOwner)
	if got := fmt.Sprint(owner.want(200, "", "GET", "/vpn", nil)["warnings"]); !strings.Contains(got, "address_unknown") {
		t.Error("nobody says that the panel can't be reached:", got)
	}
	a.setting(jobs.SettingLookUpAddress, "1")
	a.setting("looked_up_ip", "9.9.9.10")
	if got := fmt.Sprint(owner.want(200, "", "GET", "/vpn", nil)["warnings"]); !strings.Contains(got, "address_unknown") {
		t.Error("a looked-up address isn't mapped:", got)
	}
	a.setting(jobs.SettingServerIPs, `["10.0.0.5","9.9.9.10","2a01:4f8::1"]`)
	if got := fmt.Sprint(owner.want(200, "", "GET", "/vpn", nil)["warnings"]); strings.Contains(got, "address_unknown") {
		t.Error(got)
	}
	agent.set("vpn.status", ops.VpnStatusOut{Up: true, Network: "10.77.0.0/24", PublicKey: vpnServerKey, Mapped: []string{"9.9.9.10"}})
	if got := fmt.Sprint(owner.want(200, "", "GET", "/vpn", nil)["mapped"]); got != "[9.9.9.10]" {
		t.Error("the page can't name the address:", got)
	}
	if got := owner.want(201, "", "POST", "/vpn/devices", map[string]any{"name": "Phone", "everything": false})["config"].(string); !strings.Contains(got, "AllowedIPs = 10.77.0.1/32, 9.9.9.10/32\n") {
		t.Error("the way to the panel leads past the VPN:", got)
	}
}

func TestAddressesOfTheServerReachTheVPN(t *testing.T) {
	a, _ := newVPNAPI(t)
	owner := a.as(auth.RoleOwner)
	settings := owner.want(200, "", "GET", "/settings", nil)
	settings["panel_ips"] = []string{"203.0.113.0/24"}
	put := func(want int, addresses ...string) {
		t.Helper()
		settings["server_ips"] = append([]string{}, addresses...) // null would keep them
		owner.want(200, "", "PUT", "/settings", settings)
		if got := queued(t, a, "vpn.apply"); got != want {
			t.Errorf("%v: %d jobs, want %d", addresses, got, want)
		}
	}
	put(1, "9.9.9.10")
	put(1, "9.9.9.10")
	put(1, "9.9.9.10", "2a01:4f8::1")
	put(2)
	a.setting("feature.vpn", "0")
	put(2, "9.9.9.10")
}

func TestSSHNeverOnlyThroughVPN(t *testing.T) {
	a, agent := newVPNAPI(t)
	agent.set("firewall.show", map[string]any{"ruleset": "", "pending": false})
	owner := a.as(auth.RoleOwner)
	rule := map[string]any{"port": 22, "port_end": 22, "protocol": "tcp", "sources": []string{"10.77.0.0/24"}, "rate_per_minute": 0, "comment": "", "enabled": true}
	owner.want(200, "", "POST", "/firewall/rules", rule)
	if got := owner.want(200, "", "GET", "/firewall", nil); !strings.Contains(toJSON(got["warnings"]), "nobody gets back in") {
		t.Error(got["warnings"])
	}
	owner.want(409, "only_vpn", "POST", "/firewall/apply", nil)
	if agent.count("firewall.apply") != 0 {
		t.Error("the rules were loaded")
	}
	rule["sources"] = []string{"203.0.113.7"}
	owner.want(200, "", "POST", "/firewall/rules", rule)
	owner.want(200, "", "POST", "/firewall/apply", nil)
}
