// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"errors"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestProxyBaseURL(t *testing.T) {
	hostname, err := os.Hostname()
	if err != nil {
		t.Skip("os.Hostname unavailable in this environment")
	}

	tests := []struct {
		name string
		addr string
		want string
	}{
		{"wildcard host with port", ":3142", "http://" + hostname + ":3142"},
		{"explicit wildcard IPv4", "0.0.0.0:3142", "http://" + hostname + ":3142"},
		{"explicit wildcard IPv6", "[::]:3142", "http://" + hostname + ":3142"},
		{"explicit host is used as-is", "192.168.1.5:3142", "http://192.168.1.5:3142"},
		{"explicit hostname is used as-is", "cache.internal:3142", "http://cache.internal:3142"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := proxyBaseURL(tt.addr); got != tt.want {
				t.Errorf("proxyBaseURL(%q) = %q, want %q", tt.addr, got, tt.want)
			}
		})
	}
}

func TestProxyHost(t *testing.T) {
	hostname, err := os.Hostname()
	if err != nil {
		t.Skip("os.Hostname unavailable in this environment")
	}

	tests := []struct {
		name string
		addr string
		want string
	}{
		{"wildcard host with port", ":3142", hostname},
		{"explicit wildcard IPv4", "0.0.0.0:3142", hostname},
		{"explicit host is used as-is", "192.168.1.5:3142", "192.168.1.5"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := proxyHost(tt.addr); got != tt.want {
				t.Errorf("proxyHost(%q) = %q, want %q", tt.addr, got, tt.want)
			}
		})
	}
}

func TestPrintSetupInstructions_ContainsBothSnippets(t *testing.T) {
	var buf strings.Builder

	printSetupInstructions(context.Background(), &buf, "cache.internal:3142", "/go", "/lxd", defaultLxdTLSAddr, nil, false)
	out := buf.String()

	for _, want := range []string{
		`Acquire::http::Proxy "http://cache.internal:3142";`,
		"also add Acquire::Retries::Delay",
		"Environment=SNAPPY_FORCE_API_URL=http://cache.internal:3142",
		"systemctl daemon-reload",
		"systemctl restart snapd",
		"go env -w GOPROXY=http://cache.internal:3142/go,direct",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q; got:\n%s", want, out)
		}
	}

	if strings.Contains(out, "lxc remote add") {
		t.Error("output should omit the LXD section when no remotes are configured")
	}
}

// TestPrintSetupInstructions_DockerPointer checks that the banner points
// at "pkgproxyctl setup docker" only while the Docker Hub mirror is on.
func TestPrintSetupInstructions_DockerPointer(t *testing.T) {
	for _, docker := range []bool{false, true} {
		var buf strings.Builder

		printSetupInstructions(context.Background(), &buf, "cache.internal:3142", "/go", "/lxd", defaultLxdTLSAddr, nil, docker)

		if got := strings.Contains(buf.String(), `"pkgproxyctl setup docker"`); got != docker {
			t.Errorf("docker=%v: output mentions setup docker = %v; got:\n%s", docker, got, buf.String())
		}
	}
}

func TestPrintSetupInstructions_LxdSectionOmittedWhenDisabled(t *testing.T) {
	var buf strings.Builder

	printSetupInstructions(context.Background(), &buf, "cache.internal:3142", "/go", "/lxd", defaultLxdTLSAddr, map[string]*url.URL{}, false)

	if strings.Contains(buf.String(), "lxc remote add") {
		t.Error("output should omit the LXD section for an empty (non-nil) remotes map too")
	}
}

func TestPrintSetupInstructions_LxdSectionListsRemotes(t *testing.T) {
	var buf strings.Builder

	remotes := map[string]*url.URL{
		"images": mustParseURL(t, "https://images.lxd.canonical.com"),
		"ubuntu": mustParseURL(t, "https://cloud-images.ubuntu.com/releases"),
	}

	printSetupInstructions(context.Background(), &buf, "cache.internal:3142", "/go", "/lxd", ":3143", remotes, false)
	out := buf.String()

	for _, want := range []string{
		`lxc remote add images 'https://cache.internal:3143/lxd/images' --protocol=simplestreams`,
		`lxc remote add ubuntu 'https://cache.internal:3143/lxd/ubuntu' --protocol=simplestreams`,
		`curl -fsS http://cache.internal:3142/pkgproxy-lxd-cert.pem -o "$LXC_CONF_DIR/servercerts/images.crt"`,
		`curl -fsS http://cache.internal:3142/pkgproxy-lxd-cert.pem -o "$LXC_CONF_DIR/servercerts/ubuntu.crt"`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q; got:\n%s", want, out)
		}
	}
}

