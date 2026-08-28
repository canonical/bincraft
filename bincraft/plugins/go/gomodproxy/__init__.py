# -*- Mode:Python; indent-tabs-mode:nil; tab-width:4 -*-
#
# Copyright 2026 Canonical Ltd.
#
# This program is free software: you can redistribute it and/or modify
# it under the terms of the GNU General Public License version 3 as
# published by the Free Software Foundation.
#
# This program is distributed in the hope that it will be useful,
# but WITHOUT ANY WARRANTY; without even the implied warranty of
# MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
# GNU General Public License for more details.
#
# You should have received a copy of the GNU General Public License
# along with this program.  If not, see <http://www.gnu.org/licenses/>.

"""Bridges Bincraft's on-disk Go source layout and the Go module resolver.

It has two jobs:

:func:`.proxy.build_proxy`
    Build a module proxy from the modules found beneath a set of scan roots,
    taking each module's version from the ``require`` list of a ``go.mod``.
    The result is a ``GOPROXY=file://`` tree that adheres to the Go module proxy protocol.
    https://go.dev/ref/mod#goproxy-protocol

:func:`.export.export_module`
    Copy a module into a source tree, selecting exactly the files that would
    appear in the module's zip archive.

Both share one file selection (:mod:`.zipselect`), mirroring
``golang.org/x/mod/zip``, so that a tree written by ``export`` re-zips to the
checksum the module was published with.
"""
