# Vendored pkgproxy

This directory contains the buildable pkgproxy source used by Bincraft's Spread
tests. It is based on `gitlab.com/zygoon/pkgproxy` commit
`ed170fca8fb1a6d1c86261fa1ac699eaf7e6ace7`.

The vendored source includes local changes that:

- route HTTPS `CONNECT` tunnels through the proxy selected by `HTTP_PROXY`,
  `HTTPS_PROXY`, and `NO_PROXY`;
- recognize Snap Store API requests that snapd sends back through pkgproxy when
  both its store URL and explicit proxy settings point at pkgproxy.