func TestPrintSetupInstructions_LxdSectionWarnsWhenTLSOff(t *testing.T) {
	var buf strings.Builder

	remotes := map[string]*url.URL{
		"images": mustParseURL(t, "https://images.lxd.canonical.com"),
	}

	printSetupInstructions(context.Background(), &buf, "cache.internal:3142", "/go", "/lxd", offSentinel, remotes, false)
	out := buf.String()

	if strings.Contains(out, "lxc remote add") {
		t.Errorf("output should print no (broken) lxc remote add command when TLS is off; got:\n%s", out)
	}

	if !strings.Contains(out, `-lxd-tls-addr is "off"`) {
		t.Errorf("output missing the TLS-off warning; got:\n%s", out)
	}
}

func TestLxdRemoteBaseURL(t *testing.T) {
	tests := []struct {
		name     string
		addr     string
		tlsAddr  string
		wantBase string
		wantOK   bool
	}{
		{"tls enabled, explicit host", "cache.internal:3142", ":3143", "https://cache.internal:3143", true},
		{"tls off has no working base", "cache.internal:3142", offSentinel, "", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			base, ok := lxdRemoteBaseURL(tt.addr, tt.tlsAddr)
			if base != tt.wantBase || ok != tt.wantOK {
				t.Errorf("lxdRemoteBaseURL(%q, %q) = %q, %v, want %q, %v", tt.addr, tt.tlsAddr, base, ok, tt.wantBase, tt.wantOK)
			}
		})
	}
}

// TestLxdRemoteInstructionLines_ConvergesOnPkgproxy guards the behavior
// requested after live testing: a remote name pkgproxy wants to use
// (e.g. one of the craft-com.ubuntu.cloud-buildd* defaults) can already
// exist, registered by a different tool and pointing at the real
// upstream (confirmed live, craft-providers does exactly this). The
// generated script must actively repoint it at pkgproxy — query the
// existing address, remove it if different, then add it pointing at
// pkgproxy — not just leave a foreign remote alone and silently forfeit
// caching for it. pkgproxy can always do this safely because it already
// has the real upstream URL in hand (see the undo counterpart below).
func TestLxdRemoteInstructionLines_ConvergesOnPkgproxy(t *testing.T) {
	remotes := map[string]*url.URL{
		"craft-com.ubuntu.cloud-buildd": mustParseURL(t, "https://cloud-images.ubuntu.com/buildd/releases"),
	}

	lines := lxdRemoteInstructionLines(t.Context(), "https://host:3143", "/lxd", "http://host:3142/pkgproxy-lxd-cert.pem", remotes, false)
	joined := strings.Join(lines, "\n")

	for _, want := range []string{
		"EXISTING=$(lxc remote list --format csv",
		`!= 'https://host:3143/lxd/craft-com.ubuntu.cloud-buildd' ] && lxc remote remove craft-com.ubuntu.cloud-buildd`,
		`lxc remote add craft-com.ubuntu.cloud-buildd 'https://host:3143/lxd/craft-com.ubuntu.cloud-buildd' --protocol=simplestreams`,
		"curl -fsS http://host:3142/pkgproxy-lxd-cert.pem",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("apply script missing %q; got:\n%s", want, joined)
		}
	}
}

// TestLxdRemoteInstructionLines_UndoTouchesOnlyPkgproxyRemotes is the
// undo-direction counterpart: it acts only on a remote whose URL is
// pkgproxy's for it, on any host and port. A craft-providers remote is
// pointed back at its real upstream, which pkgproxy already knows, while
// pkgproxy's own remotes are removed, so that undo never adds a remote
// the user did not have. Either way the pinned certificate goes.
func TestLxdRemoteInstructionLines_UndoTouchesOnlyPkgproxyRemotes(t *testing.T) {
	remotes := map[string]*url.URL{
		"craft-com.ubuntu.cloud-buildd": mustParseURL(t, "https://cloud-images.ubuntu.com/buildd/releases"),
		"pkgproxy-ubuntu":               mustParseURL(t, "https://cloud-images.ubuntu.com/releases"),
	}

	lines := lxdRemoteInstructionLines(t.Context(), "https://host:3143", "/lxd", "http://host:3142/pkgproxy-lxd-cert.pem", remotes, true)
	joined := strings.Join(lines, "\n")

	for _, want := range []string{
		`EXISTING=$(lxc remote list --format csv 2>/dev/null | awk -F, -v n='craft-com.ubuntu.cloud-buildd' '$1==n{print $2; exit}')`,
		`case "$EXISTING" in https://*'/lxd/craft-com.ubuntu.cloud-buildd') lxc remote remove craft-com.ubuntu.cloud-buildd && rm -f "$LXC_CONF_DIR/servercerts/craft-com.ubuntu.cloud-buildd.crt" && lxc remote add craft-com.ubuntu.cloud-buildd 'https://cloud-images.ubuntu.com/buildd/releases' --protocol=simplestreams ;; esac`,
		`case "$EXISTING" in https://*'/lxd/pkgproxy-ubuntu') lxc remote remove pkgproxy-ubuntu && rm -f "$LXC_CONF_DIR/servercerts/pkgproxy-ubuntu.crt" ;; esac`,
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("undo script missing %q; got:\n%s", want, joined)
		}
	}

	if strings.Contains(joined, "curl") || strings.Contains(joined, "lxc remote add pkgproxy-ubuntu") {
		t.Errorf("undo script should neither fetch the certificate nor add pkgproxy's own remotes; got:\n%s", joined)
	}
}

