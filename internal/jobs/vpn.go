package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strconv"
	"sync"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/features"
	"bulwarkcp/internal/store"
	"bulwarkcp/internal/store/db"
	"bulwarkcp/internal/vpn"
)

// The VPN, see ADR 052. The panel knows the devices and what is wanted; keys, addresses and rules are the agent's.

const (
	vpnFeature = "vpn"
	vpnApply   = "vpn.apply"

	settingVPNPort     = "vpn_port"
	settingVPNInternet = "vpn_internet"
	settingVPNPanel    = "vpn_panel"
	settingVPNDNS      = "vpn_dns"
	settingVPNEndpoint = "vpn_endpoint" // empty: as the panel or the server is called
	settingVPNNetwork  = "vpn_network"  // what the agent has picked
)

// vpnMu keeps the feature and the jobs of the VPN apart, which have different locks. panelMu does so for the address of the panel; it
// comes second.
var vpnMu, panelMu sync.Mutex

type VPNSettings struct {
	Port     int    `json:"port"`
	Internet bool   `json:"internet"`
	Panel    bool   `json:"panel"`
	DNS      string `json:"dns"`
	Endpoint string `json:"endpoint"`
}

// VPNArgs is one change. It is stored after the server has it: a device that is still let in stays in the list.
type VPNArgs struct {
	Remove   int64        `json:"remove,omitempty"`
	Settings *VPNSettings `json:"settings,omitempty"`
}

func VPNSpec(title string, args VPNArgs) Spec {
	return Spec{Kind: vpnApply, Title: title, Lock: vpnFeature, Args: args}
}

func VPNKeyLabel(publicKey string) string { return "vpn_devices:" + publicKey + ":preshared" }

func ReadVPNSettings(ctx context.Context, q *db.Queries) (VPNSettings, error) {
	var errs []error
	read := func(key string) string {
		v, err := readSetting(ctx, q, key)
		errs = append(errs, err)
		return v
	}
	v := VPNSettings{Port: vpn.DefaultPort, Internet: read(settingVPNInternet) == "1", Panel: read(settingVPNPanel) == "1", DNS: read(settingVPNDNS), Endpoint: read(settingVPNEndpoint)}
	if port := read(settingVPNPort); port != "" {
		n, err := strconv.Atoi(port)
		v.Port, errs = n, append(errs, err)
	}
	if v.DNS == "" {
		v.DNS = vpn.DefaultDNS
	}
	return v, errors.Join(errs...)
}

func saveVPNSettings(ctx context.Context, q *db.Queries, v VPNSettings) error {
	onOff := map[bool]string{true: "1", false: "0"}
	for key, value := range map[string]string{
		settingVPNPort: strconv.Itoa(v.Port), settingVPNInternet: onOff[v.Internet], settingVPNPanel: onOff[v.Panel], settingVPNDNS: v.DNS, settingVPNEndpoint: v.Endpoint,
	} {
		if err := q.SetSetting(ctx, db.SetSettingParams{Key: key, Value: value}); err != nil {
			return fmt.Errorf("save the settings of the VPN: %w", err)
		}
	}
	return nil
}

// VPNPort is 0 while there is no VPN.
func VPNPort(ctx context.Context, q *db.Queries) (int, error) {
	if !features.EnabledIn(ctx, q, vpnFeature) {
		return 0, nil
	}
	v, err := ReadVPNSettings(ctx, q)
	return v.Port, err
}

// InsideVPN finds the first of these networks that lies in that of the VPN, also while it is switched off. Devices may open the panel
// through the switch of the VPN alone: an address in the list would stay after its device is deleted, and pass to the next one.
func InsideVPN(ctx context.Context, q *db.Queries, networks []string) (string, error) {
	text, err := readSetting(ctx, q, settingVPNNetwork)
	if err != nil || text == "" {
		return "", err
	}
	network, err := vpn.ParseNetwork(text)
	if err != nil {
		return "", err
	}
	for _, n := range networks {
		if OnlyVPN([]string{n}, network) {
			return n, nil
		}
	}
	return "", nil
}

// VPNNetwork is invalid while there is no VPN.
func VPNNetwork(ctx context.Context, q *db.Queries) (netip.Prefix, error) {
	if !features.EnabledIn(ctx, q, vpnFeature) {
		return netip.Prefix{}, nil
	}
	text, err := readSetting(ctx, q, settingVPNNetwork)
	if err != nil || text == "" {
		return netip.Prefix{}, err
	}
	return vpn.ParseNetwork(text)
}

