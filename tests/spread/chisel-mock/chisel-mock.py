#!/usr/bin/env python3
# This file is part of bincraft.
#
# Copyright 2026 Canonical Ltd.
#
# This program is free software: you can redistribute it and/or modify it
# under the terms of the GNU General Public License version 3, as
# published by the Free Software Foundation.
#
# This program is distributed in the hope that it will be useful, but WITHOUT
# ANY WARRANTY; without even the implied warranties of MERCHANTABILITY,
# SATISFACTORY QUALITY, or FITNESS FOR A PARTICULAR PURPOSE.
# See the GNU General Public License for more details.
#
# You should have received a copy of the GNU General Public License along
# with this program.  If not, see <http://www.gnu.org/licenses/>.

"""A local chisel-releases branch and bin store, for tests.

Bincraft's Chisel reads two services over HTTPS: ``codeload.github.com`` for
the chisel-releases branch, and ``api.snapcraft.io`` for the bin store. Neither
can be pointed elsewhere, and a bin can only be named in ``build-slices`` once
its package slices file is in the release and its archive is in the store. This
mock answers as both hosts, so that a test can build a bin, publish it here, and
use it in the build of another bin.

Usage::

    chisel-mock.py start <dir>     # fetch the release, create a test CA, serve
    . <dir>/env.sh                 # point Chisel at the mock
    chisel-mock.py publish <dir> <bin>.tar.xz <bin>-generated.yaml
    chisel-mock.py stop <dir>

``env.sh`` sets ``HTTPS_PROXY`` to the mock and ``SSL_CERT_FILE`` to a bundle
that trusts its test CA. The mock is a proxy that answers the two hosts itself
and passes every other host through, so the Ubuntu archive stays reachable.

``publish`` does what the owners of the release and of the store do: it adds
``store`` and ``default-track`` to the package slices file, which Bincraft
leaves out, and puts the file in the release and the archive in the store.

Only the Python standard library and the ``openssl`` command are needed.
"""

from __future__ import annotations

import argparse
import contextlib
import hashlib
import io
import json
import os
import pathlib
import re
import shutil
import signal
import socket
import ssl
import subprocess
import sys
import tarfile
import threading
import time
import urllib.parse
import urllib.request
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

RELEASES_HOST = "codeload.github.com"
STORE_HOST = "api.snapcraft.io"
RELEASE_URL = f"https://{RELEASES_HOST}/canonical/chisel-releases/tar.gz/refs/heads/"
SYSTEM_CA_BUNDLE = pathlib.Path("/etc/ssl/certs/ca-certificates.crt")
STORE = "bin"
"""The store that the release declares for bins in its ``chisel.yaml``."""


class Mock:
    """The files of a mock: a release tree, bin archives and TLS material."""

    def __init__(self, root: str) -> None:
        self.root = pathlib.Path(root).resolve()
        self.release = self.root / "release"
        self.bins = self.root / "bins"
        self.tls = self.root / "tls"
        self.versions = self.root / "versions.json"
        self.log_file = self.root / "mock.log"
        self.env = self.root / "env.sh"
        self.config = self.root / "config.json"
        self.pid_file = self.root / "mock.pid"
        self.ready_file = self.root / "mock.ready"

    def log(self, message: str) -> None:
        with self.log_file.open("a") as file:
            file.write(f"{message}\n")

    def release_dir(self) -> pathlib.Path:
        """The single top-level directory of the release, as in GitHub's tarball."""
        (directory,) = self.release.iterdir()
        return directory

    def release_tarball(self) -> tuple[bytes, str]:
        """Pack the release tree as it is now. Returns the tarball and its ETag."""
        buffer = io.BytesIO()
        digest = hashlib.sha256()
        with tarfile.open(fileobj=buffer, mode="w:gz") as tar:
            for path in sorted(self.release.rglob("*")):
                tar.add(
                    path, arcname=str(path.relative_to(self.release)), recursive=False
                )
                digest.update(str(path).encode())
                if path.is_file():
                    digest.update(path.read_bytes())
        # Chisel keeps the release it downloaded until the ETag changes.
        return buffer.getvalue(), f'"{digest.hexdigest()[:32]}"'


# ---------------------------------------------------------------------------
# init


def _openssl(*args: str, cwd: pathlib.Path) -> None:
    subprocess.run(["openssl", *args], cwd=cwd, check=True, capture_output=True)


