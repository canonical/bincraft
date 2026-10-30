// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package proxy

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/base64"
	"fmt"
	"net"
	"net/http"
	"net/url"
)

// DialContext opens a TCP connection to addr, tunnelling through the proxy
// selected by HTTP_PROXY, HTTPS_PROXY and NO_PROXY when one is configured.
func DialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	return dialContext(ctx, network, addr, http.ProxyFromEnvironment, (&net.Dialer{}).DialContext)
}

type proxyFunc func(*http.Request) (*url.URL, error)
type dialFunc func(context.Context, string, string) (net.Conn, error)

func dialContext(ctx context.Context, network, addr string, proxyFor proxyFunc, dial dialFunc) (net.Conn, error) {
	req := &http.Request{URL: &url.URL{Scheme: "https", Host: addr}}

	proxyURL, err := proxyFor(req)
	if err != nil {
		return nil, fmt.Errorf("cannot select an upstream proxy: %w", err)
	}
	if proxyURL == nil {
		return dial(ctx, network, addr)
	}

	switch proxyURL.Scheme {
	case "http", "https":
	default:
		return nil, fmt.Errorf("unsupported upstream proxy scheme %q", proxyURL.Scheme)
	}

	proxyAddr := proxyURL.Host
	if _, _, err := net.SplitHostPort(proxyAddr); err != nil {
		switch proxyURL.Scheme {
		case "http":
			proxyAddr = net.JoinHostPort(proxyURL.Hostname(), "80")
		case "https":
			proxyAddr = net.JoinHostPort(proxyURL.Hostname(), "443")
		}
	}

	conn, err := dial(ctx, network, proxyAddr)
	if err != nil {
		return nil, fmt.Errorf("cannot connect to upstream proxy: %w", err)
	}

	if proxyURL.Scheme == "https" {
		tlsConn := tls.Client(conn, &tls.Config{ServerName: proxyURL.Hostname(), MinVersion: tls.VersionTLS12})
		if err := tlsConn.HandshakeContext(ctx); err != nil {
			_ = conn.Close()
			return nil, fmt.Errorf("cannot establish TLS with upstream proxy: %w", err)
		}
		conn = tlsConn
	}

	connectReq := &http.Request{
		Method: http.MethodConnect,
		URL:    &url.URL{Opaque: addr},
		Host:   addr,
		Header: make(http.Header),
	}
	if proxyURL.User != nil {
		password, _ := proxyURL.User.Password()
		credentials := base64.StdEncoding.EncodeToString([]byte(proxyURL.User.Username() + ":" + password))
		connectReq.Header.Set("Proxy-Authorization", "Basic "+credentials)
	}

	if err := connectReq.WriteProxy(conn); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("cannot request an upstream proxy tunnel: %w", err)
	}

	reader := bufio.NewReader(conn)
	resp, err := http.ReadResponse(reader, connectReq)
	if err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("cannot read the upstream proxy response: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		_ = conn.Close()
		return nil, fmt.Errorf("upstream proxy refused the tunnel: %s", resp.Status)
	}

	return &bufferedConn{Conn: conn, reader: reader}, nil
}

type bufferedConn struct {
	net.Conn
	reader *bufio.Reader
}

func (c *bufferedConn) Read(p []byte) (int, error) {
	return c.reader.Read(p)
}
