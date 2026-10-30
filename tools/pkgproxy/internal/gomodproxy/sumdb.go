// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

// Package gomodproxy provides, in this file, the checksum database
// (sumdb) client setup for the go module proxy.
//
// Fetched .mod/.zip content is verified against the checksum database
// before it's admitted to the cache (see Handler.verifyAgainstSumdb).
// The database itself is contacted directly over HTTPS — the go
// command's proxy-probing dance (GOPROXY's /sumdb/<name>/supported
// endpoint) is deliberately not replicated: pkgproxy's job is to cache
// module content, and sum.golang.org's lookup traffic is a bounded,
// well-behaved fraction of it.
package gomodproxy

import (
	"bytes"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"

	"gitlab.com/zygoon/go-i18n"
	"golang.org/x/mod/sumdb"
	"golang.org/x/mod/sumdb/note"

	"gitlab.com/zygoon/pkgproxy/internal/l10n"
)

// sumdbKeySumGOLANGORG is the verifier key for the public Go checksum
// database, embedded exactly as the go command embeds it in
// cmd/go/internal/modfetch/key.go. note.NewVerifier cross-checks the
// key's name, hash16, and signature against each other, so a corrupted
// constant is rejected at client construction time rather than silently
// trusted.
const sumdbKeySumGOLANGORG = "sum.golang.org+033de0ae+Ac4zctda0e5eza+HJyk9SxEdh+s3Ux18htTTAD8OuAn8"

// sumdbNameOff is the flag value that disables checksum database
// verification.
const sumdbNameOff = "off"

// sumdbNameSumGOLANGORG is the only checksum database v1 supports.
const sumdbNameSumGOLANGORG = "sum.golang.org"

// NewSumdbClient constructs the checksum database client for the named
// database, caching its tree head and lookups under cacheDir, or returns
// (nil, nil) when name is "off".
//
// v1 supports exactly one database, sum.golang.org, reached directly at
// https://sum.golang.org with the key embedded in this file (not
// fetched, not operator-supplied): the whole point of verifying module
// content against a checksum database is that the database's identity
// is trusted a priori, and the only identity pkgproxy is willing to
// trust a priori is the public one the go command ships with. Any other
// name is an error rather than a fallback, so a typo can't silently
// disable verification.
func NewSumdbClient(name, cacheDir string, transport http.RoundTripper, logger *slog.Logger) (*sumdb.Client, error) {
	if name == sumdbNameOff {
		return nil, nil
	}

	if name != sumdbNameSumGOLANGORG {
		return nil, l10n.D.Errorf("cannot use the checksum database %q: only %q or %q is supported",
			name, sumdbNameSumGOLANGORG, sumdbNameOff)
	}

	if cacheDir == "" {
		return nil, l10n.D.Errorf("cannot use a checksum database without a cache directory")
	}

	verifier, err := note.NewVerifier(sumdbKeySumGOLANGORG)
	if err != nil {
		return nil, l10n.D.Errorf("cannot read the built-in checksum database key: %w", err)
	}

	ops := &sumdbClientOps{
		key:       sumdbKeySumGOLANGORG,
		name:      verifier.Name(),
		base:      "https://" + verifier.Name(),
		configDir: filepath.Join(cacheDir, "config"),
		cacheDir:  filepath.Join(cacheDir, "cache"),
		client:    &http.Client{Transport: transport},
		logger:    logger,
	}

	return sumdb.NewClient(ops), nil
}

// sumdbClientOps is the sumdb.ClientOps implementation backing
// NewSumdbClient: direct HTTPS fetches from the database itself, a file
// tree head under configDir, and a file lookup/tile cache under
// cacheDir. It mirrors the go command's own dbClient (cmd/go/internal/
// modfetch/sumdb.go) minus the GOPROXY-based proxy probing and the
// process-exiting SecurityError — pkgproxy logs security errors and
// lets Handler.verifyAgainstSumdb turn them into a refused cache
// admission instead of killing the whole proxy.
// sumdbConfigKeyFile is the fixed ReadConfig filename the sumdb.ClientOps
// contract reserves for the verifier key, distinct from the tree-head
// filename (name + "/latest"): sumdb.Client.init calls
// ReadConfig(sumdbConfigKeyFile) once at startup, and WriteConfig must
// reject that name since the key is compiled in, never written.
const sumdbConfigKeyFile = "key"