// OnlyVPN reports whether these sources let nobody in but devices of the VPN. SSH is the way back when the VPN fails.
func OnlyVPN(sources []string, network netip.Prefix) bool {
	return network.IsValid() && len(sources) > 0 && !slices.ContainsFunc(sources, func(s string) bool {
		p, err := netip.ParsePrefix(s)
		if a, single := netip.ParseAddr(s); single == nil {
			p, err = netip.PrefixFrom(a, a.BitLen()), nil
		}
		return err != nil || p.Bits() < network.Bits() || !network.Contains(p.Addr())
	})
}

func changeVPN(ctx context.Context, r *Run, a VPNArgs) error {
	vpnMu.Lock()
	defer vpnMu.Unlock()
	if !features.Enabled(ctx, r.Store, vpnFeature) {
		return errors.New("the VPN was switched off meanwhile")
	}
	settings, err := ReadVPNSettings(ctx, r.Store.Queries)
	if err != nil {
		return err
	}
	if a.Settings != nil {
		settings = *a.Settings
	}
	if !settings.Panel { // before the rest, in case that fails
		if err := openPanelToVPN(ctx, r, false); err != nil {
			return err
		}
	}
	err = applyVPN(ctx, r, settings, a.Remove)
	if a.Remove != 0 && ops.ErrorCode(err) == ops.CodeOthersOut {
		r.Printf("The device is shut out. The rest of the VPN has a problem: %v", err)
		err = nil
	}
	if err != nil {
		return err
	}
	clean := context.WithoutCancel(ctx)
	err = r.Store.Tx(clean, func(q *db.Queries) error {
		if a.Remove != 0 {
			if err := q.DeleteVpnDevice(clean, a.Remove); err != nil {
				return err
			}
		}
		return saveVPNSettings(clean, q, settings)
	})
	if err != nil {
		return err
	}
	if settings.Panel {
		return openPanelToVPN(clean, r, true)
	}
	return nil
}

// applyVPN brings the server in line with the settings and the stored devices, without the one to remove.
func applyVPN(ctx context.Context, r *Run, settings VPNSettings, without int64) error {
	devices, err := vpnDevices(ctx, r.Deps, without)
	if err != nil {
		return err
	}
	addresses, err := VPNAddresses(ctx, r.Store)
	if err != nil {
		return err
	}
	out, err := r.Agent.VpnApply(ctx, ops.VpnApplyIn{Port: settings.Port, Internet: settings.Internet, Devices: devices, Addresses: addresses})
	if err != nil {
		return err
	}
	return r.Store.SetSetting(context.WithoutCancel(ctx), db.SetSettingParams{Key: settingVPNNetwork, Value: out.Network})
}

func vpnDevices(ctx context.Context, d *Deps, without int64) ([]ops.VPNDevice, error) {
	rows, err := d.Store.ListVpnDevices(ctx)
	if err != nil {
		return nil, err
	}
	out := []ops.VPNDevice{}
	for _, row := range rows {
		if row.ID == without {
			continue
		}
		preshared, err := d.Box.Open(VPNKeyLabel(row.PublicKey), row.PresharedEnc)
		if err != nil {
			return nil, fmt.Errorf("the key of %s: %w", row.Name, err)
		}
		out = append(out, ops.VPNDevice{PublicKey: row.PublicKey, PresharedKey: string(preshared), Host: int(row.Host), Everything: row.Everything != 0})
	}
	return out, nil
}

// VPNMayOpenPanel is what the settings ask for.
func VPNMayOpenPanel(ctx context.Context, q *db.Queries) (bool, error) {
	if !features.EnabledIn(ctx, q, vpnFeature) {
		return false, nil
	}
	v, err := ReadVPNSettings(ctx, q)
	return v.Panel, err
}

// openPanelToVPN changes nothing else about the address of the panel. While it has none, there is nothing to open.
func openPanelToVPN(ctx context.Context, r *Run, open bool) error {
	panelMu.Lock()
	defer panelMu.Unlock()
	panel, err := AppliedPanel(ctx, r.Store)
	if err != nil || panel.Hostname == "" || panel.VPN == open {
		return err
	}
	panel.VPN = open
	if err := exposePanel(ctx, r, panel); err != nil {
		return fmt.Errorf("change who may open the panel: %w", err)
	}
	return panelApplied(ctx, r, panel)
}

func exposePanel(ctx context.Context, r *Run, p PanelTarget) error {
	_, err := r.Agent.PanelExpose(ctx, ops.PanelExposeIn{Hostname: p.Hostname, Certificate: p.Certificate, AllowIPs: p.AllowIPs, Vpn: p.VPN})
	return err
}

