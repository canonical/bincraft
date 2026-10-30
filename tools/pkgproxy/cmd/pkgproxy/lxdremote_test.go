// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package main

import "testing"

func TestResolveLxdRemotes_Defaults(t *testing.T) {
	remotes, err := resolveLxdRemotes(lxdRemoteFlag{})
	if err != nil {
		t.Fatalf("resolveLxdRemotes: %v", err)
	}

	if len(remotes) != len(defaultLxdRemoteURLs) {
		t.Fatalf("got %d remotes, want %d defaults: %v", len(remotes), len(defaultLxdRemoteURLs), sortedRemoteNames(remotes))
	}

	for name, want := range defaultLxdRemoteURLs {
		u, ok := remotes[name]
		if !ok || u.String() != want {
			t.Errorf("remotes[%q] = %v, want %q", name, u, want)
		}
	}
}

func TestResolveLxdRemotes_Off(t *testing.T) {
	remotes, err := resolveLxdRemotes(lxdRemoteFlag{off: true})
	if err != nil {
		t.Fatalf("resolveLxdRemotes: %v", err)
	}

	if remotes != nil {
		t.Errorf("remotes = %v, want nil (disabled)", remotes)
	}
}

func TestResolveLxdRemotes_OverrideOneDefault(t *testing.T) {
	remotes, err := resolveLxdRemotes(lxdRemoteFlag{entries: []string{"pkgproxy-ubuntu=https://internal-mirror.example/ubuntu"}})
	if err != nil {
		t.Fatalf("resolveLxdRemotes: %v", err)
	}

	if len(remotes) != len(defaultLxdRemoteURLs) {
		t.Fatalf("got %d remotes, want %d (override keeps the rest)", len(remotes), len(defaultLxdRemoteURLs))
	}

	if u := remotes["pkgproxy-ubuntu"]; u == nil || u.String() != "https://internal-mirror.example/ubuntu" {
		t.Errorf("remotes[pkgproxy-ubuntu] = %v, want the override", u)
	}

	if u := remotes["pkgproxy-images"]; u == nil || u.String() != defaultLxdRemoteURLs["pkgproxy-images"] {
		t.Errorf("remotes[pkgproxy-images] = %v, want the untouched default", u)
	}
}

func TestResolveLxdRemotes_RemoveOneDefault(t *testing.T) {
	remotes, err := resolveLxdRemotes(lxdRemoteFlag{entries: []string{"pkgproxy-images="}})
	if err != nil {
		t.Fatalf("resolveLxdRemotes: %v", err)
	}

	if _, ok := remotes["pkgproxy-images"]; ok {
		t.Errorf("remotes[pkgproxy-images] still present, want removed")
	}

	if len(remotes) != len(defaultLxdRemoteURLs)-1 {
		t.Fatalf("got %d remotes, want %d (one removed)", len(remotes), len(defaultLxdRemoteURLs)-1)
	}
}

func TestResolveLxdRemotes_AddNew(t *testing.T) {
	remotes, err := resolveLxdRemotes(lxdRemoteFlag{entries: []string{"internal=https://internal.example/simplestreams"}})
	if err != nil {
		t.Fatalf("resolveLxdRemotes: %v", err)
	}

	if len(remotes) != len(defaultLxdRemoteURLs)+1 {
		t.Fatalf("got %d remotes, want %d (defaults plus one)", len(remotes), len(defaultLxdRemoteURLs)+1)
	}

	if u := remotes["internal"]; u == nil || u.String() != "https://internal.example/simplestreams" {
		t.Errorf("remotes[internal] = %v", u)
	}
}

func TestResolveLxdRemotes_LaterEntryWins(t *testing.T) {
	remotes, err := resolveLxdRemotes(lxdRemoteFlag{entries: []string{"pkgproxy-images=", "pkgproxy-images=https://second.example"}})
	if err != nil {
		t.Fatalf("resolveLxdRemotes: %v", err)
	}

	if u := remotes["pkgproxy-images"]; u == nil || u.String() != "https://second.example" {
		t.Errorf("remotes[pkgproxy-images] = %v, want the later entry to win", u)
	}
}

func TestResolveLxdRemotes_InvalidEntryNoEquals(t *testing.T) {
	var f lxdRemoteFlag
	if err := f.Set("no-equals-sign"); err == nil {
		t.Fatal("Set: want error for an entry with no \"=\"")
	}
}

func TestResolveLxdRemotes_InvalidRemoteName(t *testing.T) {
	for _, name := range []string{"", "a/b", ".", ".."} {
		var f lxdRemoteFlag
		if err := f.Set(name + "=https://example.com"); err != nil {
			t.Fatalf("Set(%q): %v", name, err)
		}

		if _, err := resolveLxdRemotes(f); err == nil {
			t.Errorf("resolveLxdRemotes with remote name %q: want error", name)
		}
	}
}

func TestResolveLxdRemotes_InvalidURL(t *testing.T) {
	var f lxdRemoteFlag
	if err := f.Set("x=://not a url"); err != nil {
		t.Fatalf("Set: %v", err)
	}

	if _, err := resolveLxdRemotes(f); err == nil {
		t.Fatal("resolveLxdRemotes: want error for a malformed URL")
	}
}

func TestLxdRemoteFlag_String(t *testing.T) {
	var f lxdRemoteFlag
	if got := f.String(); got != "" {
		t.Errorf("zero value String() = %q, want empty", got)
	}

	_ = f.Set("off")

	if got := f.String(); got != "off" {
		t.Errorf("off String() = %q, want \"off\"", got)
	}
}
