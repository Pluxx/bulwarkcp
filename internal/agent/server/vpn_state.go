package server

import (
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/netip"
	"os"
	"strconv"
	"strings"

	"bulwarkcp/internal/agent/fsx"
	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/agent/validate"
	"bulwarkcp/internal/render"
	"bulwarkcp/internal/vpn"
)

// The VPN is WireGuard of the kernel, see ADR 052. The agent keeps what it was told, so that the server can bring it up alone at boot.
var (
	vpnDir = configDir + "/vpn"
	// vpnStatePath is there exactly while there is a VPN.
	vpnStatePath = vpnDir + "/state.json"
	// vpnServerPath stays while there are devices, also when the VPN is off: their files hold the key and the addresses.
	vpnServerPath = vpnDir + "/server.json"
)

// vpnServer is what makes this server the one that devices know. Only root can read the file.
type vpnServer struct {
	PrivateKey string       `json:"private_key"`
	Network    netip.Prefix `json:"network"`
}

func newVPNServer(network netip.Prefix) (vpnServer, error) {
	key, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return vpnServer{}, err
	}
	return vpnServer{PrivateKey: base64.StdEncoding.EncodeToString(key.Bytes()), Network: network}, nil
}

func (s vpnServer) publicKey() (string, error) {
	raw, err := base64.StdEncoding.DecodeString(s.PrivateKey)
	if err != nil {
		return "", errors.New("the key of the VPN is damaged")
	}
	key, err := ecdh.X25519().NewPrivateKey(raw)
	if err != nil {
		return "", errors.New("the key of the VPN is damaged")
	}
	return base64.StdEncoding.EncodeToString(key.PublicKey().Bytes()), nil
}

// readVPN returns nil while the VPN is off.
func readVPN() (*ops.VpnApplyIn, error) {
	var state ops.VpnApplyIn
	found, err := readRecord(vpnStatePath, &state)
	if err != nil || !found {
		return nil, err
	}
	if err := state.Validate(); err != nil {
		return nil, fmt.Errorf("%s: %w", vpnStatePath, err)
	}
	return &state, nil
}

// readVPNServer returns nil when no device knows this server.
func readVPNServer() (*vpnServer, error) {
	var server vpnServer
	found, err := readRecord(vpnServerPath, &server)
	if err != nil || !found {
		return nil, err
	}
	if _, err := vpn.ParseNetwork(server.Network.String()); err != nil {
		return nil, fmt.Errorf("%s: %w", vpnServerPath, err)
	}
	return &server, nil
}

func readRecord(path string, out any) (found bool, err error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if err := json.Unmarshal(data, out); err != nil {
		return false, fmt.Errorf("%s: %w", path, err)
	}
	return true, nil
}

func writeRecord(tx *fsx.Txn, path string, value any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	_, err = tx.Write(path, append(data, '\n'), 0o600, 0)
	return err
}

// vpnPort is 0 while the VPN is off.
func vpnPort() (int, error) {
	state, err := readVPN()
	if err != nil || state == nil {
		return 0, err
	}
	return state.Port, nil
}

// panelVPN has the devices that may open the panel. The network is closed for the others as long as there is a key, also while the VPN is
// off, so that nobody gets in while it is switched on.
func panelVPN(open bool) (out render.PanelVPN, err error) {
	server, err := readVPNServer()
	if err != nil || server == nil {
		return out, err
	}
	out.Network = server.Network
	state, err := readVPN()
	if err != nil || state == nil || !open {
		return out, err
	}
	for _, d := range state.Devices {
		out.Devices = append(out.Devices, vpn.Address(server.Network, d.Host).String())
	}
	return out, nil
}

// panelFile adds the devices of the VPN to the addresses that may open the panel, if they may. They are never part of that list itself,
// so that it can't get empty when they go. A larger network in the list, such as 10.0.0.0/8, doesn't let them in.
func panelFile(in ops.PanelExposeIn, server render.Server, ldb bool) (render.File, error) {
	devices, err := panelVPN(in.Vpn)
	if err != nil {
		return render.File{}, fmt.Errorf("read the devices of the VPN: %w", err)
	}
	return render.Panel(in, devices, server, ldb)
}

// checkVPNDevices: the kernel gives an address or key that comes twice to the last one, which would shut the other out silently.
func checkVPNDevices(devices []ops.VPNDevice) error {
	hosts, keys := map[int]bool{}, map[string]bool{}
	for _, d := range devices {
		if hosts[d.Host] || keys[d.PublicKey] {
			return proto.Errorf("invalid", "two devices of the VPN have the same number or key")
		}
		hosts[d.Host], keys[d.PublicKey] = true, true
	}
	return nil
}

// checkVPNAddresses: what devices send there comes to this server instead.
func checkVPNAddresses(list []string) error {
	for _, text := range list {
		if a, err := netip.ParseAddr(text); err != nil || !a.Is4() || !vpn.Public(a) {
			return proto.Errorf("invalid", "%q is not a public IPv4 address", text)
		}
	}
	return nil
}

// checkVPNPort refuses a port that somebody has. Both protocols count: a site must not be able to answer from it, see local-ports.tmpl.
func checkVPNPort(port int, ssh []int, claims portClaims, udp string) error {
	if service, ok := validate.ServicePortIn(port, port); ok {
		return proto.Errorf(codePortTaken, "Port %d belongs to %s. Choose another one.", port, service.Owner)
	}
	for _, p := range ssh {
		if p == port {
			return proto.Errorf(codePortTaken, "Port %d belongs to the SSH server. Choose another one.", port)
		}
	}
	for owner, ports := range claims {
		for _, p := range ports {
			if p.Port == port {
				return proto.Errorf(codePortTaken, "Port %d belongs to %s. Choose another one.", port, portOwner(owner))
			}
		}
	}
	if uid, used := udpHolder(udp, port); used {
		return proto.Errorf(codePortTaken, "Another program already uses port %d/udp. It runs as %s. Choose another port.", port, portHolder(uid))
	}
	return nil
}

// udpHolder reads the tables /proc/net/udp and udp6.
func udpHolder(table string, port int) (uid int, used bool) {
	suffix := fmt.Sprintf(":%04X", port)
	for line := range strings.Lines(table) {
		if f := strings.Fields(line); len(f) > 7 && strings.HasSuffix(f[1], suffix) {
			uid, _ = strconv.Atoi(f[7])
			return uid, true
		}
	}
	return 0, false
}

// checkVPNFree refuses the port of the VPN for a site or stack.
func checkVPNFree(ports []publishedPort) error {
	port, err := vpnPort()
	if err != nil || port == 0 {
		return err
	}
	for _, p := range ports {
		if p.Port == port {
			return proto.Errorf("conflict", "port %d belongs to %s", port, vpn.Owner)
		}
	}
	return nil
}
