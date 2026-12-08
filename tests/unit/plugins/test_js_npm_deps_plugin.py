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

"""Tests of the plugin that installs npm dependencies for the build of a JS bin."""

import os
import shutil
import subprocess
from pathlib import Path

import pytest
from bincraft import const
from bincraft.plugins import SliceContext
from bincraft.plugins.groups import get_app_plugins
from bincraft.plugins.js_npm_deps_plugin import JsNpmDepsPlugin
from craft_parts import Part, PartInfo, ProjectInfo


@pytest.fixture
def plugin(tmp_path: Path) -> JsNpmDepsPlugin:
    part_info = PartInfo(
        project_info=ProjectInfo(application_name="test", cache_dir=tmp_path),
        part=Part("npm-deps", {}),
    )
    properties = JsNpmDepsPlugin.properties_class.unmarshal({"source": "."})
    return JsNpmDepsPlugin(properties=properties, part_info=part_info)


def test_registered_for_bins_only():
    assert get_app_plugins(None, const.ProjectType.BINCRAFT)["js-npm-deps"] is (
        JsNpmDepsPlugin
    )
    assert "js-npm-deps" not in get_app_plugins(
        "ubuntu@26.04", const.ProjectType.SOURCECRAFT
    )


def test_no_hardcoded_tooling(plugin: JsNpmDepsPlugin):
    # npm comes from the recipe, as the Node of the JS plugin does.
    assert plugin.get_build_snaps() == set()
    assert plugin.get_build_packages() == set()
    assert plugin.get_build_environment() == {}


def test_install_never_runs_scripts(plugin: JsNpmDepsPlugin):
    install = plugin.get_build_commands()[0]

    npm_commands = [line.strip() for line in install.splitlines() if "npm " in line]
    assert npm_commands == [
        "npm ci --ignore-scripts --no-audit --no-fund",
        "npm install --ignore-scripts --no-audit --no-fund --no-package-lock",
    ]


def test_get_slices_returns_none(tmp_path: Path):
    slices = JsNpmDepsPlugin.get_slices(
        {Path("js-npm-deps/node_modules/dep/index.js")},
        "npm-deps",
        is_multi_part=True,
        context=SliceContext(project_name="js-greeter", prime_dir=tmp_path),
    )

    assert slices == {}


@pytest.mark.skipif(shutil.which("bash") is None, reason="requires bash")
@pytest.mark.parametrize(
    ("lock_file", "expected_npm"),
    [
        ("package-lock.json", "ci --ignore-scripts --no-audit --no-fund"),
        ("npm-shrinkwrap.json", "ci --ignore-scripts --no-audit --no-fund"),
        (None, "install --ignore-scripts --no-audit --no-fund --no-package-lock"),
    ],
)
def test_build_commands_stage_every_tree(
    plugin: JsNpmDepsPlugin, tmp_path: Path, lock_file: str | None, expected_npm: str
):
    build = tmp_path / "build"
    install = tmp_path / "install"
    tools = tmp_path / "tools"
    for directory in (build, install, tools):
        directory.mkdir()
    if lock_file:
        (build / lock_file).write_text("{}")
    # An npm that records how it was called and installs a workspace: most
    # packages at the top, one in a member, and one nested in another.
    npm = tools / "npm"
    npm.write_text(
        "#!/bin/bash\n"
        'echo "$*" > npm-arguments\n'
        "mkdir -p node_modules/dep/node_modules/nested node_modules/.bin\n"
        "mkdir -p 'packages/a member/node_modules/other'\n"
        "touch node_modules/dep/index.js node_modules/dep/node_modules/nested/index.js\n"
        "touch 'packages/a member/node_modules/other/index.js'\n"
        "ln -s ../dep/index.js node_modules/.bin/dep\n"
    )
    npm.chmod(0o755)
    script = tmp_path / "build.sh"
    script.write_text(
        "set -euo pipefail\n" + "\n".join(plugin.get_build_commands()) + "\n"
    )

    result = subprocess.run(
        ["bash", str(script)],
        cwd=build,
        env={
            **os.environ,
            "PATH": f"{tools}:{os.environ['PATH']}",
            "CRAFT_PART_INSTALL": str(install),
        },
        capture_output=True,
        text=True,
        check=False,
    )

    assert result.returncode == 0, result.stderr
    assert (build / "npm-arguments").read_text() == f"{expected_npm}\n"
    staged = install / "js-npm-deps"
    assert sorted(
        str(path.relative_to(staged))
        for path in staged.rglob("*")
        if path.is_symlink() or path.is_file()
    ) == [
        "node_modules/.bin/dep",
        "node_modules/dep/index.js",
        "node_modules/dep/node_modules/nested/index.js",
        "packages/a member/node_modules/other/index.js",
    ]
    # The commands of the tools keep working from where they are staged.
    assert (staged / "node_modules/.bin/dep").readlink() == Path("../dep/index.js")
    # Nothing but the trees is staged.
    assert sorted(path.name for path in install.iterdir()) == ["js-npm-deps"]