def init(mock: Mock, branch: str, proxy_port: int) -> None:
    """Download the release branch, create the test CA, and write ``env.sh``."""
    for directory in (mock.release, mock.bins, mock.tls, mock.root / "cache"):
        shutil.rmtree(directory, ignore_errors=True)
        directory.mkdir(parents=True)
    mock.versions.write_text("{}")

    # The real branch, so that the slices of the Ubuntu archive are all there.
    with urllib.request.urlopen(RELEASE_URL + branch) as response:  # noqa: S310
        with tarfile.open(fileobj=io.BytesIO(response.read())) as tar:
            tar.extractall(mock.release, filter="data")
    (mock.release_dir() / "bin-slices").mkdir(exist_ok=True)

    # A test CA, and one certificate that is valid for both hosts.
    _openssl(
        "req", "-x509", "-newkey", "rsa:2048", "-nodes", "-days", "30",
        "-keyout", "ca.key", "-out", "ca.pem", "-subj", "/CN=bincraft-test-chisel-mock",
        "-addext", "basicConstraints=critical,CA:TRUE",
        "-addext", "keyUsage=critical,keyCertSign",
        cwd=mock.tls,
    )  # fmt: skip
    _openssl(
        "req", "-newkey", "rsa:2048", "-nodes",
        "-keyout", "leaf.key", "-out", "leaf.csr", "-subj", "/CN=chisel-mock",
        cwd=mock.tls,
    )  # fmt: skip
    (mock.tls / "ext.cnf").write_text(
        f"subjectAltName=DNS:{RELEASES_HOST},DNS:{STORE_HOST}\nextendedKeyUsage=serverAuth\n"
    )
    _openssl(
        "x509", "-req", "-in", "leaf.csr", "-CA", "ca.pem", "-CAkey", "ca.key",
        "-CAcreateserial", "-days", "30", "-extfile", "ext.cnf", "-out", "leaf.pem",
        cwd=mock.tls,
    )  # fmt: skip
    bundle = SYSTEM_CA_BUNDLE.read_text() if SYSTEM_CA_BUNDLE.exists() else ""
    (mock.tls / "bundle.pem").write_text(bundle + (mock.tls / "ca.pem").read_text())

    # The proxy that is configured now is the way out for every other host.
    upstream = os.environ.get("HTTPS_PROXY") or os.environ.get("https_proxy") or ""
    mock.config.write_text(json.dumps({"proxy-port": proxy_port, "upstream": upstream}))
    mock.env.write_text(
        "# Source this file to make Chisel use the mock.\n"
        f"export HTTPS_PROXY=http://127.0.0.1:{proxy_port}\n"
        f"export https_proxy=http://127.0.0.1:{proxy_port}\n"
        f"export SSL_CERT_FILE='{mock.tls / 'bundle.pem'}'\n"
        # Keep the release that Chisel caches apart from the real one.
        f"export XDG_CACHE_HOME='{mock.root / 'cache'}'\n"
    )


# ---------------------------------------------------------------------------
# publish


def _metadata_version(archive: pathlib.Path) -> str:
    """Read the version of a bin from the metadata.yaml of its archive."""
    with tarfile.open(archive) as tar:
        metadata = tar.extractfile("./metadata.yaml")
        if metadata is None:
            raise SystemExit(f"{archive}: metadata.yaml is not a file")
        match = re.search(
            r"^version:\s*['\"]?([^'\"\s]+)", metadata.read().decode(), re.M
        )
    if not match:
        raise SystemExit(f"{archive}: no version in metadata.yaml")
    return match.group(1)


def publish(
    mock: Mock, archive: pathlib.Path, slices_file: pathlib.Path, track: str | None
) -> None:
    """Add a bin to the store and its package slices file to the release."""
    text = slices_file.read_text()
    match = re.search(r"^package:\s*(\S+)\s*$", text, re.M)
    if not match:
        raise SystemExit(f"{slices_file}: no 'package' key")
    package = match.group(1)

    version = _metadata_version(archive)
    if track is None:
        # A track per minor version and Ubuntu release: '10.0.1' on Ubuntu
        # 26.04 gives '10.0-26.04'.
        chisel_yaml = (mock.release_dir() / "chisel.yaml").read_text()
        series = re.search(r"^\s*version:\s*['\"]?([\d.]+)", chisel_yaml, re.M)
        if not series:
            raise SystemExit("no Ubuntu version in the chisel.yaml of the release")
        track = f"{'.'.join(version.split('.')[:2])}-{series.group(1)}"

    # Bincraft knows neither the store nor the track, and Chisel needs both.
    published = text.replace(
        match.group(0), f'{match.group(0)}\nstore: {STORE}\ndefault-track: "{track}"', 1
    )
    (mock.release_dir() / "bin-slices" / f"{package}.yaml").write_text(published)
    shutil.copyfile(archive, mock.bins / f"{package}.tar.xz")

    versions = json.loads(mock.versions.read_text())
    versions[package] = version
    mock.versions.write_text(json.dumps(versions, indent=2))
    print(f"published {package} {version} on track {track}")


