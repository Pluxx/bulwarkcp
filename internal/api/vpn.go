package api

import (
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/validate"
	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/jobs"
	"bulwarkcp/internal/store/db"
	"bulwarkcp/internal/vpn"
)

const onlyThroughVPN = "Only devices of the VPN could reach SSH with these rules. If the VPN fails, nobody gets back in: add another address."

// sshNotOnlyThroughVPN: SSH is the way back when the VPN fails, so it must not depend on it.
func (s *Server) sshNotOnlyThroughVPN(ctx context.Context, rules []db.FirewallRule) error {
	network, err := jobs.VPNNetwork(ctx, s.Store.Queries)
	if err != nil || !network.IsValid() {
		return err
	}
	shown, err := s.Agent.FirewallShow(ctx, ops.FirewallShowIn{})
	if err != nil {
		return err
	}
	if jobs.OnlyVPN(jobs.SSHSources(rules, jobs.SSHPorts(shown.Ruleset)), network) {
		return problem(http.StatusConflict, "only_vpn", onlyThroughVPN)
	}
	return nil
}

// vpnHost is the number of the device through which this request came, or 0.
func (s *Server) vpnHost(ctx context.Context) (int64, error) {
	network, err := jobs.VPNNetwork(ctx, s.Store.Queries)
	if err != nil || !network.IsValid() {
		return 0, err
	}
	address, err := netip.ParseAddr(from(ctx).client.IP)
	if err != nil || !network.Contains(address.Unmap()) {
		return 0, nil //nolint:nilerr // came through an SSH tunnel, for example
	}
	return int64(address.Unmap().As4()[3]), nil
}

// panelThroughVPN reports whether this request came from a device, and whether devices may go on opening the panel.
func (s *Server) panelThroughVPN(ctx context.Context) (device, open bool, err error) {
	host, err := s.vpnHost(ctx)
	if err != nil || host == 0 {
		return false, false, err
	}
	open, err = jobs.VPNMayOpenPanel(ctx, s.Store.Queries)
	return true, open, err
}

// notThroughVPN refuses what would cut off the person who asks for it.
func (s *Server) notThroughVPN(ctx context.Context, what string) error {
	host, err := s.vpnHost(ctx)
	if err != nil || host == 0 {
		return err
	}
	return problem(http.StatusConflict, "through_vpn", "You are connected through the VPN right now. %s would cut you off. Open the panel without it first.", what)
}

func (s *Server) GetVpn(ctx context.Context, _ apigen.GetVpnRequestObject) (apigen.GetVpnResponseObject, error) {
	settings, err := jobs.ReadVPNSettings(ctx, s.Store.Queries)
	if err != nil {
		return nil, err
	}
	rows, err := s.Store.ListVpnDevices(ctx)
	if err != nil {
		return nil, err
	}
	status, err := s.Agent.VpnStatus(agentCtx(ctx), ops.VpnStatusIn{})
	if err != nil {
		return nil, err
	}
	panel, err := jobs.AppliedPanel(ctx, s.Store)
	if err != nil {
		return nil, err
	}
	current, err := s.vpnHost(ctx)
	if err != nil {
		return nil, err
	}
	out := apigen.Vpn{
		Network: status.Network, Port: settings.Port, Internet: settings.Internet, Panel: settings.Panel, PanelPossible: panel.Hostname != "", DNS: settings.DNS,
		Up: status.Up, Warnings: mapAll(status.Warnings, func(w string) apigen.VpnWarnings { return apigen.VpnWarnings(w) }), Devices: []apigen.VpnDevice{}, Mapped: append([]string{}, status.Mapped...),
	}
	if out.Endpoint, err = s.vpnEndpoint(ctx, settings, status); err != nil {
		return nil, err
	}
	if panel.Hostname != "" && status.Network != "" {
		unknown, err := s.addressUnknown(ctx, status)
		if err != nil {
			return nil, err
		}
		if unknown {
			out.Warnings = append(out.Warnings, apigen.AddressUnknown)
		}
	}
	for _, row := range rows {
		if row.Host == current {
			out.Current = row.ID
		}
		out.Devices = append(out.Devices, vpnDeviceOut(row, status))
	}
	return apigen.GetVpn200JSONResponse(out), nil
}

func vpnDeviceOut(row db.VpnDevice, status ops.VpnStatusOut) apigen.VpnDevice {
	out := apigen.VpnDevice{ID: row.ID, Name: row.Name, Everything: row.Everything != 0, CreatedAt: row.CreatedAt}
	if network, err := vpn.ParseNetwork(status.Network); err == nil {
		out.Address = vpn.Address(network, int(row.Host)).String()
	}
	for _, p := range status.Devices {
		if int64(p.Host) == row.Host {
			out.HandshakeAt, out.Received, out.Sent = p.HandshakeAt, p.Received, p.Sent
		}
	}
	return out
}

