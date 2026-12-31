package countries

import (
	"errors"
	"net/netip"
	"os"
	"path/filepath"
	"testing"
)

func write(t *testing.T, data []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "list")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func sample(t *testing.T) (data []byte, ranges int) {
	t.Helper()
	var l List
	for _, r := range [][3]string{
		{"DE", "5.0.1.0", "5.0.1.255"}, {"DE", "5.0.0.0", "5.0.0.255"}, // neighbours
		{"FR", "5.0.2.0", "5.0.2.255"},                                 // a neighbour of another country
		{"US", "5.0.2.128", "5.0.3.255"}, {"US", "5.0.2.7", "5.0.2.9"}, // overlap
		{"EU", "6.0.0.0", "6.0.0.255"}, {"ZZ", "6.0.1.0", "6.0.1.255"}, {"d}", "6.0.2.0", "6.0.2.255"}, {"", "6.0.3.0", "6.0.3.255"},
		{"DE", "7.0.0.9", "7.0.0.1"}, {"DE", "7.0.0.1", "2a00::"},
		{"BR", "255.255.255.0", "255.255.255.255"}, {"BR", "255.255.255.255", "255.255.255.255"},
		{"NL", "2a00::", "2a00:0:ffff:ffff:ffff:ffff:ffff:ffff"}, {"NL", "2a00:1::", "2a00:1:ffff:ffff:ffff:ffff:ffff:ffff"},
		{"SE", "2a01::", "2a01::ff"}, // less than a /64
		{"JP", "3fff:ffff:ffff:ffff::", "3fff:ffff:ffff:ffff:ffff:ffff:ffff:ffff"},
	} {
		l.Add(r[0], netip.MustParseAddr(r[1]), netip.MustParseAddr(r[2]))
	}
	data, ranges, err := l.Encode()
	if err != nil {
		t.Fatal(err)
	}
	return data, ranges
}

func TestFind(t *testing.T) {
	data, ranges := sample(t)
	if ranges != 6 {
		t.Errorf("%d ranges", ranges)
	}
	list, err := Open(write(t, data))
	if err != nil {
		t.Fatal(err)
	}
	defer list.Close()
	for address, want := range map[string]string{
		"4.255.255.255": "", "5.0.0.0": "DE", "5.0.1.0": "DE", "5.0.1.255": "DE", "5.0.2.0": "FR", "5.0.2.8": "FR", "5.0.2.255": "FR",
		"5.0.3.0": "US", "5.0.3.255": "US", "5.0.4.0": "", "6.0.0.1": "", "6.0.1.1": "", "6.0.2.1": "", "7.0.0.1": "",
		"223.255.255.255": "", "255.255.255.255": "", // the second is no address of a computer
		"::ffff:5.0.0.1": "DE", "127.0.0.1": "", "10.0.0.1": "", "::1": "", "fe80::1%eth0": "", "fd00::1": "", "0.0.0.0": "",
		"29ff:ffff:ffff:ffff:ffff:ffff:ffff:ffff": "", "2a00::": "NL", "2a00:1:ffff:ffff:ffff:ffff:ffff:ffff": "NL", "2a00:2::": "", "2a01::1": "",
		"3fff:ffff:ffff:fffe::1": "", "3fff:ffff:ffff:ffff::1": "JP", "4000::": "",
	} {
		if got, err := list.Find(netip.MustParseAddr(address)); got != want || err != nil {
			t.Errorf("%s: %q instead of %q, %v", address, got, want, err)
		}
	}
	if got, err := list.Find(netip.Addr{}); got != "" || err != nil {
		t.Error(got, err)
	}
}

func TestDamagedFileIsNotLoaded(t *testing.T) {
	good, _ := sample(t)
	change := func(at int, b byte) []byte {
		data := append([]byte{}, good...)
		data[at] = b
		return data
	}
	for name, data := range map[string][]byte{
		"empty": {}, "only a start": good[:headerSize-1], "only the header": good[:headerSize], "cut off": good[:len(good)-1], "longer": append(change(0, 'b'), 0),
		"another format": change(len(magic)-2, '9'), "a wrong number": change(len(magic)+3, 200), "huge numbers": change(len(magic), 0xff),
		"no networks": append([]byte(magic), make([]byte, 8)...), "a web page": []byte("<html>not found, nothing of it is a list</html>"),
	} {
		if list, err := Open(write(t, data)); !errors.Is(err, ErrNotLoaded) {
			t.Errorf("%s: %v %v", name, list, err)
		}
	}
	for _, path := range []string{filepath.Join(t.TempDir(), "none"), t.TempDir()} {
		if _, err := Open(path); !errors.Is(err, ErrNotLoaded) {
			t.Errorf("%s: %v", path, err)
		}
	}
	// The size fits, but the content is anything: no other text than a code comes out, and the search ends.
	for i := headerSize; i < len(good); i++ {
		good[i] = '"'
	}
	list, err := Open(write(t, good))
	if err != nil {
		t.Fatal(err)
	}
	defer list.Close()
	for _, a := range []string{"34.34.34.34", "8.8.8.8", "2222:2222:2222:2222::1", "2a00::1"} {
		if got, err := list.Find(netip.MustParseAddr(a)); got != "" || err != nil {
			t.Errorf("%s: %q %v", a, got, err)
		}
	}
}

func TestNothingToEncode(t *testing.T) {
	var l List
	l.Add("DE", netip.MustParseAddr("5.0.0.0"), netip.MustParseAddr("5.0.0.255"))
	if _, _, err := l.Encode(); err == nil {
		t.Error("a list without IPv6 was accepted")
	}
}
