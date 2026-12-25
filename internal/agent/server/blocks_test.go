package server

import (
	"fmt"
	"net/netip"
	"strings"
	"testing"
)

const registryHead = "2|nro|20261224|4|19821213|20261224|+0000\nnro|*|asn|*|1|summary\nnro|*|ipv4|*|3|summary\nnro|*|ipv6|*|1|summary\n"

func TestParseRegistry(t *testing.T) {
	body := "ripencc|DE|asn|7|1|19930901|allocated|x|e\n" +
		"ripencc|DE|ipv4|198.51.100.0|384|19930901|allocated|x|e\n" + // no power of two
		"ripencc|DE|ipv4|203.0.113.0|256|19930901|reserved|x|e\n" +
		"arin|US|ipv4|192.0.2.0|256|19930901|assigned|x|e\n" +
		"ripencc|DE|ipv6|2001:db8::|32|19930901|allocated|x|e\n"
	ranges, err := parseRegistry(strings.NewReader(registryHead+body), []string{"DE"})
	if got := fmt.Sprint(ranges); err != nil || got != "[198.51.100.0-198.51.101.127 2001:db8::-2001:db8:ffff:ffff:ffff:ffff:ffff:ffff]" {
		t.Fatal(got, err)
	}
	for name, c := range map[string]struct{ text, country string }{
		"cut off":           {registryHead + strings.SplitAfterN(body, "\n", 3)[0], "DE"},
		"an error page":     {"<html>", "DE"},
		"unknown country":   {registryHead + body, "XX"},
		"too many":          {registryHead + strings.Replace(body, "|384|", "|4294967295|", 1), "DE"},
		"not an address":    {registryHead + strings.Replace(body, "198.51.100.0", "1 } drop", 1), "DE"},
		"the whole of IPv6": {registryHead + strings.Replace(body, "2001:db8::|32", "::|0", 1), "DE"},
	} {
		if _, err := parseRegistry(strings.NewReader(c.text), []string{c.country}); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}

func TestBlockRanges(t *testing.T) {
	ranges, err := rangesOf([]string{"10.0.1.0/24", "10.0.0.0/24", "10.0.0.7", "2001:db8::/126", "192.0.2.9", "255.255.255.255"})
	if err != nil {
		t.Fatal(err)
	}
	merged := mergeRanges(ranges)
	if got := fmt.Sprint(merged); got != "[10.0.0.0-10.0.1.255 192.0.2.9 255.255.255.255 2001:db8::-2001:db8::3]" {
		t.Fatal(got)
	}
	for address, want := range map[string]bool{"10.0.1.255": true, "10.0.2.0": false, "2001:db8::4": false, "::": false} {
		if inRanges(merged, netip.MustParseAddr(address)) != want {
			t.Error(address)
		}
	}
	open, _ := renderBlocks(merged, nil, false)
	shut, _ := renderBlocks(merged, nil, true)
	if !strings.Contains(open, "dport { 80, 443, 844 } accept") || strings.Contains(shut, "dport") || !strings.Contains(shut, "elements = { 2001:db8::-2001:db8::3 }") {
		t.Error(open, shut)
	}
}