// addressUnknown: devices would look for the panel past the VPN, where it is closed for them. A looked-up address isn't enough, see
// jobs.VPNAddresses.
func (s *Server) addressUnknown(ctx context.Context, status ops.VpnStatusOut) (bool, error) {
	known, err := jobs.VPNAddresses(ctx, s.Store)
	if err != nil {
		return false, err
	}
	return len(known) == 0 && !slices.ContainsFunc(parseAddresses(status.Addresses), netip.Addr.Is4), nil
}

// vpnEndpoint is what somebody entered, else the name of the panel, else a public address of the server.
func (s *Server) vpnEndpoint(ctx context.Context, settings jobs.VPNSettings, status ops.VpnStatusOut) (string, error) {
	if settings.Endpoint != "" {
		return settings.Endpoint, nil
	}
	panel, err := jobs.AppliedPanel(ctx, s.Store)
	if err != nil || panel.Hostname != "" {
		return panel.Hostname, err
	}
	known, err := jobs.ServerPublicAddress(ctx, s.Store)
	if err != nil {
		return "", err
	}
	if !known.IsValid() {
		known = jobs.FirstPublic(parseAddresses(status.Addresses))
	}
	if !known.IsValid() {
		return "", nil
	}
	return known.String(), nil
}

func parseAddresses(list []string) (out []netip.Addr) {
	for _, text := range list {
		if a, err := netip.ParseAddr(text); err == nil {
			out = append(out, a)
		}
	}
	return out
}

func (s *Server) SetVpn(ctx context.Context, in apigen.SetVpnRequestObject) (apigen.SetVpnResponseObject, error) {
	next, err := cleanVPN(*in.Body)
	if err != nil {
		return nil, err
	}
	before, err := jobs.ReadVPNSettings(ctx, s.Store.Queries)
	if err != nil {
		return nil, err
	}
	if next.Port != before.Port || before.Panel && !next.Panel {
		if err := s.notThroughVPN(ctx, "This change"); err != nil {
			return nil, err
		}
	}
	if before.Endpoint == "" && next.Endpoint != "" {
		if next.Endpoint, err = s.ownEndpoint(ctx, next.Endpoint); err != nil {
			return nil, err
		}
	}
	note(ctx, "settings", next)
	ref, err := s.enqueueTx(ctx, func(q *db.Queries) (int64, error) {
		if next.Port != before.Port {
			if err := checkVPNPort(ctx, q, next.Port); err != nil {
				return 0, err
			}
		}
		return s.enqueueIn(ctx, q, jobs.VPNSpec("Change the VPN", jobs.VPNArgs{Settings: &next}))
	})
	return apigen.SetVpn202JSONResponse(ref), err
}

// ownEndpoint is empty for the standard that getVpn has shown, so that it follows the panel when its name changes.
func (s *Server) ownEndpoint(ctx context.Context, entered string) (string, error) {
	status, err := s.Agent.VpnStatus(agentCtx(ctx), ops.VpnStatusIn{})
	if err != nil {
		s.Log.Warn("ask for the addresses of the server", "error", err) // must not keep anybody from changing a switch
	}
	standard, err := s.vpnEndpoint(ctx, jobs.VPNSettings{}, status)
	if err != nil || entered != standard {
		return entered, err
	}
	return "", nil
}

func cleanVPN(in apigen.VpnInput) (out jobs.VPNSettings, err error) {
	out = jobs.VPNSettings{Port: in.Port, Internet: in.Internet, Panel: in.Panel, Endpoint: strings.ToLower(strings.TrimSpace(in.Endpoint))}
	if in.Port < 1024 || in.Port > 65535 {
		return out, badInput("port", "Enter a port from 1024 to 65535.")
	}
	dns, err := vpn.ParseDNS(in.DNS)
	if err != nil {
		return out, badInput("dns", "Enter one or two public IPv4 addresses, separated by a comma, such as 9.9.9.9.")
	}
	texts := mapAll(dns, netip.Addr.String)
	out.DNS = strings.Join(texts, ", ")
	if out.Endpoint != "" && validate.DomainOrIP(out.Endpoint) != nil {
		return out, badInput("endpoint", "Enter the name or the IP address of this server, without a port.")
	}
	return out, nil
}

// checkVPNPort says early what the agent would refuse later.
func checkVPNPort(ctx context.Context, q *db.Queries, port int) error {
	if service, ok := validate.ServicePortIn(port, port); ok {
		return badInput("port", "Port %d belongs to %s. Choose another one.", port, service.Owner)
	}
	_, owner, err := jobs.PortOwner(ctx, q, 0, []jobs.StackPort{{Port: port, Protocol: "udp"}, {Port: port, Protocol: "tcp"}})
	if err != nil {
		return err
	}
	if owner != "" {
		return badInput("port", "Port %d is already used by %s. Choose another one.", port, owner)
	}
	return nil
}