# ---------------------------------------------------------------------------
# serve


def _make_handler(mock: Mock) -> type[BaseHTTPRequestHandler]:
    class Handler(BaseHTTPRequestHandler):
        protocol_version = "HTTP/1.1"

        def log_message(self, format: str, *args: object) -> None:  # noqa: A002
            pass

        def _send(
            self,
            code: int,
            body: bytes = b"",
            content_type: str = "application/json",
            headers: dict[str, str] | None = None,
        ) -> None:
            self.send_response(code)
            self.send_header("Content-Type", content_type)
            self.send_header("Content-Length", str(len(body)))
            for key, value in (headers or {}).items():
                self.send_header(key, value)
            self.end_headers()
            self.wfile.write(body)

        def do_GET(self) -> None:
            host = self.headers.get("Host", "")
            mock.log(f"GET  {host}{self.path}")
            if (
                host == RELEASES_HOST
                and "/chisel-releases/tar.gz/refs/heads/" in self.path
            ):
                tarball, etag = mock.release_tarball()
                if self.headers.get("If-None-Match") == etag:
                    self._send(304, headers={"ETag": etag})
                else:
                    self._send(200, tarball, "application/gzip", {"ETag": etag})
                return
            if host == STORE_HOST and self.path.startswith("/mock/download/"):
                archive = mock.bins / f"{pathlib.PurePosixPath(self.path).name}.tar.xz"
                if archive.is_file():
                    self._send(200, archive.read_bytes(), "application/octet-stream")
                    return
            self._send(404, b"{}")

        def do_POST(self) -> None:
            host = self.headers.get("Host", "")
            length = int(self.headers.get("Content-Length", 0))
            body = json.loads(self.rfile.read(length) or b"{}")
            if host != STORE_HOST or self.path != "/v2/revisions/resolve":
                mock.log(f"POST {host}{self.path} -> 404")
                self._send(404, b"{}")
                return
            versions = json.loads(mock.versions.read_text())
            results = []
            for package in body.get("packages", []):
                mock.log(f"POST resolve {package}")
                # Chisel asks for the 'package' of the slices file, without the
                # prefix that the release puts in front of it in references.
                name = pathlib.PurePosixPath(package["name"]).name
                archive = mock.bins / f"{name}.tar.xz"
                if not archive.is_file():
                    results.append({
                        "instance-key": package["instance-key"],
                        "status": "error",
                        "error": {"message": "no such bin in the mock store"},
                    })  # fmt: skip
                    continue
                results.append({
                    "instance-key": package["instance-key"],
                    "status": "ok",
                    "result": {"revision": {
                        "version": versions.get(name, "0"),
                        "revision": 1,
                        "download": {
                            # Chisel only downloads from the host of the store.
                            "url": f"https://{STORE_HOST}/mock/download/{name}",
                            "sha3-384": hashlib.sha3_384(archive.read_bytes()).hexdigest(),
                        },
                    }},
                })  # fmt: skip
            self._send(200, json.dumps({"package-results": results}).encode())

    return Handler


def _pipe(source: socket.socket, destination: socket.socket) -> None:
    with contextlib.suppress(OSError):
        while data := source.recv(65536):
            destination.sendall(data)
    for connection in (source, destination):
        with contextlib.suppress(OSError):
            connection.shutdown(socket.SHUT_RDWR)


def _connect_upstream(host: str, port: int, upstream: str) -> socket.socket:
    """Open a connection to a host that is not mocked, through a proxy if there is one."""
    if not upstream:
        return socket.create_connection((host, port))
    proxy = urllib.parse.urlsplit(upstream)
    connection = socket.create_connection((proxy.hostname or "", proxy.port or 3128))
    connection.sendall(
        f"CONNECT {host}:{port} HTTP/1.1\r\nHost: {host}:{port}\r\n\r\n".encode()
    )
    reply = b""
    while b"\r\n\r\n" not in reply:
        chunk = connection.recv(4096)
        if not chunk:
            break
        reply += chunk
    if b" 200 " not in reply.split(b"\r\n", 1)[0]:
        connection.close()
        raise OSError(f"the proxy refused the connection to {host}:{port}")
    return connection


