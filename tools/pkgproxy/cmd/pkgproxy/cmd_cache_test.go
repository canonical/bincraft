// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"encoding/json"
	"net/http"
	"path/filepath"
	"sync"
	"testing"
)

func TestCtlClient_DoJSON_RoundTrips(t *testing.T) {
	var gotBody map[string]string

	mux := http.NewServeMux()
	mux.HandleFunc("DELETE /pkgproxy/v1/cache", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&gotBody)

		w.WriteHeader(http.StatusOK)
	})

	sockPath := unixServer(t, mux)
	client := &ctlClient{socketPath: sockPath}

	if err := client.doJSON(context.Background(), http.MethodDelete, "/pkgproxy/v1/cache", map[string]string{"url": "http://deb.debian.org/debian/dists/bookworm/InRelease"}, nil); err != nil {
		t.Fatalf("doJSON() error = %v", err)
	}

	if gotBody["url"] != "http://deb.debian.org/debian/dists/bookworm/InRelease" {
		t.Errorf("server received body %+v", gotBody)
	}
}

func TestCtlClient_DoJSON_NonOKStatusIsError(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("DELETE /pkgproxy/v1/cache", func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "boom", http.StatusBadRequest)
	})

	sockPath := unixServer(t, mux)
	client := &ctlClient{socketPath: sockPath}

	if err := client.doJSON(context.Background(), http.MethodDelete, "/pkgproxy/v1/cache", map[string]string{"url": "x"}, nil); err == nil {
		t.Fatal("doJSON() error = nil, want an error for HTTP 400")
	}
}

func TestCtlClient_DoJSON_NonOKStatusWithoutBodyHasNoTrailingColon(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("DELETE /pkgproxy/v1/cache", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	})

	client := &ctlClient{socketPath: unixServer(t, mux)}

	err := client.doJSON(context.Background(), http.MethodDelete, "/pkgproxy/v1/cache", nil, nil)
	if err == nil {
		t.Fatal("doJSON() error = nil, want an error for HTTP 404")
	}

	if got, want := err.Error(), "cannot use pkgproxy's admin socket: /pkgproxy/v1/cache answered HTTP 404"; got != want {
		t.Errorf("error = %q, want %q", got, want)
	}
}

func TestCtlClient_DoJSON_MissingSocketIsError(t *testing.T) {
	client := &ctlClient{socketPath: filepath.Join(t.TempDir(), "does-not-exist.sock")}

	if err := client.doJSON(context.Background(), http.MethodDelete, "/pkgproxy/v1/cache", map[string]string{"url": "x"}, nil); err == nil {
		t.Fatal("doJSON() error = nil, want an error for a missing socket")
	}
}

func TestCtlCache_Help(t *testing.T) {
	inv := invoke(t, ctlName, cacheSubcommandName, "-h")
	check(t,
		inv.ExpectExitCode(64),
		inv.ExpectStdout(""),
		inv.ExpectStderr(`<IGNORE>
Usage: pkgproxyctl cache COMMAND [...]

Available commands:
  invalidate  throw away the cached copy of one apt file
`))
}

func TestCtlCacheInvalidate_Help(t *testing.T) {
	inv := invoke(t, ctlName, cacheSubcommandName, cacheInvalidateSubcommandName, "-h")
	check(t,
		inv.ExpectExitCode(64),
		inv.ExpectStdout(""),
		inv.ExpectStderr(`<IGNORE>
Usage: pkgproxyctl cache invalidate [OPTIONS] URL

Throw away pkgproxy's copy of one apt file, so that the next request for
it downloads it again. URL is the http:// address apt downloads the file
from, with dists/ or pool/ in its path, for example:

    http://deb.debian.org/debian/dists/bookworm/InRelease

Only apt files can be thrown away one by one. Snaps, Go modules, LXD
images and Docker images are checked against their hashes as they
download, and their lists are checked again after a few minutes.

Available options:
  -socket-path string
    <TAB>pkgproxy's admin socket (default: $SNAP_COMMON/admin.sock in the snap, otherwise /run/pkgproxy/admin.sock)
`))
}

func TestCtlCacheInvalidate(t *testing.T) {
	const url = "http://deb.debian.org/debian/dists/bookworm/main/binary-amd64/Packages.gz"

	var (
		mu      sync.Mutex
		gotBody map[string]string
	)

	mux := http.NewServeMux()
	mux.HandleFunc("DELETE /pkgproxy/v1/cache", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()

		_ = json.NewDecoder(r.Body).Decode(&gotBody)

		w.WriteHeader(http.StatusOK)
	})

	sockPath := unixServer(t, mux)

	inv := invoke(t, ctlName, cacheSubcommandName, cacheInvalidateSubcommandName, "-socket-path", sockPath, url)
	check(t,
		inv.ExpectExitCode(0),
		inv.ExpectStdout("invalidated cache entry for "+url+"\n"),
		inv.ExpectStderr(""))

	mu.Lock()
	defer mu.Unlock()

	if gotBody["url"] != url {
		t.Errorf("server received url %q, want %q", gotBody["url"], url)
	}
}

func TestCtlCacheInvalidate_DaemonRefuses(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("DELETE /pkgproxy/v1/cache", func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "not cached", http.StatusNotFound)
	})

	sockPath := unixServer(t, mux)

	inv := invoke(t, ctlName, cacheSubcommandName, cacheInvalidateSubcommandName, "-socket-path", sockPath, "http://example.org/x")
	check(t,
		inv.ExpectExitCode(1),
		inv.ExpectStdout(""),
		inv.ExpectStderr("pkgproxyctl error: cannot use pkgproxy's admin socket: /pkgproxy/v1/cache answered HTTP 404: not cached\n"))
}

func TestCtlCacheInvalidate_NoDaemon(t *testing.T) {
	dir := noDaemon(t)

	inv := invoke(t, ctlName, cacheSubcommandName, cacheInvalidateSubcommandName, "http://example.org/x")
	check(t,
		inv.ExpectExitCode(1),
		inv.ExpectStdout(""),
		inv.ExpectStderrTemplate(`pkgproxyctl error: cannot reach pkgproxy's admin socket (<VARIABLE dir>/admin.sock): <WILDCARD .*>connect: no such file or directory
`, map[string]string{"dir": dir}))
}

func TestCtlCacheInvalidate_WrongArgCount(t *testing.T) {
	inv := invoke(t, ctlName, cacheSubcommandName, cacheInvalidateSubcommandName)
	check(t,
		inv.ExpectExitCode(1),
		inv.ExpectStdout(""),
		inv.ExpectStderrFragment("Usage: pkgproxyctl cache invalidate [OPTIONS] URL\n"),
		inv.ExpectStderrFragment("\npkgproxyctl error: cannot invalidate a cache entry: expected one URL argument, got 0\n"))

	inv = invoke(t, ctlName, cacheSubcommandName, cacheInvalidateSubcommandName, "http://example.org/a", "http://example.org/b")
	check(t,
		inv.ExpectExitCode(1),
		inv.ExpectStdout(""),
		inv.ExpectStderrFragment("Usage: pkgproxyctl cache invalidate [OPTIONS] URL\n"),
		inv.ExpectStderrFragment("\npkgproxyctl error: cannot invalidate a cache entry: expected one URL argument, got 2\n"))
}
