#  This file is part of sourcecraft.
#
#  Copyright 2025 Canonical Ltd.
#
#  This program is free software: you can redistribute it and/or modify it
#  under the terms of the GNU General Public License version 3, as
#  published by the Free Software Foundation.
#
#  This program is distributed in the hope that it will be useful, but WITHOUT
#  ANY WARRANTY; without even the implied warranties of MERCHANTABILITY,
#  SATISFACTORY QUALITY, or FITNESS FOR A PARTICULAR PURPOSE.
#  See the GNU General Public License for more details.
#
#  You should have received a copy of the GNU General Public License along
#  with this program.  If not, see <http://www.gnu.org/licenses/>.
"""Unit tests for the command line."""

from sourcecraft import cli
from sourcecraft import services as source_services


def test_services():
    app = cli._create_app()
    services = app.services

    assert services.get_class("init") is source_services.SourceInitService
    assert services.get_class("lifecycle") is source_services.SourceLifecycleService
    assert services.get_class("package") is source_services.SourcePackageService
