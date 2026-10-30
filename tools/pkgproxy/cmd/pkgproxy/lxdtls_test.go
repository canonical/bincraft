// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"crypto/x509"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestEnsureLxdTLSCert_GeneratesValidCert(t *testing.T) {
	dir := t.TempDir()

	cert, certPEM, err := ensureLxdTLSCert(dir)
	if err != nil {
		t.Fatalf("ensureLxdTLSCert: %v", err)
	}

	if len(cert.Certificate) == 0 {
		t.Fatal("cert.Certificate is empty")
	}

	if len(certPEM) == 0 {
		t.Error("certPEM is empty")
	}

	parsed, err := x509.ParseCertificate(cert.Certificate[0])
	if err != nil {
		t.Fatalf("x509.ParseCertificate: %v", err)
	}

	if parsed.NotAfter.Before(parsed.NotBefore) {
		t.Errorf("NotAfter (%v) before NotBefore (%v)", parsed.NotAfter, parsed.NotBefore)
	}

	var foundLoopback bool

	for _, ip := range parsed.IPAddresses {
		if ip.IsLoopback() {
			foundLoopback = true
		}
	}

	if !foundLoopback {
		t.Errorf("certificate has no loopback IP SAN: %v", parsed.IPAddresses)
	}
}

func TestEnsureLxdTLSCert_PersistsAcrossCalls(t *testing.T) {
	dir := t.TempDir()

	first, firstPEM, err := ensureLxdTLSCert(dir)
	if err != nil {
		t.Fatalf("ensureLxdTLSCert (first): %v", err)
	}

	second, secondPEM, err := ensureLxdTLSCert(dir)
	if err != nil {
		t.Fatalf("ensureLxdTLSCert (second): %v", err)
	}

	if string(firstPEM) != string(secondPEM) {
		t.Error("a second call returned different PEM bytes instead of the persisted ones")
	}

	if len(first.Certificate) == 0 || len(second.Certificate) == 0 {
		t.Fatal("empty certificate")
	}

	firstParsed, err := x509.ParseCertificate(first.Certificate[0])
	if err != nil {
		t.Fatal(err)
	}

	secondParsed, err := x509.ParseCertificate(second.Certificate[0])
	if err != nil {
		t.Fatal(err)
	}

	if firstParsed.SerialNumber.Cmp(secondParsed.SerialNumber) != 0 {
		t.Error("a second call generated a different certificate instead of loading the persisted one — this would silently break every client's already-pinned fingerprint on restart")
	}
}

func TestEnsureLxdTLSCert_WritesFiles(t *testing.T) {
	dir := t.TempDir()

	if _, _, err := ensureLxdTLSCert(dir); err != nil {
		t.Fatalf("ensureLxdTLSCert: %v", err)
	}

	for _, name := range []string{lxdTLSCertFile, lxdTLSKeyFile} {
		path := filepath.Join(dir, name)
		if _, err := os.Stat(path); err != nil {
			t.Errorf("expected %s to exist: %v", path, err)
		}
	}
}

func TestWithLxdCertDownload_ServesCertOnFixedPath(t *testing.T) {
	certPEM := []byte("-----BEGIN CERTIFICATE-----\nfake\n-----END CERTIFICATE-----\n")

	next, nextCalled := stubMainHandler()
	handler := withLxdCertDownload(next, certPEM)

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, lxdCertDownloadPath, nil))

	if rec.Code != http.StatusOK || rec.Body.String() != string(certPEM) {
		t.Errorf("status=%d body=%q, want 200 with the cert PEM verbatim", rec.Code, rec.Body.String())
	}

	if *nextCalled {
		t.Error("next was called for the cert-download path, want it intercepted")
	}
}

func TestWithLxdCertDownload_FallsThroughForOtherPaths(t *testing.T) {
	certPEM := []byte("cert")

	next, nextCalled := stubMainHandler()
	handler := withLxdCertDownload(next, certPEM)

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v2/snaps/info/hello", nil))

	if !*nextCalled {
		t.Error("next was not called for an unrelated path")
	}
}

// TestWithLxdCertDownload_FallsThroughForForwardProxyRequests guards a
// real bug found by code review: an apt forward-proxy request (an
// absolute-URI request line, which net/http parses with a non-empty
// r.URL.Host — see internal/gateway's own package doc) whose target
// path happens to equal lxdCertDownloadPath must still reach the real
// upstream mirror through gw's apt dispatch, not be shadowed here.
func TestWithLxdCertDownload_FallsThroughForForwardProxyRequests(t *testing.T) {
	certPEM := []byte("cert")

	next, nextCalled := stubMainHandler()
	handler := withLxdCertDownload(next, certPEM)

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "http://mirror.example"+lxdCertDownloadPath, nil)
	handler.ServeHTTP(rec, req)

	if !*nextCalled {
		t.Error("next was not called for an absolute-URI request whose path collides with lxdCertDownloadPath")
	}
}

func stubMainHandler() (http.Handler, *bool) {
	called := new(bool)

	return http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		*called = true
	}), called
}
