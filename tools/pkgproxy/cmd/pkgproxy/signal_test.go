// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

//go:build unix

package main

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// daemonHelperEnv, when set, makes TestDaemonHelper run the real main with
// the arguments in os.Args after "--", in the re-executed test binary.
const daemonHelperEnv = "PKGPROXY_TEST_RUN_MAIN"

// TestDaemonHelper is not a test. It is the entry point of the child
// process the signal tests start, which runs main as the daemon would run.
func TestDaemonHelper(t *testing.T) {
	if os.Getenv(daemonHelperEnv) == "" {
		t.Skip("only runs as the child of a signal test")
	}

	for i, arg := range os.Args {
		if arg == "--" {
			os.Args = append([]string{appName}, os.Args[i+1:]...)

			break
		}
	}

	main()
}

// syncBuffer is a bytes.Buffer safe for the exec package's copying
// goroutine and the test to use at once.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()

	return b.buf.String()
}

// TestDaemon_ShutsDownGracefullyOnSignal starts the daemon in a child
// process and stops it with each signal that snapd, systemd and a terminal
// send. Each must start the graceful shutdown and end in a clean exit,
// not kill the process.
func TestDaemon_ShutsDownGracefullyOnSignal(t *testing.T) {
	for _, tc := range []struct {
		name string
		sig  syscall.Signal
	}{
		{"SIGTERM", syscall.SIGTERM},
		{"SIGINT", syscall.SIGINT},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()

			cmd := exec.Command(os.Args[0], "-test.run=^TestDaemonHelper$", "--",
				"-addr", "127.0.0.1:0",
				"-cache-dir", filepath.Join(dir, "cache"),
				"-stats-socket-path", filepath.Join(dir, "stats.sock"),
				"-admin-socket-path", filepath.Join(dir, "admin.sock"),
				"-lxd-tls-addr", "off",
				"-docker-upstream", "off",
				// Not the host's network: the test is about signals.
				"-auto-offline", "off",
				"-shutdown-grace", "5s")
			// English, so the log lines the test waits for are not translated.
			cmd.Env = append(os.Environ(), daemonHelperEnv+"=1", "LC_ALL=C", "LANGUAGE=en", "LANG=C")

			var stderr syncBuffer

			cmd.Stderr = &stderr

			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}

			done := make(chan error, 1)

			go func() { done <- cmd.Wait() }()

			// Never leave the child behind, whatever fails below.
			t.Cleanup(func() {
				_ = cmd.Process.Kill()
			})

			// The admin socket is the last listener the daemon logs, so
			// once it is announced the signal handler is installed.
			waitFor(t, done, &stderr, "listening for admin API")

			if err := cmd.Process.Signal(tc.sig); err != nil {
				t.Fatal(err)
			}

			select {
			case err := <-done:
				if err != nil {
					t.Fatalf("daemon did not exit cleanly on %s: %v\nstderr:\n%s", tc.name, err, stderr.String())
				}
			case <-time.After(30 * time.Second):
				t.Fatalf("daemon still running 30s after %s\nstderr:\n%s", tc.name, stderr.String())
			}

			if !strings.Contains(stderr.String(), "shutting down") {
				t.Errorf("no graceful shutdown logged after %s\nstderr:\n%s", tc.name, stderr.String())
			}
		})
	}
}

// waitFor polls buf until it contains want, failing if the child exits or
// 30 seconds pass first.
func waitFor(t *testing.T, done <-chan error, buf *syncBuffer, want string) {
	t.Helper()

	deadline := time.After(30 * time.Second)

	for !strings.Contains(buf.String(), want) {
		select {
		case err := <-done:
			t.Fatalf("daemon exited before logging %q: %v\nstderr:\n%s", want, errors.Join(err), buf.String())
		case <-deadline:
			t.Fatalf("daemon did not log %q in time\nstderr:\n%s", want, buf.String())
		case <-time.After(20 * time.Millisecond):
		}
	}
}