// TestLxdRemoteInstructionLines_RefusesRoot guards a real bug found
// live (gitlab.com/zygoon/pkgproxy#25): unlike "setup apt", "setup snap"
// and "setup docker", "setup lxd-remote" only ever edits the invoking
// user's own ~/.config/lxc, never a system file — piped to `sudo sh` out
// of the same habit those commands require, sudo resets $HOME to
// /root, so the script "succeeds" with no error but silently registers
// the remote where the real (unprivileged) user's lxc/snapcraft will
// never see it. Both the apply and undo directions must refuse to run
// under sudo, as the very first line, before $HOME is ever consulted.
func TestLxdRemoteInstructionLines_RefusesRoot(t *testing.T) {
	remotes := map[string]*url.URL{
		"craft-com.ubuntu.cloud-buildd": mustParseURL(t, "https://cloud-images.ubuntu.com/buildd/releases"),
	}

	for _, tc := range []struct {
		name string
		undo bool
	}{
		{name: "apply", undo: false},
		{name: "undo", undo: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			lines := lxdRemoteInstructionLines(t.Context(), "https://host:3143", "/lxd", "http://host:3142/pkgproxy-lxd-cert.pem", remotes, tc.undo)

			if len(lines) == 0 || lines[0] != lxdRemoteRootGuardScript(t.Context()) {
				t.Fatalf("first line = %q, want the root guard %q", lines[0], lxdRemoteRootGuardScript(t.Context()))
			}
		})
	}
}

// TestLxdRemoteRootGuardScript_ActuallyExitsAsRoot behaviorally verifies
// lxdRemoteRootGuardScript, not just its text: run under `sh` with `id`
// faked to report uid 0 (so the test doesn't need real root), it must
// exit non-zero and say something on stderr, before doing anything else.
// A root login (uid 0 without SUDO_USER) must pass the guard, because
// image-garden guests and CI run lxc as plain root.
// A string-match test alone (TestLxdRemoteInstructionLines_RefusesRoot)
// wouldn't catch a shell-quoting mistake that made the guard a silent
// no-op.
func TestLxdRemoteRootGuardScript_ActuallyExitsUnderSudo(t *testing.T) {
	shPath, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("sh not available in this environment")
	}

	fakeBin := t.TempDir()
	fakeID := filepath.Join(fakeBin, "id")

	if err := os.WriteFile(fakeID, []byte("#!/bin/sh\necho 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	run := func(sudoUser string) ([]byte, error) {
		cmd := exec.Command(shPath, "-c", lxdRemoteRootGuardScript(t.Context())+"; echo REACHED")

		cmd.Env = append(os.Environ(), "PATH="+fakeBin+string(os.PathListSeparator)+os.Getenv("PATH"), "SUDO_USER="+sudoUser)

		return cmd.CombinedOutput()
	}

	if out, err := run(""); err != nil || !strings.Contains(string(out), "REACHED") {
		t.Fatalf("guard blocked a plain root login: err = %v, output:\n%s", err, out)
	}

	out, err := run("alice")

	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) || exitErr.ExitCode() != 1 {
		t.Fatalf("guard script exit = %v, want exit code 1; output:\n%s", err, out)
	}

	if strings.Contains(string(out), "REACHED") {
		t.Errorf("guard script did not stop execution; output:\n%s", out)
	}

	if !strings.Contains(string(out), "not with sudo") {
		t.Errorf("guard script output missing the explanatory message; got:\n%s", out)
	}
}

func mustParseURL(t *testing.T, raw string) *url.URL {
	t.Helper()

	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}

	return u
}
