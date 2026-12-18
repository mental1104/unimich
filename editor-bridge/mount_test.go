package main

import (
	"context"
	"net/netip"
	"os"
	"path/filepath"
	"testing"
)

func TestShareRoot(t *testing.T) {
	ip := netip.MustParseAddr("192.168.1.5")
	for _, tc := range []struct {
		host string
		ips  []netip.Addr
		ok   bool
	}{
		{"studio-nas", []netip.Addr{ip}, true},
		{"studio-nas", []netip.Addr{ip.Next()}, false},
		{"studio-nas", []netip.Addr{ip, ip.Next()}, false},
		{"studio-nas", nil, false},
		{"host\\other", []netip.Addr{ip}, false},
		{"name@host", []netip.Addr{ip}, false},
	} {
		root, err := shareRoot(tc.host, ip, func(context.Context, string, string) ([]netip.Addr, error) { return tc.ips, nil })
		if (err == nil) != tc.ok || tc.ok && root != "\\\\studio-nas\\home" {
			t.Fatal(tc, root, err)
		}
	}
}

func TestCheckAllPaths(t *testing.T) {
	media := t.TempDir()
	music := filepath.Join(media, "music")
	for _, name := range []string{"Originals", "Resolve", "music"} {
		if checkMountPaths(media, music) == nil {
			t.Fatal("accepted missing directory", name)
		}
		if err := os.Mkdir(filepath.Join(media, name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := checkMountPaths(media, music); err != nil {
		t.Fatal(err)
	}
}

func TestMountDisabledOrNotConfigured(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	dir := filepath.Join(home, ".config", "unimich")
	if err := mountResolve(nil); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		data string
		skip bool
	}{
		{"{\"ResolveAutoMount\":false}", true},
		{"{\"Host\":\"203.0.113.8\"}", false},
		{"{\"ResolveAutoMount\":true,\"Host\":\"invalid\"}", false},
		{"{", false},
	} {
		if err := os.WriteFile(filepath.Join(dir, "resolve.json"), []byte(tc.data), 0600); err != nil {
			t.Fatal(err)
		}
		if err := mountResolve(nil); (err == nil) != tc.skip {
			t.Fatal(tc, err)
		}
	}
}
