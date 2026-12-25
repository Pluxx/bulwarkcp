package siteops

import (
	"archive/tar"
	"bytes"
	"io"
	"net/netip"
	"slices"
	"strings"
	"testing"
)

func TestFilterTree(t *testing.T) {
	run := func(limits treeLimits, headers ...tar.Header) (names []string, err error) {
		var in, out bytes.Buffer
		w := tar.NewWriter(&in)
		for _, h := range headers {
			if err := w.WriteHeader(&h); err != nil {
				t.Fatal(err)
			}
			_, _ = io.CopyN(w, zeros{}, h.Size)
		}
		_ = w.Close()
		if err := filterTree(tar.NewReader(&in), tar.NewWriter(&out), limits); err != nil {
			return nil, err
		}
		r := tar.NewReader(&out)
		for h, err := r.Next(); err == nil; h, err = r.Next() {
			names = append(names, h.Name)
		}
		return names, nil
	}
	limits := treeLimits{files: 3, bytes: 100}
	names, err := run(limits,
		tar.Header{Typeflag: tar.TypeXGlobalHeader, PAXRecords: map[string]string{"comment": "commit"}},
		tar.Header{Typeflag: tar.TypeDir, Name: "a/"}, tar.Header{Typeflag: tar.TypeReg, Name: "a/.gitignore", Size: 100})
	if err != nil || !slices.Equal(names, []string{"a", "a/.gitignore"}) {
		t.Errorf("%q %v", names, err)
	}
	file := func(name string, size int64) tar.Header {
		return tar.Header{Typeflag: tar.TypeReg, Name: name, Size: size}
	}
	for name, headers := range map[string][]tar.Header{
		"size":       {file("a", 60), file("b", 60)},
		"count":      {file("a", 0), file("b", 0), file("c", 0), file("d", 0)},
		"git folder": {file("a/.GIT/config", 1)},
		"parent":     {file("../a", 1)},
	} {
		if _, err := run(limits, headers...); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestCopyArchive(t *testing.T) {
	archive := func(w io.Writer) error {
		if err := tar.NewWriter(w).Close(); err != nil {
			return err
		}
		_, err := w.Write(make([]byte, 10240)) // padding
		return err
	}
	if err := copyArchive(io.Discard, archive); err != nil {
		t.Error(err)
	}
	if err := copyArchive(io.Discard, func(w io.Writer) error { _ = archive(w); return io.ErrClosedPipe }); err == nil {
		t.Error("a failure of git got lost")
	}
}

func TestCheckPublic(t *testing.T) {
	for _, private := range []string{"127.0.0.1", "10.1.2.3", "169.254.169.254", "::1", "::ffff:192.168.1.1", "fd00:ec2::254", "fe80::1"} {
		wantCode(t, CheckPublic("git.example.com", []netip.Addr{netip.MustParseAddr("140.82.121.4"), netip.MustParseAddr(private)}), "invalid")
	}
	if err := CheckPublic("github.com", []netip.Addr{netip.MustParseAddr("140.82.121.4"), netip.MustParseAddr("2606:50c0::1")}); err != nil {
		t.Error(err)
	}
}

func TestRepositoryHost(t *testing.T) {
	for in, want := range map[string]string{"git@a.example:x/y": "a.example", "https://b.example:8443/x": "b.example"} {
		if host, overSSH := RepositoryHost(in); host != want || overSSH != strings.HasPrefix(in, "git@") {
			t.Errorf("%s: %s %v", in, host, overSSH)
		}
	}
}

func TestResolvers(t *testing.T) {
	got := Resolvers("# x\nnameserver 127.0.0.53\nnameserver fe80::1%eth0\nnameserver evil\noptions edns0\nnameserver")
	if !slices.Equal(got, []string{"127.0.0.53", "fe80::1"}) {
		t.Errorf("%q", got)
	}
}

func TestFirstContact(t *testing.T) {
	const key = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl"
	got, err := FirstContact("other.example "+key+"\n@cert-authority git.example "+key+"\n* "+key+"\ngit.example,x "+key+"\ngit.example "+key+"\n", "git.example")
	if err != nil || got != "git.example "+key+"\n" {
		t.Errorf("%q %v", got, err)
	}
	if _, err := FirstContact(strings.Repeat("git.example "+key+"\n", maxHostLines+1), "git.example"); err == nil {
		t.Error("accepted too many lines")
	}
}

func TestPrintable(t *testing.T) {
	if got := printable("a\u202egnp.php\n\u2066x\u0085\xff"); got != "agnp.php?x??" {
		t.Errorf("%q", got)
	}
}
