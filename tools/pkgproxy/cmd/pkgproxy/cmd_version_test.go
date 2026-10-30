// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"net/http"
	"path/filepath"
	"testing"

	"golang.org/x/text/language"

	"gitlab.com/zygoon/pkgproxy/internal/statsapi"
)

// withCtlVersion makes pkgproxyctl report version as its own for the rest
// of the test, outside a snap unless the test sets snap variables itself.
func withCtlVersion(t *testing.T, version string) {
	t.Helper()

	old := ctlBuildVersion
	ctlBuildVersion = func() string { return version }

	t.Cleanup(func() { ctlBuildVersion = old })

	t.Setenv(snapInstanceNameEnvVar, "")
	t.Setenv(snapVersionEnvVar, "")
	t.Setenv(snapRevisionEnvVar, "")
}

// versionDaemon serves a fake daemon's stats socket reporting version at
// /pkgproxy/v1/info, where pkgproxyctl looks for it by default.
func versionDaemon(t *testing.T, version string) {
	t.Helper()

	sockPath := unixServer(t, &statsapi.Handler{Info: statsapi.Info{Addr: ":3142", LXDTLSAddr: ":3143", SetupPage: true, Version: version}})
	t.Setenv(snapCommonEnvVar, filepath.Dir(sockPath))
}

func TestCtlVersion_SameBuild(t *testing.T) {
	withCtlVersion(t, "v0.9.0")
	versionDaemon(t, "v0.9.0")

	inv := invoke(t, ctlName, versionSubcommandName)
	check(t,
		inv.ExpectExitCode(0),
		inv.ExpectStdout("pkgproxyctl  v0.9.0\npkgproxy     v0.9.0\n"),
		inv.ExpectStderr(""))
}

func TestCtlVersion_InSnap(t *testing.T) {
	withCtlVersion(t, "v0.9.0")
	versionDaemon(t, "v0.9.0")

	t.Setenv(snapInstanceNameEnvVar, "pkgproxy")
	t.Setenv(snapVersionEnvVar, "0.9.0")
	t.Setenv(snapRevisionEnvVar, "123")

	inv := invoke(t, ctlName, versionSubcommandName)
	check(t,
		inv.ExpectExitCode(0),
		inv.ExpectStdout("pkgproxyctl  v0.9.0\npkgproxy     v0.9.0\nsnap         0.9.0, revision 123\n"),
		inv.ExpectStderr(""))
}

func TestCtlVersion_OtherBuild(t *testing.T) {
	withCtlVersion(t, "v0.9.1-0.20261023095609-14117b5dc63a")
	versionDaemon(t, "v0.9.0")

	inv := invoke(t, ctlName, versionSubcommandName)
	check(t,
		inv.ExpectExitCode(0),
		inv.ExpectStdout("pkgproxyctl  v0.9.1-0.20261023095609-14117b5dc63a\n"+
			"pkgproxy     v0.9.0\n"+
			"\n"+
			"The running pkgproxy is another build than this pkgproxyctl. Restart your pkgproxy service to run this one.\n"),
		inv.ExpectStderr(""))

	t.Setenv(snapInstanceNameEnvVar, "pkgproxy_test")
	t.Setenv(snapVersionEnvVar, "0.9.0+git1.14117b5")
	t.Setenv(snapRevisionEnvVar, "x1")

	inv = invoke(t, ctlName, versionSubcommandName)
	check(t,
		inv.ExpectExitCode(0),
		inv.ExpectStdout("pkgproxyctl  v0.9.1-0.20261023095609-14117b5dc63a\n"+
			"pkgproxy     v0.9.0\n"+
			"snap         0.9.0+git1.14117b5, revision x1\n"+
			"\n"+
			"The running pkgproxy is another build than this pkgproxyctl. Restart it with \"sudo snap restart pkgproxy_test\" to run this one.\n"),
		inv.ExpectStderr(""))
}

// TestCtlVersion_UnknownBuildsAreNotCompared checks that builds that do
// not know their version are not called different, nor the same.
func TestCtlVersion_UnknownBuildsAreNotCompared(t *testing.T) {
	withCtlVersion(t, "unknown")
	versionDaemon(t, "(devel)")

	inv := invoke(t, ctlName, versionSubcommandName)
	check(t,
		inv.ExpectExitCode(0),
		inv.ExpectStdout("pkgproxyctl  unknown\npkgproxy     (devel)\n"),
		inv.ExpectStderr(""))
}

