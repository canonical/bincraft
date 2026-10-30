// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestPrintDockerInstructions_PipedApply(t *testing.T) {
	var buf bytes.Buffer

	printDockerInstructions(context.Background(), &buf, "cache.internal:3142", false)

	out := buf.String()

	for _, want := range []string{
		"http://cache.internal:3142",
		"/etc/docker/daemon.json",
		"/var/snap/docker/current/config/daemon.json",
		"systemctl restart docker",
		"snap restart docker",
		"registry-mirrors",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("apply output missing %q; got:\n%s", want, out)
		}
	}
}

func TestPrintDockerInstructions_PipedUndo(t *testing.T) {
	var buf bytes.Buffer

	printDockerInstructions(context.Background(), &buf, "cache.internal:3142", true)

	out := buf.String()

	for _, want := range []string{"http://cache.internal:3142", "sed -z -E", "$RESTART"} {
		if !strings.Contains(out, want) {
			t.Errorf("undo output missing %q; got:\n%s", want, out)
		}
	}

	if strings.Contains(out, `printf '{`) {
		t.Errorf("undo output should not write a new daemon.json; got:\n%s", out)
	}
}

func TestDockerMirrorURLHasNoPath(t *testing.T) {
	// Docker rejects a registry mirror URL with a path component.
	if got := dockerMirrorURL("cache.internal:3142"); got != "http://cache.internal:3142" {
		t.Errorf("dockerMirrorURL = %q", got)
	}
}

// runDockerScript runs script with its root check dropped and its daemon
// configuration file pointed at path, returning what the restart command
// would have been given.
func runDockerScript(t *testing.T, script []string, daemonJSON string) {
	t.Helper()

	var kept []string

	for _, line := range script {
		switch {
		case strings.HasPrefix(line, `[ "$(id -u)" = 0 ]`):
			// not running as root in a test
			kept = append(kept, strings.SplitN(line, "\n", 2)[1])
		default:
			kept = append(kept, line)
		}
	}

	text := strings.Join(kept, "\n")
	text = strings.Replace(text, "if [ -d /var/snap/docker/current/config ]; then DAEMON_JSON=/var/snap/docker/current/config/daemon.json; RESTART=\"snap restart docker\"; else DAEMON_JSON=/etc/docker/daemon.json; RESTART=\"systemctl restart docker\"; fi",
		"DAEMON_JSON="+shellQuote(daemonJSON)+"; RESTART=true", 1)

	if !strings.Contains(text, shellQuote(daemonJSON)) {
		t.Fatalf("test could not redirect the daemon configuration file; script:\n%s", text)
	}

	out, err := exec.Command("sh", "-ec", text).CombinedOutput()
	if err != nil {
		t.Fatalf("script failed: %v\n%s\nscript:\n%s", err, out, text)
	}
}