// AddVpnDevice answers with the file at once. The private key in it is never stored, logged or part of the job.
func (s *Server) AddVpnDevice(ctx context.Context, in apigen.AddVpnDeviceRequestObject) (apigen.AddVpnDeviceResponseObject, error) {
	name := strings.TrimSpace(in.Body.Name)
	if name == "" {
		return nil, badInput("name", "Enter a name.")
	}
	if err := checkName(name); err != nil {
		return nil, err
	}
	settings, err := jobs.ReadVPNSettings(ctx, s.Store.Queries)
	if err != nil {
		return nil, err
	}
	if in.Body.Everything && !settings.Internet {
		return nil, badInput("everything", "Switch on \"Internet through the server\" first.")
	}
	note(ctx, "name", name)
	note(ctx, "everything", in.Body.Everything)
	client, err := s.newVPNClient(ctx, settings)
	if err != nil {
		return nil, err
	}
	client.Everything = in.Body.Everything
	private, public, preshared, err := newVPNKeys()
	if err != nil {
		return nil, err
	}
	client.PrivateKey, client.PresharedKey = private, preshared
	var id int64
	ref, err := s.enqueueTx(ctx, func(q *db.Queries) (int64, error) {
		if client.Host, err = freeVPNHost(ctx, q); err != nil {
			return 0, err
		}
		id, err = q.AddVpnDevice(ctx, db.AddVpnDeviceParams{
			Name: name, PublicKey: public, PresharedEnc: s.Box.Seal(jobs.VPNKeyLabel(public), []byte(preshared)), Host: int64(client.Host),
			Everything: flag(client.Everything), CreatedAt: time.Now().Unix(),
		})
		if err != nil {
			return 0, err
		}
		return s.enqueueIn(ctx, q, jobs.VPNSpec("Add "+name+" to the VPN", jobs.VPNArgs{}))
	})
	if err != nil {
		return nil, err
	}
	file, err := client.File()
	if err != nil {
		return nil, err
	}
	image, err := qrSVG(file)
	return apigen.AddVpnDevice201JSONResponse{JobID: ref.JobID, ID: id, Config: file, QrSvg: image}, err
}

// newVPNClient fills in what all devices have in common.
func (s *Server) newVPNClient(ctx context.Context, settings jobs.VPNSettings) (vpn.Client, error) {
	status, err := s.Agent.VpnStatus(agentCtx(ctx), ops.VpnStatusIn{})
	if err != nil {
		return vpn.Client{}, err
	}
	network, err := vpn.ParseNetwork(status.Network)
	if err != nil {
		return vpn.Client{}, problem(http.StatusConflict, "vpn_down", "The VPN isn't up. Switch it off and on again under Settings, Features.")
	}
	endpoint, err := s.vpnEndpoint(ctx, settings, status)
	if err != nil {
		return vpn.Client{}, err
	}
	if endpoint == "" {
		return vpn.Client{}, problem(http.StatusConflict, "no_endpoint", "The panel doesn't know at which name or address devices find this server. Enter it in the settings of the VPN.")
	}
	dns, err := vpn.ParseDNS(settings.DNS)
	if err != nil {
		return vpn.Client{}, err
	}
	mapped, err := jobs.VPNAddresses(ctx, s.Store)
	if err != nil {
		return vpn.Client{}, err
	}
	addresses := slices.DeleteFunc(mapped, func(a string) bool { return slices.Contains(status.Addresses, a) })
	return vpn.Client{
		ServerKey: status.PublicKey, Network: network, DNS: dns, Endpoint: endpoint, Port: settings.Port, ServerAddresses: parseAddresses(append(addresses, status.Addresses...)),
	}, nil
}

func newVPNKeys() (private, public, preshared string, err error) {
	key, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return "", "", "", err
	}
	secret := make([]byte, 32)
	if _, err := rand.Read(secret); err != nil {
		return "", "", "", err
	}
	encode := base64.StdEncoding.EncodeToString
	return encode(key.Bytes()), encode(key.PublicKey().Bytes()), encode(secret), nil
}

func freeVPNHost(ctx context.Context, q *db.Queries) (int, error) {
	rows, err := q.ListVpnDevices(ctx)
	if err != nil {
		return 0, err
	}
	used := mapAll(rows, func(d db.VpnDevice) int { return int(d.Host) })
	host, ok := vpn.FreeHost(used)
	if !ok {
		return 0, problem(http.StatusConflict, "too_many", "There are %d devices already, which is the limit. Delete one that isn't used any more.", vpn.MaxDevices)
	}
	return host, nil
}

func (s *Server) DeleteVpnDevice(ctx context.Context, in apigen.DeleteVpnDeviceRequestObject) (apigen.DeleteVpnDeviceResponseObject, error) {
	device, err := s.Store.GetVpnDevice(ctx, in.ID)
	if err != nil {
		return nil, notFoundOr(err)
	}
	note(ctx, "name", device.Name)
	current, err := s.vpnHost(ctx)
	if err != nil {
		return nil, err
	}
	if current == device.Host {
		return nil, s.notThroughVPN(ctx, "Deleting this device")
	}
	ref, err := s.enqueue(ctx, jobs.VPNSpec("Remove "+device.Name+" from the VPN", jobs.VPNArgs{Remove: device.ID}))
	return apigen.DeleteVpnDevice202JSONResponse(ref), err
}