// TestCtlVersion_OlderDaemon checks a daemon from before /pkgproxy/v1/info had a
// version, as during a snap refresh.
func TestCtlVersion_OlderDaemon(t *testing.T) {
	withCtlVersion(t, "v0.9.0")
	openDaemon(t, `{"addr":":3142","lxd_tls_addr":":3143","setup_page":true}`)

	inv := invoke(t, ctlName, versionSubcommandName)
	check(t,
		inv.ExpectExitCode(0),
		inv.ExpectStdout("pkgproxyctl  v0.9.0\npkgproxy     unknown (from before 0.9.0)\n"),
		inv.ExpectStderr(""))
}

func TestCtlVersion_NotRunning(t *testing.T) {
	withCtlVersion(t, "v0.9.0")

	dir := noDaemon(t)

	t.Setenv(snapInstanceNameEnvVar, "pkgproxy")
	t.Setenv(snapVersionEnvVar, "0.9.0")
	t.Setenv(snapRevisionEnvVar, "123")

	inv := invoke(t, ctlName, versionSubcommandName)
	check(t,
		inv.ExpectExitCode(0),
		inv.ExpectStdout("pkgproxyctl  v0.9.0\npkgproxy     not running\nsnap         0.9.0, revision 123\n"),
		inv.ExpectStderrTemplate(`pkgproxy is not running. Start it with "sudo snap start pkgproxy" and see why it stopped with "snap logs pkgproxy": cannot reach pkgproxy's stats socket (<VARIABLE dir>/stats.sock): <WILDCARD .*>connect: no such file or directory
`, map[string]string{"dir": dir}))
}

// TestCtlVersion_SocketError checks that a stats socket that answers
// with an error is not mistaken for pkgproxy not running.
func TestCtlVersion_SocketError(t *testing.T) {
	withCtlVersion(t, "v0.9.0")

	mux := http.NewServeMux()
	mux.HandleFunc("GET /pkgproxy/v1/info", func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	})

	t.Setenv(snapCommonEnvVar, filepath.Dir(unixServer(t, mux)))

	inv := invoke(t, ctlName, versionSubcommandName)
	check(t,
		inv.ExpectExitCode(0),
		inv.ExpectStdout("pkgproxyctl  v0.9.0\npkgproxy     unknown\n"),
		inv.ExpectStderr("cannot ask pkgproxy for its version: cannot use pkgproxy's stats socket: /pkgproxy/v1/info answered HTTP 500\n"))
}

// TestCtlVersion_Polish checks the translated words, while versions and
// program names stay as they are.
func TestCtlVersion_Polish(t *testing.T) {
	withCtlVersion(t, "v0.9.0")
	openDaemon(t, `{"addr":":3142"}`)

	t.Setenv(snapInstanceNameEnvVar, "pkgproxy")
	t.Setenv(snapVersionEnvVar, "0.9.0")
	t.Setenv(snapRevisionEnvVar, "123")

	inv := invokeIn(t, language.Polish, ctlName, versionSubcommandName)
	check(t,
		inv.ExpectExitCode(0),
		inv.ExpectStdout("pkgproxyctl  v0.9.0\npkgproxy     nieznana (sprzed wersji 0.9.0)\nsnap         0.9.0, rewizja 123\n"),
		inv.ExpectStderr(""))
}

func TestCtlVersion_Help(t *testing.T) {
	noDaemon(t)

	inv := invoke(t, ctlName, versionSubcommandName, "-h")
	check(t,
		inv.ExpectExitCode(64),
		inv.ExpectStdout(""),
		inv.ExpectStderr(`Usage: pkgproxyctl version [OPTIONS]

Show the version of pkgproxyctl and of the running pkgproxy, and inside
the snap the version and revision of the snap. Give them when you report a
problem, and read the documentation of the same version.

If the running pkgproxy is another build than pkgproxyctl, it says so and
how to restart it.

Available options:
  -socket-path string
    <TAB>pkgproxy's stats socket (default: $SNAP_COMMON/stats.sock in the snap, otherwise /run/pkgproxy/stats.sock)
`))
}

func TestCtlVersion_RejectsArguments(t *testing.T) {
	noDaemon(t)

	inv := invoke(t, ctlName, versionSubcommandName, "now")
	check(t,
		inv.ExpectExitCode(1),
		inv.ExpectStdout(""),
		inv.ExpectStderrFragment("Usage: pkgproxyctl version [OPTIONS]\n"),
		inv.ExpectStderrFragment("cannot run pkgproxyctl version: unexpected arguments: \"now\"\n"))
}