type sumdbClientOps struct {
	// key is the verifier key string ReadConfig returns for sumdbConfigKeyFile.
	key string
	// name is the database's name, as parsed from the key.
	name string
	// base is the database's direct HTTPS base URL.
	base string
	// configDir holds the tree head (name + "/latest").
	configDir string
	// cacheDir holds cached lookups and tiles.
	cacheDir string
	// client performs the ReadRemote fetches.
	client *http.Client
	// logger receives Log and SecurityError messages.
	logger *slog.Logger
}

// ReadRemote fetches one database resource (a lookup or a tile)
// directly from the database. The path always begins with "/" and is
// used verbatim, per the ClientOps contract.
func (c *sumdbClientOps) ReadRemote(path string) ([]byte, error) {
	resp, err := c.client.Get(c.base + path)
	if err != nil {
		return nil, err
	}

	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, resp.Body)

		return nil, l10n.D.Errorf("the checksum database answered %d for %s",
			resp.StatusCode, c.base+path)
	}

	return io.ReadAll(resp.Body)
}

// ReadConfig returns the embedded verifier key for "key" and the tree
// head for name + "/latest", bootstrapping a missing tree head as empty
// (the same first-run behavior as the go command).
func (c *sumdbClientOps) ReadConfig(file string) ([]byte, error) {
	if file == sumdbConfigKeyFile {
		return []byte(c.key), nil
	}

	targ := filepath.Join(c.configDir, file)

	data, err := os.ReadFile(targ)
	if errors.Is(err, fs.ErrNotExist) {
		// Bootstrap the tree head the first time we connect.
		return []byte{}, nil
	}

	return data, err
}

// WriteConfig rewrites the tree head with compare-and-swap semantics:
// an existing file whose content differs from old is a write conflict.
// The "key" file is never written.
func (c *sumdbClientOps) WriteConfig(file string, old, new []byte) error {
	if file == sumdbConfigKeyFile {
		return l10n.D.Errorf("cannot write the checksum database key")
	}

	targ := filepath.Join(c.configDir, file)

	data, err := os.ReadFile(targ)

	switch {
	case err == nil && !bytes.Equal(data, old):
		return sumdb.ErrWriteConflict
	case !errors.Is(err, fs.ErrNotExist):
		return err
	}

	return c.writeFile(targ, new)
}

// ReadCache returns one cached lookup or tile. An empty file is
// equivalent to the file not existing — the same partial-write
// protection as the go command (a cache file is written by a
// temp-then-rename, so an empty file can only be a leftover of an
// interrupted write).
func (c *sumdbClientOps) ReadCache(file string) ([]byte, error) {
	targ := filepath.Join(c.cacheDir, file)

	data, err := os.ReadFile(targ)
	if err == nil && len(data) == 0 {
		return nil, &fs.PathError{Op: "read", Path: targ, Err: fs.ErrNotExist}
	}

	return data, err
}

// WriteCache updates one cached lookup or tile. Errors are dropped by
// the interface, and correctly so: a lost cache entry just costs a
// re-fetch, and the go command's own implementation is equally
// best-effort.
func (c *sumdbClientOps) WriteCache(file string, data []byte) {
	_ = c.writeFile(filepath.Join(c.cacheDir, file), data)
}

// writeFile stores data at path atomically: write a temp file in the
// same directory, then rename over the target, so concurrent readers
// never observe a partial file.
func (c *sumdbClientOps) writeFile(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}

	tmp, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".tmp*")
	if err != nil {
		return err
	}

	name := tmp.Name()
	defer func() { _ = os.Remove(name) }() // no-op after a successful rename

	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()

		return err
	}

	if err := tmp.Close(); err != nil {
		return err
	}

	return os.Rename(name, path)
}

// Log relays the client's diagnostic messages at debug level.
func (c *sumdbClientOps) Log(msg string) {
	c.logger.Debug(i18n.MarkForTranslation("checksum database client message"), "message", msg)
}

// SecurityError relays the client's security errors at error level.
// Unlike the go command (which fatals), pkgproxy keeps running: the
// error propagates to Handler.verifyAgainstSumdb, which refuses to
// cache the unverified content.
func (c *sumdbClientOps) SecurityError(msg string) {
	c.logger.Error(msg)
}
