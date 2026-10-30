// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"context"
	"strings"
	"testing"
)

// TestPrintAptInstructions_UndoPipedRemovesConfFile verifies that
// "setup apt -undo" prints only the command that removes aptConfPath when
// stdout is not a TTY, and none of the apply-mode commands.
func TestPrintAptInstructions_UndoPipedRemovesConfFile(t *testing.T) {
	var buf bytes.Buffer

	printAptInstructions(context.Background(), &buf, "", true)

	out := buf.String()

	if !strings.Contains(out, "rm -f "+aptConfPath) {
		t.Errorf("undo output missing %q; got:\n%s", "rm -f "+aptConfPath, out)
	}

	if strings.Contains(out, "Acquire::http::Proxy") {
		t.Errorf("undo output should not contain apply-mode content; got:\n%s", out)
	}
}

func TestPrintAptInstructions_PipedUsesConfiguredAddr(t *testing.T) {
	var buf bytes.Buffer

	printAptInstructions(context.Background(), &buf, ":3142", false)

	out := buf.String()
	if !strings.Contains(out, `Acquire::http::Proxy "http://`) || !strings.Contains(out, `:3142";`) {
		t.Errorf("apply output should contain proxy URL with configured port; got:\n%s", out)
	}
}

// TestPrintSnapInstructions_UndoPipedRemovesConfFile verifies that
// "setup snap -undo" prints the commands that remove snapdConfPath and
// restart snapd when stdout is not a TTY, and none of the apply-mode
// commands.
func TestPrintSnapInstructions_UndoPipedRemovesConfFile(t *testing.T) {
	var buf bytes.Buffer

	printSnapInstructions(context.Background(), &buf, "", true)

	out := buf.String()

	for _, want := range []string{
		"rm -f " + snapdConfPath,
		"systemctl daemon-reload",
		"systemctl restart snapd",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("undo output missing %q; got:\n%s", want, out)
		}
	}

	if strings.Contains(out, "SNAPPY_FORCE_API_URL") {
		t.Errorf("undo output should not contain apply-mode content; got:\n%s", out)
	}
}

func TestPrintSnapInstructions_PipedUsesConfiguredAddr(t *testing.T) {
	var buf bytes.Buffer

	printSnapInstructions(context.Background(), &buf, ":3142", false)

	out := buf.String()
	if !strings.Contains(out, `Environment=SNAPPY_FORCE_API_URL=http://`) || !strings.Contains(out, `:3142`) {
		t.Errorf("apply output should contain snapd URL with configured port; got:\n%s", out)
	}
}

// TestPrintGoInstructions_UndoPipedUnsetsGoproxy verifies that
// "setup go -undo" prints only goEnvUnsetScript, which runs "go env -u
// GOPROXY" when there is a go env file, in the block that encloses every
// piped script, when stdout is not a TTY, and none of the apply-mode
// commands.
func TestPrintGoInstructions_UndoPipedUnsetsGoproxy(t *testing.T) {
	var buf bytes.Buffer

	printGoInstructions(context.Background(), &buf, "", "/go", true)

	out := buf.String()

	if want := scriptBegin + "\n" + goEnvUnsetScript + "\n" + scriptEnd + "\n"; out != want {
		t.Errorf("undo output = %q, want %q", out, want)
	}
}

// TestPrintLxdInstructions_UndoStandaloneDeletesProfile verifies that
// "setup lxd -undo" (no -project) prints the command that deletes the
// standalone "pkgproxy" profile when stdout is not a TTY, and does not
// look for the bridge. Also asks pkgproxy's own admin API to
// remove the host-side provisioning files the apply path's disk devices
// bind-mount from (see internal/lxdprovision) — no root needed for
// either command, only access to LXD's socket, which the first line
// checks (lxdSocketGuardScript).
func TestPrintLxdInstructions_UndoStandaloneDeletesProfile(t *testing.T) {
	var buf bytes.Buffer

	printLxdInstructions(context.Background(), &buf, "", "", true)

	out := buf.String()

	want := scriptBegin + "\n" +
		lxdSocketGuardScript(context.Background(), lxdSocketPath()) + "\n" +
		"if lxc profile show local:" + defaultLxdProfileName + " >/dev/null 2>&1; then lxc profile delete local:" + defaultLxdProfileName + "; fi\n" +
		renderProvisionRemoveCommand() + "\n" +
		scriptEnd + "\n"
	if out != want {
		t.Errorf("undo output = %q, want %q", out, want)
	}
}

