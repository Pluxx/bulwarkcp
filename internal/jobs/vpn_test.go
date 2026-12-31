package jobs

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"net/netip"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/features"
	"bulwarkcp/internal/panelrestore"
	"bulwarkcp/internal/store/db"
	"bulwarkcp/internal/vpn"
)

func vpnRun(t *testing.T) (*Run, *opsAgent) {
	t.Helper()
	r, agent := newRun(t)
	agent.on("vpn.apply", func(map[string]any) (any, error) {
		return ops.VpnApplyOut{Network: "10.77.0.0/24", Warnings: []string{}}, nil
	})
	setJSON(t, r, "panel_applied", `{"hostname":"panel.example.com","certificate":"panel","allow_ips":["203.0.113.7"]}`)
	return r, agent
}

func wgKey(name string) string {
	sum := sha256.Sum256([]byte(name))
	return base64.StdEncoding.EncodeToString(sum[:])
}

func setJSON(t *testing.T, r *Run, key, value string) {
	t.Helper()
	if err := r.Store.SetSetting(t.Context(), db.SetSettingParams{Key: key, Value: value}); err != nil {
		t.Fatal(err)
	}
}

func addDevice(t *testing.T, r *Run, name string, host int64) int64 {
	t.Helper()
	id, err := r.Store.AddVpnDevice(t.Context(), db.AddVpnDeviceParams{Name: name, PublicKey: wgKey(name), PresharedEnc: r.Box.Seal(VPNKeyLabel(wgKey(name)), []byte(wgKey("secret-"+name))), Host: host, Everything: 1})
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func (a *opsAgent) order(ops ...string) (out []string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, c := range a.calls {
		if slices.Contains(ops, c.Op) {
			out = append(out, c.Op)
		}
	}
	return out
}

func TestVPNSwitchedOnAndOff(t *testing.T) {
	r, agent := vpnRun(t)
	ctx := t.Context()
	addDevice(t, r, "phone", 2)
	setJSON(t, r, settingVPNPanel, "1")
	if err := switchFeature(ctx, r, FeatureArgs{Name: vpnFeature, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if got := agent.order("component.install", "vpn.apply", "panel.expose"); !slices.Equal(got, []string{"component.install", "vpn.apply", "panel.expose"}) {
		t.Error("on:", got)
	}
	if flags := agent.inputs("panel.expose", "vpn"); len(flags) != 1 || flags[0] != true {
		t.Error("the panel isn't open for devices:", flags)
	}
	if list := agent.inputs("panel.expose", "allow_ips"); len(list) != 1 || len(list[0].([]any)) != 1 {
		t.Error("the list of addresses changed:", list)
	}
	if port, err := VPNPort(ctx, r.Store.Queries); err != nil || port != vpn.DefaultPort {
		t.Error(port, err)
	}
	if err := switchFeature(ctx, r, FeatureArgs{Name: vpnFeature}); err != nil {
		t.Fatal(err)
	}
	if got := agent.order("panel.expose", "vpn.remove"); !slices.Equal(got, []string{"panel.expose", "panel.expose", "vpn.remove"}) {
		t.Error("off:", got)
	}
	if p, err := AppliedPanel(ctx, r.Store); err != nil || p.VPN || p.Hostname == "" {
		t.Error(p, err)
	}
	if rows, err := r.Store.ListVpnDevices(ctx); err != nil || len(rows) != 1 {
		t.Error("the devices are gone:", err)
	}
	if !strings.Contains(strings.Join(r.lines, "\n"), "still work") {
		t.Error("nobody says that the key stays:", r.lines)
	}
}

func TestVPNStaysOnWhenItCannotGo(t *testing.T) {
	r, agent := vpnRun(t)
	if err := switchOn(t.Context(), r, vpnFeature); err != nil {
		t.Fatal(err)
	}
	agent.on("vpn.remove", func(map[string]any) (any, error) { return nil, proto.Errorf("failed", "busy") })
	if err := switchOff(t.Context(), r, vpnFeature); err == nil || !features.Enabled(t.Context(), r.Store, vpnFeature) {
		t.Error("shown as off, although it is up:", err)
	}
}

func TestVPNFindsAFreePort(t *testing.T) {
	r, agent := vpnRun(t)
	taken := func(in map[string]any) (any, error) {
		if in["port"].(float64) < 51822 {
			return nil, proto.Errorf("port_taken", "taken")
		}
		return ops.VpnApplyOut{Network: "10.77.0.0/24"}, nil
	}
	agent.on("vpn.apply", taken)
	if err := switchOn(t.Context(), r, vpnFeature); err != nil {
		t.Fatal(err)
	}
	if port, _ := VPNPort(t.Context(), r.Store.Queries); port != 51822 {
		t.Error(port)
	}
	// With a device its file names the port, so it stays.
	r, agent = vpnRun(t)
	agent.on("vpn.apply", taken)
	addDevice(t, r, "phone", 2)
	if err := switchOn(t.Context(), r, vpnFeature); err == nil || agent.count("vpn.apply") != 1 || features.Enabled(t.Context(), r.Store, vpnFeature) {
		t.Error(err, agent.count("vpn.apply"))
	}
}

func TestVPNDeviceIsDeletedOnlyWhenItIsOut(t *testing.T) {
	r, agent := vpnRun(t)
	ctx := t.Context()
	phone := addDevice(t, r, "phone", 2)
	addDevice(t, r, "laptop", 3)
	if err := changeVPN(ctx, r, VPNArgs{Remove: phone}); err == nil {
		t.Error("a job changed a VPN that is off")
	}
	if err := switchOn(ctx, r, vpnFeature); err != nil {
		t.Fatal(err)
	}
	agent.on("vpn.apply", func(map[string]any) (any, error) { return nil, errors.New("no") })
	if err := changeVPN(ctx, r, VPNArgs{Remove: phone}); err == nil {
		t.Error("no error")
	}
	if rows, _ := r.Store.ListVpnDevices(ctx); len(rows) != 2 {
		t.Error("a device that is still let in is missing in the list")
	}
	// It is out, although the rest doesn't work. That excuses no other change.
	agent.on("vpn.apply", func(map[string]any) (any, error) {
		return nil, proto.Errorf(ops.CodeOthersOut, "no way to the internet")
	})
	tablet := addDevice(t, r, "tablet", 4)
	if err := changeVPN(ctx, r, VPNArgs{}); err == nil {
		t.Error("a failed change passes for a deleted device")
	}
	if err := changeVPN(ctx, r, VPNArgs{Remove: tablet}); err != nil || !strings.Contains(strings.Join(r.lines, "\n"), "no way to the internet") {
		t.Error(err, r.lines)
	}
	if rows, _ := r.Store.ListVpnDevices(ctx); len(rows) != 2 {
		t.Error("a lost device stays in the list")
	}
	agent.on("vpn.apply", func(in map[string]any) (any, error) {
		if list := in["devices"].([]any); len(list) != 1 || list[0].(map[string]any)["preshared_key"] != wgKey("secret-laptop") {
			t.Error(list)
		}
		return ops.VpnApplyOut{Network: "10.77.0.0/24"}, nil
	})
	if err := changeVPN(ctx, r, VPNArgs{Remove: phone}); err != nil {
		t.Fatal(err)
	}
	if rows, _ := r.Store.ListVpnDevices(ctx); len(rows) != 1 || rows[0].Name != "laptop" {
		t.Error(rows)
	}
}

func TestVPNSettingsAreStoredAfterwards(t *testing.T) {
	r, agent := vpnRun(t)
	ctx := t.Context()
	if err := switchOn(ctx, r, vpnFeature); err != nil {
		t.Fatal(err)
	}
	next := VPNSettings{Port: 51999, Internet: true, Panel: true, DNS: "1.1.1.1", Endpoint: "vpn.example.com"}
	agent.on("vpn.apply", func(map[string]any) (any, error) { return nil, errors.New("no") })
	if err := changeVPN(ctx, r, VPNArgs{Settings: &next}); err == nil || agent.count("panel.expose") != 0 {
		t.Error("the panel was opened to a VPN that isn't there:", err)
	}
	if got, _ := ReadVPNSettings(ctx, r.Store.Queries); got.Port != vpn.DefaultPort || got.Panel {
		t.Error(got)
	}
	agent.on("vpn.apply", func(map[string]any) (any, error) { return ops.VpnApplyOut{Network: "10.77.0.0/24"}, nil })
	if err := changeVPN(ctx, r, VPNArgs{Settings: &next}); err != nil {
		t.Fatal(err)
	}
	if got, err := ReadVPNSettings(ctx, r.Store.Queries); err != nil || got != next {
		t.Error(got, err)
	}
	if p, _ := AppliedPanel(ctx, r.Store); !p.VPN {
		t.Error("the panel stays closed")
	}
	next.Panel = false
	agent.on("vpn.apply", func(map[string]any) (any, error) { return nil, errors.New("no") })
	if err := changeVPN(ctx, r, VPNArgs{Settings: &next}); err == nil {
		t.Error("no error")
	}
	if p, _ := AppliedPanel(ctx, r.Store); p.VPN {
		t.Error("the panel is still open, because something else failed")
	}
}

// A new address of the panel must not let devices in again while the VPN is being closed for them.
func TestPanelStaysClosedForTheVPN(t *testing.T) {
	r, agent := vpnRun(t)
	ctx := t.Context()
	setJSON(t, r, settingVPNPanel, "1")
	if err := switchOn(ctx, r, vpnFeature); err != nil {
		t.Fatal(err)
	}
	closing, goOn := make(chan struct{}), make(chan struct{})
	agent.on("vpn.apply", func(map[string]any) (any, error) {
		close(closing)
		<-goOn
		return ops.VpnApplyOut{Network: "10.77.0.0/24"}, nil
	})
	done := make(chan error, 2)
	go func() {
		done <- changeVPN(ctx, r, VPNArgs{Settings: &VPNSettings{Port: vpn.DefaultPort, DNS: vpn.DefaultDNS}})
	}()
	<-closing
	other := &Run{Deps: r.Deps}
	go func() {
		done <- exposeWanted(ctx, other, PanelTarget{Hostname: "panel.example.com", Certificate: "panel", AllowIPs: []string{"203.0.113.7"}})
	}()
	time.Sleep(50 * time.Millisecond) // for the second one to get as far as it can
	close(goOn)
	for range 2 {
		if err := <-done; err != nil {
			t.Error(err)
		}
	}
	flags := agent.inputs("panel.expose", "vpn")
	if last := flags[len(flags)-1]; last == true {
		t.Error("devices are let in again:", flags)
	}
}

func TestVPNKnowsMappedAddresses(t *testing.T) {
	r, agent := vpnRun(t)
	setJSON(t, r, SettingServerIPs, `["9.9.9.10","2a01:4f8::1","9.9.9.10","10.0.0.5"]`)
	if err := switchOn(t.Context(), r, vpnFeature); err != nil {
		t.Fatal(err)
	}
	if got := agent.inputs("vpn.apply", "addresses"); len(got) != 1 || !reflect.DeepEqual(got[0], []any{"9.9.9.10"}) {
		t.Error(got)
	}
	setJSON(t, r, SettingServerIPs, `[]`)
	setJSON(t, r, SettingLookUpAddress, "1")
	setJSON(t, r, settingLookedUpIP, "9.9.9.10")
	if got, err := VPNAddresses(t.Context(), r.Store); err != nil || len(got) != 0 {
		t.Error("nobody has checked that this one belongs here:", got, err)
	}
	if got := MappedForVPN([]string{"1.1.1.1", "1.1.1.2", "1.1.1.3", "1.1.1.4"}); len(got) != 3 {
		t.Error("more than the agent takes:", got)
	}
}

func TestInsideVPN(t *testing.T) {
	r, _ := vpnRun(t)
	ctx := t.Context()
	list := []string{"203.0.113.7", "10.0.0.0/8", "10.77.0.5"}
	if got, err := InsideVPN(ctx, r.Store.Queries, list); err != nil || got != "" {
		t.Error("without a VPN:", got, err)
	}
	addDevice(t, r, "phone", 2)
	if err := switchOn(ctx, r, vpnFeature); err != nil {
		t.Fatal(err)
	}
	if err := switchOff(ctx, r, vpnFeature); err != nil {
		t.Fatal(err)
	}
	if got, err := InsideVPN(ctx, r.Store.Queries, list); err != nil || got != "10.77.0.5" {
		t.Error("switched off for a while:", got, err)
	}
}

func TestVPNPortBelongsToIt(t *testing.T) {
	r, _ := vpnRun(t)
	ports := []StackPort{{Port: vpn.DefaultPort, Protocol: "tcp"}}
	if _, owner, err := PortOwner(t.Context(), r.Store.Queries, 0, ports); err != nil || owner != "" {
		t.Error("taken while it is off:", owner, err)
	}
	if err := switchOn(t.Context(), r, vpnFeature); err != nil {
		t.Fatal(err)
	}
	if _, owner, err := PortOwner(t.Context(), r.Store.Queries, 0, ports); err != nil || owner != vpn.Owner {
		t.Error(owner, err)
	}
}

func TestOnlyVPN(t *testing.T) {
	network := netip.MustParsePrefix("10.77.0.0/24")
	for list, want := range map[string]bool{
		"10.77.0.2": true, "10.77.0.0/24": true, "10.77.0.0/25,10.77.0.9": true, "": false, "10.77.0.2,203.0.113.7": false, "10.77.0.0/16": false, "0.0.0.0/0": false, "2001:db8::/32": false, "10.77.1.2": false,
	} {
		var sources []string
		if list != "" {
			sources = strings.Split(list, ",")
		}
		if OnlyVPN(sources, network) != want {
			t.Errorf("%q", list)
		}
	}
	if OnlyVPN([]string{"10.77.0.2"}, netip.Prefix{}) {
		t.Error("without a VPN")
	}
}

func TestFirstPublic(t *testing.T) {
	list := []netip.Addr{{}, netip.MustParseAddr("10.0.0.5"), netip.MustParseAddr("2a01:4f8::1"), netip.MustParseAddr("1.2.3.4"), netip.MustParseAddr("1.2.3.5")}
	if got := FirstPublic(list).String(); got != "1.2.3.4" {
		t.Error(got)
	}
	if got := FirstPublic(list[:3]).String(); got != "2a01:4f8::1" {
		t.Error(got)
	}
}

// The devices of the backup belong to the other server, whose key this one doesn't have.
func TestVPNOfThisServerSurvivesARestore(t *testing.T) {
	r, _ := newRun(t)
	m := newMove(t, r, panelrestore.Facts{})
	ctx := context.WithoutCancel(t.Context())
	addDevice(t, r, "theirs", 2)
	setJSON(t, r, settingVPNPort, "40000")
	setJSON(t, r, "feature.vpn", "1")
	_, err := m.Here.AddVpnDevice(ctx, db.AddVpnDeviceParams{Name: "ours", PublicKey: "ours", PresharedEnc: m.Here.Box.Seal(VPNKeyLabel("ours"), []byte("secret-ours")), Host: 2})
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Adapt(ctx); err != nil {
		t.Fatal(err)
	}
	list, err := vpnDevices(ctx, r.Deps, 0)
	if err != nil || len(list) != 1 || list[0].PublicKey != "ours" || list[0].PresharedKey != "secret-ours" {
		t.Error(list, err)
	}
	if port, err := r.Store.Setting(ctx, settingVPNPort); err != nil || port != "" || features.Enabled(ctx, r.Store, vpnFeature) {
		t.Error("the settings are those of the other server:", port, err)
	}
}