func TestDockerScripts_EditDaemonJSON(t *testing.T) {
	if _, err := exec.LookPath("sed"); err != nil {
		t.Skip("sed not installed")
	}

	const mirror = "http://cache.internal:3142"

	normalize := func(t *testing.T, path string) string {
		t.Helper()

		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}

		var v any

		if err := json.Unmarshal(data, &v); err != nil {
			t.Fatalf("invalid JSON: %v\n%s", err, data)
		}

		out, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}

		return string(out)
	}

	path := filepath.Join(t.TempDir(), "sub", "daemon.json")

	runDockerScript(t, dockerApplyScript(t.Context(), mirror), path)

	if got, want := normalize(t, path), `{"registry-mirrors":["`+mirror+`"]}`; got != want {
		t.Errorf("fresh apply = %s, want %s", got, want)
	}

	runDockerScript(t, dockerApplyScript(t.Context(), mirror), path)

	if got, want := normalize(t, path), `{"registry-mirrors":["`+mirror+`"]}`; got != want {
		t.Errorf("repeated apply = %s, want %s", got, want)
	}

	if err := os.WriteFile(path, []byte(`{"log-level":"debug","registry-mirrors":["https://other","`+mirror+`"]}`), 0o600); err != nil {
		t.Fatal(err)
	}

	runDockerScript(t, dockerApplyScript(t.Context(), mirror), path)

	if got, want := normalize(t, path), `{"log-level":"debug","registry-mirrors":["`+mirror+`","https://other"]}`; got != want {
		t.Errorf("apply to existing = %s, want %s (ours first, the rest kept)", got, want)
	}

	runDockerScript(t, dockerUndoScript(t.Context(), mirror), path)

	if got, want := normalize(t, path), `{"log-level":"debug","registry-mirrors":["https://other"]}`; got != want {
		t.Errorf("undo = %s, want %s", got, want)
	}

	if err := os.WriteFile(path, []byte(`{"registry-mirrors":["`+mirror+`"]}`), 0o600); err != nil {
		t.Fatal(err)
	}

	runDockerScript(t, dockerUndoScript(t.Context(), mirror), path)

	if got := normalize(t, path); got != `{}` {
		t.Errorf("undo of the only mirror = %s, want no registry-mirrors key", got)
	}

	// Undo drops the key it leaves empty, wherever it is, and keeps
	// every other setting.
	for _, tc := range []struct{ name, in, want string }{
		{"key first", `{"registry-mirrors": ["` + mirror + `"], "log-level": "debug"}`, `{"log-level":"debug"}`},
		{"key last", "{\n  \"log-level\": \"debug\",\n  \"registry-mirrors\": [\n    \"" + mirror + "\"\n  ]\n}\n", `{"log-level":"debug"}`},
		{"key between", `{"a": 1, "registry-mirrors": ["` + mirror + `"], "b": 2}`, `{"a":1,"b":2}`},
		{"other mirrors kept", `{"registry-mirrors": ["` + mirror + `", "https://other"]}`, `{"registry-mirrors":["https://other"]}`},
	} {
		if err := os.WriteFile(path, []byte(tc.in), 0o600); err != nil {
			t.Fatal(err)
		}

		runDockerScript(t, dockerUndoScript(t.Context(), mirror), path)

		if got := normalize(t, path); got != tc.want {
			t.Errorf("undo of %s = %s, want %s", tc.name, got, tc.want)
		}
	}

	for _, tc := range []struct{ name, in, want string }{
		{"empty object", "{}\n", `{"registry-mirrors":["` + mirror + `"]}`},
		{"no key", "{\n  \"log-level\": \"debug\"\n}\n", `{"log-level":"debug","registry-mirrors":["` + mirror + `"]}`},
		{"empty list", `{"registry-mirrors": []}`, `{"registry-mirrors":["` + mirror + `"]}`},
		{"multi-line list", "{\n  \"registry-mirrors\": [\n    \"https://other\"\n  ]\n}\n", `{"registry-mirrors":["` + mirror + `","https://other"]}`},
	} {
		if err := os.WriteFile(path, []byte(tc.in), 0o600); err != nil {
			t.Fatal(err)
		}

		runDockerScript(t, dockerApplyScript(t.Context(), mirror), path)

		if got := normalize(t, path); got != tc.want {
			t.Errorf("apply to %s = %s, want %s", tc.name, got, tc.want)
		}
	}

	// Undo with no configuration file at all is a no-op.
	missing := filepath.Join(t.TempDir(), "daemon.json")
	runDockerScript(t, dockerUndoScript(t.Context(), mirror), missing)

	if _, err := os.Stat(missing); err == nil {
		t.Error("undo created a daemon.json")
	}
}

func TestCtlSetupDocker_Help(t *testing.T) {
	inv := invoke(t, ctlName, setupSubcommandName, dockerSetupSubcommandName, "-h")
	check(t,
		inv.ExpectExitCode(64),
		inv.ExpectStdout(""),
		inv.ExpectStderr(`<IGNORE>
Usage: pkgproxyctl setup docker [OPTIONS]

Print how to make the Docker daemon pull Docker Hub images through
pkgproxy.

On a terminal it explains each step. Otherwise it prints only the
commands, ready to be piped to sh.

Available options:
  -addr string
    <TAB>pkgproxy's -addr; taken from the running pkgproxy when not given (default ":3142")
  -undo
    <TAB>print commands to undo this setup instead of applying it
`))
}

// TestCtlSetupDocker checks the parts of the piped script that carry the
// mirror URL; TestPrintDockerInstructions_* cover the script's logic.
func TestCtlSetupDocker(t *testing.T) {
	noDaemon(t)

	inv := invoke(t, ctlName, setupSubcommandName, dockerSetupSubcommandName, "-addr", testAddr)
	check(t,
		inv.ExpectExitCode(0),
		inv.ExpectStdoutFragment(`printf '{\n  "registry-mirrors": [%s]\n}\n' '"http://192.0.2.1:3142"' > "$DAEMON_JSON"`),
		inv.ExpectStdoutFragment(`sed -z -E -e 's#"http:\/\/192\.0\.2\.1:3142"[[:space:]]*,`),
		inv.ExpectStderr(""))
}

func TestCtlSetupDocker_Undo(t *testing.T) {
	noDaemon(t)

	inv := invoke(t, ctlName, setupSubcommandName, dockerSetupSubcommandName, "-addr", testAddr, "-undo")
	check(t,
		inv.ExpectExitCode(0),
		inv.ExpectStdoutFragment(`[ -s "$DAEMON_JSON" ] || exit 0`),
		inv.ExpectStdoutFragment(`! grep -qF '"http://192.0.2.1:3142"' "$DAEMON_JSON.pkgproxy"`),
		inv.ExpectStderr(""))
}