// TestPrintLxdInstructions_UndoProjectUnsetsConfigKeys verifies that
// "setup lxd -project <name> -undo" prints the "lxc profile unset"/"lxc
// profile device remove" commands clearing the config key and two disk
// devices the apply path's PATCH sets, plus the admin-API call removing
// the provisioning files, and no PATCH or cleanup command.
func TestPrintLxdInstructions_UndoProjectUnsetsConfigKeys(t *testing.T) {
	var buf bytes.Buffer

	printLxdInstructions(context.Background(), &buf, "", "myproject", true)

	out := buf.String()

	for _, want := range []string{
		"lxc profile unset local:default environment.GOPROXY --project myproject",
		"lxc profile unset local:default raw.lxc --project myproject",
		"if lxc profile device get local:default " + lxdAptDeviceName + " type --project myproject >/dev/null 2>&1; then lxc profile device remove local:default " + lxdAptDeviceName + " --project myproject; fi",
		"if lxc profile device get local:default " + lxdSnapdDeviceName + " type --project myproject >/dev/null 2>&1; then lxc profile device remove local:default " + lxdSnapdDeviceName + " --project myproject; fi",
		"-X DELETE http://localhost/pkgproxy/v1/lxd-provision",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("undo output missing %q; got:\n%s", want, out)
		}
	}

	if strings.Contains(out, "-X PATCH") || strings.Contains(out, "base-instance") {
		t.Errorf("undo output should not contain apply-mode PATCH/cleanup commands; got:\n%s", out)
	}
}

// TestPrintLxdRemoteInstructions_ApplyPipedListsRemoteAddCommands
// verifies that "setup lxd-remote" prints one `lxc remote add` command
// per configured remote, in name order, when stdout is not a TTY.
func TestPrintLxdRemoteInstructions_ApplyPipedListsRemoteAddCommands(t *testing.T) {
	var buf bytes.Buffer

	remotes, err := resolveLxdRemotes(lxdRemoteFlag{})
	if err != nil {
		t.Fatal(err)
	}

	printLxdRemoteInstructions(context.Background(), &buf, "cache.internal:3142", "/lxd", defaultLxdTLSAddr, remotes, false)

	out := buf.String()

	for _, want := range []string{
		`lxc remote add pkgproxy-images 'https://cache.internal:3143/lxd/pkgproxy-images' --protocol=simplestreams`,
		`lxc remote add pkgproxy-ubuntu 'https://cache.internal:3143/lxd/pkgproxy-ubuntu' --protocol=simplestreams`,
		`lxc remote add pkgproxy-ubuntu-daily 'https://cache.internal:3143/lxd/pkgproxy-ubuntu-daily' --protocol=simplestreams`,
		`lxc remote add craft-com.ubuntu.cloud-buildd 'https://cache.internal:3143/lxd/craft-com.ubuntu.cloud-buildd' --protocol=simplestreams`,
		`lxc remote add craft-com.ubuntu.cloud-buildd-daily 'https://cache.internal:3143/lxd/craft-com.ubuntu.cloud-buildd-daily' --protocol=simplestreams`,
		`curl -fsS http://cache.internal:3142/pkgproxy-lxd-cert.pem -o "$LXC_CONF_DIR/servercerts/pkgproxy-images.crt"`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("apply output missing %q; got:\n%s", want, out)
		}
	}
}

// TestPrintLxdRemoteInstructions_UndoPipedListsRemoteRemoveCommands
// verifies that "setup lxd-remote -undo" prints, per configured remote,
// the `lxc remote remove` that runs only when the remote points at
// pkgproxy (TestLxdRemoteInstructionLines_UndoTouchesOnlyPkgproxyRemotes
// covers what else it does), and nothing at all for a remote that isn't
// in the configured set.
func TestPrintLxdRemoteInstructions_UndoPipedListsRemoteRemoveCommands(t *testing.T) {
	var buf bytes.Buffer

	remotes, err := resolveLxdRemotes(lxdRemoteFlag{entries: []string{"pkgproxy-images="}})
	if err != nil {
		t.Fatal(err)
	}

	printLxdRemoteInstructions(context.Background(), &buf, "cache.internal:3142", "/lxd", defaultLxdTLSAddr, remotes, true)

	out := buf.String()

	if !strings.Contains(out, "lxc remote remove pkgproxy-ubuntu") || !strings.Contains(out, "lxc remote remove pkgproxy-ubuntu-daily") {
		t.Errorf("undo output missing expected remove commands; got:\n%s", out)
	}

	if strings.Contains(out, "pkgproxy-images") {
		t.Errorf("undo output should not mention \"pkgproxy-images\" at all — it was excluded from the configured set; got:\n%s", out)
	}
}

// TestPrintLxdRemoteInstructions_NoRemotesConfigured verifies that
// "setup lxd-remote -lxd-remote off" prints nothing to pipe when stdout is
// not a TTY: not even the block that encloses every piped script, as one
// with no command in it is not valid sh.
func TestPrintLxdRemoteInstructions_NoRemotesConfigured(t *testing.T) {
	var buf bytes.Buffer

	remotes, err := resolveLxdRemotes(lxdRemoteFlag{off: true})
	if err != nil {
		t.Fatal(err)
	}

	printLxdRemoteInstructions(context.Background(), &buf, "cache.internal:3142", "/lxd", defaultLxdTLSAddr, remotes, false)

	if buf.String() != "" {
		t.Errorf("piped output with no remotes configured = %q, want nothing", buf.String())
	}
}
