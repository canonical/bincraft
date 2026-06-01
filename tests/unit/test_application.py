#  This file is part of bincraft.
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
"""Unit tests for the Bincraft application class."""

from textwrap import dedent

import craft_platforms
import pytest
from bincraft import cli, plugins
from bincraft.const import ProjectType

ARCH = craft_platforms.DebianArchitecture.from_host()


@pytest.mark.parametrize("build_base", ["ubuntu@22.04", "ubuntu@24.04", "ubuntu@26.04"])
def test_get_app_plugins_build_base(tmp_path, monkeypatch, mocker, build_base):
    monkeypatch.setattr("sys.argv", ["--help"])
    monkeypatch.chdir(tmp_path)
    project = tmp_path / "bincraft.yaml"
    project.write_text(
        dedent(f"""\
            name: my-project
            build-base: {build_base}
            platforms:
              {ARCH}:
        """)
    )
    spied_get_plugins = mocker.spy(plugins, "get_plugin_group")

    app = cli._create_app()
    with pytest.raises(SystemExit):
        app.run()

    spied_get_plugins.assert_called_once_with(build_base, mode=ProjectType.BINCRAFT)


@pytest.mark.parametrize("base", ["ubuntu@22.04", "ubuntu@24.04", "ubuntu@26.04"])
def test_get_app_plugins_base(tmp_path, monkeypatch, mocker, base):
    monkeypatch.setattr("sys.argv", ["--help"])
    monkeypatch.chdir(tmp_path)
    project = tmp_path / "bincraft.yaml"
    project.write_text(
        dedent(f"""\
            name: my-project
            base: {base}
            platforms:
              {ARCH}:
        """)
    )
    spied_get_plugins = mocker.spy(plugins, "get_plugin_group")

    app = cli._create_app()
    with pytest.raises(SystemExit):
        app.run()

    spied_get_plugins.assert_called_once_with(base, mode=ProjectType.BINCRAFT)