def _serve_proxy_client(
    mock: Mock, client: socket.socket, https_port: int, upstream: str
) -> None:
    request = b""
    while b"\r\n\r\n" not in request:
        chunk = client.recv(4096)
        if not chunk:
            client.close()
            return
        request += chunk
    line = request.split(b"\r\n", 1)[0].decode()
    mock.log(f"PROXY {line}")
    if not line.startswith("CONNECT "):
        client.sendall(b"HTTP/1.1 405 Method Not Allowed\r\nContent-Length: 0\r\n\r\n")
        client.close()
        return
    host, _, port = line.split()[1].rpartition(":")
    try:
        if host in (RELEASES_HOST, STORE_HOST):
            server = socket.create_connection(("127.0.0.1", https_port))
        else:
            server = _connect_upstream(host, int(port), upstream)
    except OSError:
        client.sendall(b"HTTP/1.1 502 Bad Gateway\r\nContent-Length: 0\r\n\r\n")
        client.close()
        return
    client.sendall(b"HTTP/1.1 200 Connection established\r\n\r\n")
    threading.Thread(target=_pipe, args=(client, server), daemon=True).start()
    _pipe(server, client)


def serve(mock: Mock) -> None:
    """Answer as the two hosts, and tunnel connections to every other host."""
    config = json.loads(mock.config.read_text())
    proxy_port, upstream = config["proxy-port"], config["upstream"]

    httpd = ThreadingHTTPServer(("127.0.0.1", 0), _make_handler(mock))
    context = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
    context.load_cert_chain(mock.tls / "leaf.pem", mock.tls / "leaf.key")
    httpd.socket = context.wrap_socket(httpd.socket, server_side=True)
    https_port = httpd.server_address[1]
    threading.Thread(target=httpd.serve_forever, daemon=True).start()

    try:
        proxy = socket.create_server(("127.0.0.1", proxy_port))
    except OSError as error:
        sys.exit(f"cannot listen on port {proxy_port}: {error}")
    mock.log(f"mock up: proxy on {proxy_port}, HTTPS on {https_port}")
    mock.ready_file.write_text(str(os.getpid()))
    while True:
        client, _ = proxy.accept()
        threading.Thread(
            target=_serve_proxy_client,
            args=(mock, client, https_port, upstream),
            daemon=True,
        ).start()


def start(mock: Mock) -> None:
    """Serve in the background, and return once the mock accepts connections."""
    mock.ready_file.unlink(missing_ok=True)
    with mock.log_file.open("a") as log:
        process = subprocess.Popen(
            [sys.executable, __file__, "serve", str(mock.root)],
            stdin=subprocess.DEVNULL,
            stdout=log,
            stderr=log,
            start_new_session=True,
        )
    mock.pid_file.write_text(str(process.pid))
    # The mock says when it listens. Connecting to the port would not tell it
    # apart from another program that already has the port.
    for _ in range(100):
        if mock.ready_file.exists():
            return
        if process.poll() is not None:
            break
        time.sleep(0.1)
    last_line = (mock.log_file.read_text().splitlines() or [""])[-1]
    sys.exit(f"the mock did not start: {last_line} (log: {mock.log_file})")


def stop(mock: Mock) -> None:
    """Stop the mock started by ``start``, if it is running."""
    with contextlib.suppress(OSError, ValueError):
        os.kill(int(mock.pid_file.read_text()), signal.SIGTERM)
    mock.pid_file.unlink(missing_ok=True)
    mock.ready_file.unlink(missing_ok=True)


def main() -> None:
    parser = argparse.ArgumentParser(description=(__doc__ or "").split("\n\n", 1)[0])
    commands = parser.add_subparsers(dest="command", required=True)

    start_parser = commands.add_parser(
        "start", help="set up the mock and serve in the background"
    )
    start_parser.add_argument("dir")
    start_parser.add_argument("--branch", default="ubuntu-26.04")
    start_parser.add_argument("--port", type=int, default=18443)

    for name, description in (
        ("serve", "answer until killed"),
        ("stop", "stop the mock"),
    ):
        commands.add_parser(name, help=description).add_argument("dir")

    publish_parser = commands.add_parser(
        "publish", help="add a bin to the release and the store"
    )
    publish_parser.add_argument("dir")
    publish_parser.add_argument("archive", type=pathlib.Path)
    publish_parser.add_argument("slices_file", type=pathlib.Path)
    publish_parser.add_argument(
        "--track", help="default: <major>.<minor>-<Ubuntu version>"
    )

    args = parser.parse_args()
    mock = Mock(args.dir)
    if args.command == "start":
        stop(mock)
        init(mock, args.branch, args.port)
        start(mock)
    elif args.command == "serve":
        serve(mock)
    elif args.command == "stop":
        stop(mock)
    else:
        publish(mock, args.archive, args.slices_file, args.track)


if __name__ == "__main__":
    main()
