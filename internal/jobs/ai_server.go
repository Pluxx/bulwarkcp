package jobs

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/validate"
)

const (
	lookupLimit   = 10 * time.Second
	maxOwnAddress = 8 // as in the agent's specification
)

var (
	errOwnAddress = errors.New("enter a full address, such as http://127.0.0.1:11434")
	errOwnPlain   = errors.New("use https, or the IP address of a server in your own network")
)

// CheckAIServer accepts https anywhere, and plain http only inside the own network.
func CheckAIServer(address string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimRight(strings.TrimSpace(address), "/"))
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || (u.Scheme != "https" && u.Scheme != "http") {
		return nil, errOwnAddress
	}
	u.Host = strings.ToLower(u.Host)
	if port := u.Port(); port != "" || strings.HasSuffix(u.Host, ":") {
		if n, err := strconv.ParseUint(port, 10, 16); err != nil || n == 0 {
			return nil, errOwnAddress
		}
	}
	if u.Scheme == "https" || u.Hostname() == "localhost" {
		return u, nil
	}
	if ip, err := netip.ParseAddr(u.Hostname()); err == nil && (ip.IsLoopback() || ip.IsPrivate()) {
		return u, nil
	}
	return nil, errOwnPlain
}

// lookupIP is replaced in tests.
var lookupIP = net.DefaultResolver.LookupNetIP

// ResolveAIServer finds out which addresses the LLM Module has to reach. The metadata service of a cloud is never one of them.
func ResolveAIServer(ctx context.Context, u *url.URL) (out ops.PackServer, err error) {
	ctx, cancel := context.WithTimeout(ctx, lookupLimit)
	defer cancel()
	out.Port = 443
	if u.Scheme == "http" {
		out.Port = 80
	}
	if u.Port() != "" {
		if out.Port, err = strconv.Atoi(u.Port()); err != nil {
			return ops.PackServer{}, errOwnAddress
		}
	}
	found, err := lookupIP(ctx, "ip", u.Hostname())
	if err != nil || len(found) == 0 {
		return ops.PackServer{}, fmt.Errorf("the address of %s can't be found", u.Hostname())
	}
	if len(found) > maxOwnAddress {
		return ops.PackServer{}, fmt.Errorf("%s has too many addresses; use the IP address of one server", u.Hostname())
	}
	for _, ip := range found {
		ip = ip.Unmap()
		if validate.OwnServerIP(ip.String()) != nil {
			return ops.PackServer{}, fmt.Errorf("%s leads to %s, which can't be an AI server", u.Hostname(), ip)
		}
		if u.Scheme == "http" && !ip.IsLoopback() && !ip.IsPrivate() {
			return ops.PackServer{}, errOwnPlain
		}
		out.HostIP = append(out.HostIP, ip.String())
	}
	return out, nil
}

// AllowAIServer lets the LLM Module reach the own server. Without an address it may reach public ones only.
func AllowAIServer(ctx context.Context, agent *ops.Client, address string) error {
	var server ops.PackServer
	if address != "" {
		u, err := CheckAIServer(address)
		if err != nil {
			return err
		}
		if server, err = ResolveAIServer(ctx, u); err != nil {
			return err
		}
	}
	if _, err := agent.PackConfigure(ctx, ops.PackConfigureIn{Name: LLMPack, OwnServer: server}); err != nil {
		return fmt.Errorf("let the LLM Module reach the server: %w", err)
	}
	return nil
}
