// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package proxy

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"testing"
	"time"
)

func TestDialContext_Direct(t *testing.T) {
	client, server := net.Pipe()
	t.Cleanup(func() { _ = client.Close() })
	t.Cleanup(func() { _ = server.Close() })

	conn, err := dialContext(
		t.Context(),
		"tcp",
		"origin.example:443",
		func(*http.Request) (*url.URL, error) { return nil, nil },
		func(_ context.Context, network, addr string) (net.Conn, error) {
			if network != "tcp" || addr != "origin.example:443" {
				t.Fatalf("dial = %s %s, want tcp origin.example:443", network, addr)
			}
			return client, nil
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	if conn != client {
		t.Fatal("direct dial did not return the origin connection")
	}
}

func TestDialContext_UpstreamProxyTunnel(t *testing.T) {
	client, server := net.Pipe()
	t.Cleanup(func() { _ = client.Close() })

	proxyURL, err := url.Parse("http://user:password@proxy.example:3128")
	if err != nil {
		t.Fatal(err)
	}

	done := make(chan error, 1)
	go func() {
		defer func() { _ = server.Close() }()

		req, err := http.ReadRequest(bufio.NewReader(server))
		if err != nil {
			done <- err
			return
		}
		if req.Method != http.MethodConnect || req.Host != "origin.example:443" {
			done <- fmt.Errorf("request = %s %s, want CONNECT origin.example:443", req.Method, req.Host)
			return
		}
		if got := req.Header.Get("Proxy-Authorization"); got != "Basic dXNlcjpwYXNzd29yZA==" {
			done <- fmt.Errorf("Proxy-Authorization = %q", got)
			return
		}
		if _, err := io.WriteString(server, "HTTP/1.1 200 Connection Established\r\n\r\nhello"); err != nil {
			done <- err
			return
		}

		done <- nil
	}()

	conn, err := dialContext(
		t.Context(),
		"tcp",
		"origin.example:443",
		func(*http.Request) (*url.URL, error) { return proxyURL, nil },
		func(_ context.Context, network, addr string) (net.Conn, error) {
			if network != "tcp" || addr != "proxy.example:3128" {
				t.Fatalf("dial = %s %s, want tcp proxy.example:3128", network, addr)
			}
			return client, nil
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })

	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	got := make([]byte, len("hello"))
	if _, err := io.ReadFull(conn, got); err != nil {
		t.Fatal(err)
	}
	if string(got) != "hello" {
		t.Fatalf("tunnel data = %q, want %q", got, "hello")
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestDialContext_UpstreamProxyFailure(t *testing.T) {
	client, server := net.Pipe()
	t.Cleanup(func() { _ = client.Close() })

	proxyURL, err := url.Parse("http://proxy.example:3128")
	if err != nil {
		t.Fatal(err)
	}

	go func() {
		defer func() { _ = server.Close() }()
		_, _ = http.ReadRequest(bufio.NewReader(server))
		_, _ = io.WriteString(server, "HTTP/1.1 407 Proxy Authentication Required\r\nContent-Length: 0\r\n\r\n")
	}()

	_, err = dialContext(
		t.Context(),
		"tcp",
		"origin.example:443",
		func(*http.Request) (*url.URL, error) { return proxyURL, nil },
		func(context.Context, string, string) (net.Conn, error) { return client, nil },
	)
	if err == nil {
		t.Fatal("expected the upstream proxy failure")
	}
}
