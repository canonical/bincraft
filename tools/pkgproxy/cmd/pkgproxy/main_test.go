// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"testing"

	"gitlab.com/zygoon/go-cmdr"
	"gitlab.com/zygoon/go-cmdr/cmdtest"
	cmdrl10n "gitlab.com/zygoon/go-cmdr/l10n"
	"gitlab.com/zygoon/go-cmdr/router"
	"gitlab.com/zygoon/go-i18n"
	"golang.org/x/text/language"

	"gitlab.com/zygoon/pkgproxy/internal/l10n"
)

// TestMain makes the test binary the multi-call binary too: started under
// the name pkgproxy or pkgproxyctl (a symlink, as in the snap), it runs main
// instead of the tests, so a test can run the snap's shell scripts against
// the real commands.
func TestMain(m *testing.M) {
	switch filepath.Base(os.Args[0]) {
	case appName, ctlName:
		main()
		os.Exit(0) // main exits on its own; this keeps the tests from running
	}

	os.Exit(m.Run())
}

// invoke runs the command tree main runs, as if the binary had been
// started with argv, in English. Output goes to the returned invocation's
// buffers, which makes every setup subcommand print its piped form.
func invoke(t *testing.T, argv ...string) *cmdtest.Invocation {
	t.Helper()

	return invokeIn(t, language.English, argv...)
}

// invokeIn is invoke in the given locale, with the translator main binds.
func invokeIn(t *testing.T, locale language.Tag, argv ...string) *cmdtest.Invocation {
	t.Helper()

	return invokeWith(t, newMainCmd(), locale, argv...)
}

// invokeWith is invokeIn running the given command tree.
func invokeWith(t *testing.T, main *router.Cmd, locale language.Tag, argv ...string) *cmdtest.Invocation {
	t.Helper()

	ctx := i18n.WithLocale(context.Background(), locale)
	inv := cmdtest.PrepareWithArgv0(main, argv[0], argv[1:]...)
	inv.ReplaceOption(cmdtest.OptionBaseContext, cmdr.WithBaseContext(cmdr.WithStdio(ctx, &inv.Stdin, &inv.Stdout, &inv.Stderr)))
	inv.Options = append(inv.Options, cmdr.WithTranslator(i18n.BindAll(ctx, l10n.D, cmdrl10n.Domain)))

	if err := inv.RunPrepared(); err != nil {
		t.Fatal(err)
	}

	return inv
}

// check reports every failed cmdtest expectation, so one run shows all
// the ways the output differs.
func check(t *testing.T, errs ...error) {
	t.Helper()

	for _, err := range errs {
		if err != nil {
			t.Error(err)
		}
	}
}

// noDaemon points SNAP_COMMON, and with it the default stats and admin
// socket paths, at an empty directory, so that a pkgproxy running on the
// test machine cannot leak into the output. It returns that directory.
func noDaemon(t *testing.T) string {
	t.Helper()

	dir := t.TempDir()
	t.Setenv(snapCommonEnvVar, dir)

	return dir
}

func TestCtl_NoCommand(t *testing.T) {
	inv := invoke(t, ctlName)
	check(t,
		inv.ExpectExitCode(1),
		inv.ExpectStdout(""),
		inv.ExpectStderr(`<IGNORE>
Usage: pkgproxyctl COMMAND [...]

Available commands:
  stats    show what is cached and how much downloading it saved
  setup    print how to make apt, snapd, go, Docker and LXD use pkgproxy
  cache    manage the cache
  offline  show or change the offline mode
  open     open the setup page in your browser
  version  show the version of pkgproxyctl and of the running pkgproxy
pkgproxyctl error: expected command name
`))
}

func TestCtl_Help(t *testing.T) {
	inv := invoke(t, ctlName, "-h")
	check(t,
		inv.ExpectExitCode(64),
		inv.ExpectStdout(""),
		inv.ExpectStderr(`<IGNORE>
Usage: pkgproxyctl COMMAND [...]

Available commands:
  stats    show what is cached and how much downloading it saved
  setup    print how to make apt, snapd, go, Docker and LXD use pkgproxy
  cache    manage the cache
  offline  show or change the offline mode
  open     open the setup page in your browser
  version  show the version of pkgproxyctl and of the running pkgproxy
`))
}

func TestCtl_UnknownCommand(t *testing.T) {
	inv := invoke(t, ctlName, "bogus")
	check(t,
		inv.ExpectExitCode(1),
		inv.ExpectStderrFragment("pkgproxyctl error: unknown command\n"))
}

// TestCtl_HelpPolish checks that the help screen honors the locale: both
// go-cmdr's own text and pkgproxy's one-liners come out translated.
func TestCtl_HelpPolish(t *testing.T) {
	inv := invokeIn(t, language.Polish, ctlName, "-h")
	check(t,
		inv.ExpectExitCode(64),
		inv.ExpectStderr(`<IGNORE>
Użycie: pkgproxyctl POLECENIE [...]

Dostępne polecenia:
  stats    pokaż, co jest w pamięci podręcznej i ile pobierania dzięki niej zaoszczędzono
  setup    wypisz, jak sprawić, by apt, snapd, go, Docker i LXD korzystały z pkgproxy
  cache    zarządzaj pamięcią podręczną
  offline  pokaż lub zmień tryb offline
  open     otwórz stronę konfiguracji w przeglądarce
  version  pokaż wersję pkgproxyctl i działającego pkgproxy
`))
}

// TestListen_SocketPath_RemovesStaleSocket ensures a leftover socket
// file from a previous run doesn't make a fresh Listen call fail.
func TestListen_SocketPath_RemovesStaleSocket(t *testing.T) {
	sockPath := filepath.Join(t.TempDir(), "pkgproxy.sock")

	stale, err := net.Listen("unix", sockPath)
	if err != nil {
		t.Fatalf("create stale socket: %v", err)
	}

	_ = stale.Close()

	ln, err := listenAt(context.Background(), sockPath, "")
	if err != nil {
		t.Fatalf("listenAt() error = %v", err)
	}

	_ = ln.Close()
}

// TestListen_SocketPath_CreatesParentDir reproduces what a default like
// /run/pkgproxy/stats.sock needs: nothing else necessarily created
// /run/pkgproxy first, unlike -cache-dir (which fslocal.New itself
// MkdirAlls).
func TestListen_SocketPath_CreatesParentDir(t *testing.T) {
	sockPath := filepath.Join(t.TempDir(), "nested", "dir", "pkgproxy.sock")

	ln, err := listenAt(context.Background(), sockPath, "")
	if err != nil {
		t.Fatalf("listenAt() error = %v", err)
	}

	defer func() { _ = ln.Close() }()

	if _, err := os.Stat(sockPath); err != nil {
		t.Fatalf("stat socket: %v", err)
	}
}

// TestListen_NoSocketPath_ListensTCP ensures the default (-socket-path
// unset) still binds TCP on -addr, as before -socket-path existed.
func TestListen_NoSocketPath_ListensTCP(t *testing.T) {
	ln, err := listenAt(context.Background(), "", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listenAt() error = %v", err)
	}

	defer func() { _ = ln.Close() }()

	if _, ok := ln.Addr().(*net.TCPAddr); !ok {
		t.Errorf("listener address type = %T, want *net.TCPAddr", ln.Addr())
	}
}
