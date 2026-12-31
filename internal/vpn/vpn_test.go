package vpn

import (
	"net/netip"
	"strings"
	"testing"
)

const testKey = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="

func client() Client {
	return Client{
		PrivateKey: testKey, PresharedKey: testKey, ServerKey: testKey, Network: netip.MustParsePrefix("10.77.0.0/24"), Host: 5,
		DNS: []netip.Addr{netip.MustParseAddr("9.9.9.9")}, Endpoint: "panel.example.com", Port: 51820,
		ServerAddresses: []netip.Addr{netip.MustParseAddr("1.2.3.4"), netip.MustParseAddr("2a01:4f8::1"), netip.MustParseAddr("10.0.0.5"), netip.MustParseAddr("fe80::1")},
	}
}

func TestClientFile(t *testing.T) {
	head := "[Interface]\nPrivateKey = " + testKey + "\nAddress = 10.77.0.5/32, fd62:6370:766e:4d00::5/128\n"
	peer := "MTU = 1280\n\n[Peer]\nPublicKey = " + testKey + "\nPresharedKey = " + testKey + "\nAllowedIPs = "
	tail := "\nEndpoint = panel.example.com:51820\nPersistentKeepalive = 25\n"
	c := client()
	if got, err := c.File(); err != nil || got != head+peer+"10.77.0.1/32, 1.2.3.4/32, 2a01:4f8::1/128"+tail {
		t.Errorf("only this server: %v\n%s", err, got)
	}
	c.Everything = true
	if got, err := c.File(); err != nil || got != head+"DNS = 9.9.9.9\n"+peer+"0.0.0.0/0, ::/0"+tail {
		t.Errorf("all traffic: %v\n%s", err, got)
	}
	c.Endpoint = "2a01:4f8::1"
	if got, err := c.File(); err != nil || !strings.Contains(got, "Endpoint = [2a01:4f8::1]:51820\n") {
		t.Errorf("IPv6: %v\n%s", err, got)
	}
}

// wg-quick runs what stands behind PostUp as root.
func TestClientFileHoldsNoFreeText(t *testing.T) {
	const evil = "\nPostUp = touch /pwned"
	for name, change := range map[string]func(c *Client){
		"endpoint":       func(c *Client) { c.Endpoint += evil },
		"endpoint space": func(c *Client) { c.Endpoint = "a.example.com b" },
		"no endpoint":    func(c *Client) { c.Endpoint = "" },
		"endpoint port":  func(c *Client) { c.Endpoint = "a.example.com:22" },
		"server key":     func(c *Client) { c.ServerKey += evil },
		"private key":    func(c *Client) { c.PrivateKey = "" },
		"preshared key":  func(c *Client) { c.PresharedKey = evil },
		"the server":     func(c *Client) { c.Host = 1 },
		"host":           func(c *Client) { c.Host = 52 },
		"port":           func(c *Client) { c.Port = 0 },
		"network":        func(c *Client) { c.Network = netip.Prefix{} },
	} {
		c := client()
		change(&c)
		if got, err := c.File(); err == nil {
			t.Errorf("%s was accepted:\n%s", name, got)
		}
	}
}

func TestParseDNS(t *testing.T) {
	if got, err := ParseDNS("9.9.9.9, 1.1.1.1"); err != nil || len(got) != 2 {
		t.Error(got, err)
	}
	for _, bad := range []string{"", "9.9.9.9,", "10.0.0.1", "127.0.0.1", "169.254.169.254", "2620:fe::fe", "::ffff:9.9.9.9", "dns.example.com", "9.9.9.9\nPostUp = x", "9.9.9.9,1.1.1.1,8.8.8.8"} {
		if got, err := ParseDNS(bad); err == nil {
			t.Errorf("%q was accepted: %v", bad, got)
		}
	}
}

func TestParseNetwork(t *testing.T) {
	if _, err := ParseNetwork("10.77.0.0/24"); err != nil {
		t.Error(err)
	}
	for _, bad := range []string{"", "10.77.0.1/24", "10.77.0.0/16", "8.8.8.0/24", "fd00::/24", "10.77.0.0/24\n"} {
		if _, err := ParseNetwork(bad); err == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
}

func TestFreeNumbers(t *testing.T) {
	for want, taken := range map[string][]string{
		"10.77.0.0/24":  {"172.17.0.0/16", "10.76.0.0/16"},
		"10.77.1.0/24":  {"10.77.0.128/25"},
		"10.177.0.0/24": {"10.77.0.0/16"},
		"":              {"10.0.0.0/8"},
	} {
		var list []netip.Prefix
		for _, text := range taken {
			list = append(list, netip.MustParsePrefix(text))
		}
		if got, ok := FreeNetwork(list); ok != (want != "") || ok && got.String() != want {
			t.Errorf("%v: %v, want %q", taken, got, want)
		}
	}
	if got, ok := FreeHost([]int{2, 4, 3, 6}); !ok || got != 5 {
		t.Error("the gap isn't used:", got)
	}
	var full []int
	for host := FirstHost; host < FirstHost+MaxDevices; host++ {
		full = append(full, host)
	}
	if got, ok := FreeHost(full); ok || full[len(full)-1] != 51 {
		t.Error("a device too many:", got)
	}
}