func switchOnVPN(ctx context.Context, r *Run) error {
	vpnMu.Lock()
	defer vpnMu.Unlock()
	settings, err := ReadVPNSettings(ctx, r.Store.Queries)
	if err != nil {
		return err
	}
	if settings.Port, err = startVPN(ctx, r, settings); err != nil {
		return err
	}
	clean := context.WithoutCancel(ctx)
	err = r.Store.Tx(clean, func(q *db.Queries) error {
		return errors.Join(saveVPNSettings(clean, q, settings), features.SetIn(clean, q, vpnFeature, true))
	})
	if err != nil {
		return err
	}
	if settings.Panel {
		return openPanelToVPN(clean, r, true)
	}
	return nil
}

// startVPN goes on to the next port while no device has a file with the first one: another WireGuard may be here already.
func startVPN(ctx context.Context, r *Run, settings VPNSettings) (port int, err error) {
	devices, err := r.Store.ListVpnDevices(ctx)
	if err != nil {
		return 0, err
	}
	tries := 10
	if len(devices) > 0 {
		tries = 1
	}
	for range tries {
		if err = applyVPN(ctx, r, settings, 0); ops.ErrorCode(err) != "port_taken" {
			return settings.Port, err
		}
		r.Printf("%v", err)
		settings.Port++
	}
	return 0, err
}

// switchOffVPN closes the panel for devices first, because the agent refuses otherwise.
func switchOffVPN(ctx context.Context, r *Run) error {
	vpnMu.Lock()
	defer vpnMu.Unlock()
	if err := openPanelToVPN(ctx, r, false); err != nil {
		return err
	}
	if _, err := r.Agent.VpnRemove(ctx, ops.VpnRemoveIn{}); err != nil {
		return err
	}
	devices, err := r.Store.ListVpnDevices(ctx)
	if err != nil {
		return err
	}
	if len(devices) > 0 {
		r.Printf("The key of the server stays for the %d devices in the list: switched on again, their files still work. Delete the devices first to remove it, too.", len(devices))
	} else if err := r.Store.DeleteSetting(context.WithoutCancel(ctx), settingVPNNetwork); err != nil {
		return err
	}
	return SwitchOff(context.WithoutCancel(ctx), r.Store, vpnFeature)
}

// ServerPublicAddress is where the settings or a look-up say this server is, IPv4 first. Invalid: nobody has said so.
func ServerPublicAddress(ctx context.Context, s *store.Store) (netip.Addr, error) {
	known, err := ServerDNS(ctx, s)
	if err != nil {
		return netip.Addr{}, err
	}
	return FirstPublic(append(slices.Clone(known.Configured), known.LookedUp)), nil
}

// maxVPNAddresses is the limit of vpn.apply.
const maxVPNAddresses = 3

// VPNAddresses are the public addresses that lead to this server because its owner says so. One that was only looked up doesn't count:
// what devices send to these comes to this server, and nobody has checked that it belongs here.
func VPNAddresses(ctx context.Context, s *store.Store) ([]string, error) {
	text, err := s.Setting(ctx, SettingServerIPs)
	if err != nil || text == "" {
		return []string{}, err
	}
	var entered []string
	if err := json.Unmarshal([]byte(text), &entered); err != nil {
		return nil, fmt.Errorf("stored addresses of this server: %w", err)
	}
	return MappedForVPN(entered), nil
}

// MappedForVPN: the VPN has only IPv4.
func MappedForVPN(entered []string) []string {
	out := []string{}
	for _, text := range entered {
		if a, err := netip.ParseAddr(text); err == nil && a.Is4() && vpn.Public(a) && !slices.Contains(out, text) && len(out) < maxVPNAddresses {
			out = append(out, text)
		}
	}
	return out
}

// FirstPublic prefers IPv4, which more networks have.
func FirstPublic(list []netip.Addr) (found netip.Addr) {
	for _, a := range list {
		if vpn.Public(a) && (!found.IsValid() || !found.Is4() && a.Is4()) {
			found = a
		}
	}
	return found
}

// keepVPN: the devices are those of this server, whose agent has their record. Their keys are sealed anew.
func (m *Move) keepVPN(ctx context.Context) error {
	if err := m.q.DeleteAllVpnDevices(ctx); err != nil {
		return err
	}
	devices, err := m.Here.ListVpnDevices(ctx)
	if err != nil {
		return err
	}
	for _, d := range devices {
		preshared, err := m.Here.Box.Open(VPNKeyLabel(d.PublicKey), d.PresharedEnc)
		if err != nil {
			return err
		}
		if _, err := m.q.AddVpnDevice(ctx, db.AddVpnDeviceParams{
			Name: d.Name, PublicKey: d.PublicKey, PresharedEnc: m.From.Box.Seal(VPNKeyLabel(d.PublicKey), preshared), Host: d.Host, Everything: d.Everything, CreatedAt: d.CreatedAt,
		}); err != nil {
			return err
		}
	}
	return nil
}

func init() { Handle(vpnApply, changeVPN) }
