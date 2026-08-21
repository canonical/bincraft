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

import json
import os
import shutil
import subprocess

import pytest
from bincraft.plugins import js_plugin
from bincraft.plugins.js_plugin import JsPlugin
from craft_parts import Part, PartInfo, ProjectInfo

requires_node = pytest.mark.skipif(
    shutil.which("node") is None, reason="requires a node executable"
)


@pytest.fixture
def plugin(tmp_path):
    part_info = PartInfo(
        project_info=ProjectInfo(application_name="test", cache_dir=tmp_path),
        part=Part("my-part", {}),
    )
    properties = JsPlugin.properties_class.unmarshal({"source": "."})
    return JsPlugin(properties=properties, part_info=part_info)


def test_get_build_commands(plugin):
    commands = plugin.get_build_commands()

    assert "TARBALL=$(npm pack --silent | tail -1)" in commands
    assert 'DEST="${CRAFT_PART_INSTALL}/usr/share/nodejs/${PKG_NAME}"' in commands
    # exec bits must be stripped so nothing under /usr/share is executable
    assert 'find "${DEST}" -type f -exec chmod a-x {} +' in commands
    # a package name outside the npm grammar must never reach the paths
    assert "invalid package name" in commands[0]


def test_bin_wrappers_generated_in_node(plugin):
    wrappers = plugin.get_build_commands()[-1]

    # wrappers are written by node itself; no package-controlled data may
    # pass through a shell parser (the old while-read stage was injectable)
    assert "fs.writeFileSync" in wrappers
    assert "while" not in wrappers
    assert "read -r" not in wrappers


def extract_wrapper_script():
    """Pull the node script out of the single-quoted `node -e` command."""
    command = JsPlugin._get_bin_wrappers_command()
    prefix = "node -e '"
    assert command.startswith(prefix)
    assert command.endswith("'")
    script = command[len(prefix) : -1]
    # a single quote inside the script would break the shell quoting
    assert "'" not in script
    return script


def extract_pkg_name_script():
    script = js_plugin._PKG_NAME_SCRIPT
    # a single quote inside the script would break the shell quoting
    assert "'" not in script
    return script


def test_build_environment_blocks_registry(plugin):
    env = plugin.get_build_environment()

    assert env["npm_config_registry"] == "https://localhost:1"
    assert env["NODE_ENV"] == "production"


def test_no_hardcoded_tooling(plugin):
    assert plugin.get_build_snaps() == set()
    assert plugin.get_build_packages() == set()


def run_bin_wrappers(tmp_path, package_json, payload=None, symlinks=None):
    """Run the wrapper node script against a fake extracted payload.

    Returns the completed process and the install directory.
    """
    build = tmp_path / "build"
    install = tmp_path / "install"
    share = install / "usr" / "share" / "nodejs" / package_json.get("name", "unnamed")
    build.mkdir(parents=True)
    share.mkdir(parents=True)
    (build / "package.json").write_text(json.dumps(package_json))
    for relpath, content in (payload or {}).items():
        file = share / relpath
        file.parent.mkdir(parents=True, exist_ok=True)
        file.write_bytes(content)
    for relpath, target in (symlinks or {}).items():
        (share / relpath).symlink_to(share / target)
    proc = subprocess.run(
        ["node", "-e", extract_wrapper_script()],
        cwd=build,
        env={**os.environ, "CRAFT_PART_INSTALL": str(install)},
        capture_output=True,
        text=True,
        check=False,
    )
    return proc, install


def run_pkg_name(tmp_path, package_json):
    """Run the package-name node script; None means no package.json at all."""
    build = tmp_path / "build"
    build.mkdir(parents=True)
    if package_json is not None:
        (build / "package.json").write_text(package_json)
    return subprocess.run(
        ["node", "-e", extract_pkg_name_script()],
        cwd=build,
        env=dict(os.environ),
        capture_output=True,
        text=True,
        check=False,
    )


@requires_node
def test_wrapper_for_js_target(tmp_path):
    proc, install = run_bin_wrappers(
        tmp_path,
        {"name": "greeter", "bin": {"greet": "cli.js"}},
        {"cli.js": b'#!/usr/bin/env node\nconsole.log("hi");\n'},
    )

    assert proc.returncode == 0, proc.stderr
    wrapper = install / "usr" / "bin" / "greet"
    assert wrapper.read_text() == (
        "#!/bin/sh\n"
        'export NODE_PATH="/usr/share/nodejs${NODE_PATH:+:$NODE_PATH}"\n'
        'exec /usr/bin/env node "/usr/share/nodejs/greeter/cli.js" "$@"\n'
    )
    assert wrapper.stat().st_mode & 0o777 == 0o755


@requires_node
def test_wrapper_without_shebang_runs_node(tmp_path):
    proc, install = run_bin_wrappers(
        tmp_path,
        {"name": "greeter", "bin": {"greet": "cli.js"}},
        {"cli.js": b'console.log("hi");\n'},
    )

    assert proc.returncode == 0, proc.stderr
    wrapper = (install / "usr" / "bin" / "greet").read_text()
    assert 'exec node "/usr/share/nodejs/greeter/cli.js" "$@"' in wrapper


@requires_node
def test_wrapper_for_shell_target(tmp_path):
    proc, install = run_bin_wrappers(
        tmp_path,
        {"name": "greeter", "bin": {"greet": "greet.sh"}},
        {"greet.sh": b"#!/bin/sh\necho hi\n"},
    )

    assert proc.returncode == 0, proc.stderr
    wrapper = (install / "usr" / "bin" / "greet").read_text()
    assert 'exec /bin/sh "/usr/share/nodejs/greeter/greet.sh" "$@"' in wrapper


@requires_node
def test_string_bin_uses_unscoped_name(tmp_path):
    proc, install = run_bin_wrappers(
        tmp_path,
        {"name": "@scope/greeter", "bin": "cli.js"},
        {"cli.js": b'console.log("hi");\n'},
    )

    assert proc.returncode == 0, proc.stderr
    wrapper = (install / "usr" / "bin" / "greeter").read_text()
    assert '"/usr/share/nodejs/@scope/greeter/cli.js"' in wrapper


@requires_node
def test_newline_in_target_fails_and_writes_nothing(tmp_path):
    # a literal newline used to smuggle a second, unvalidated entry through
    # the shell parsing stage and write outside /usr/bin
    proc, install = run_bin_wrappers(
        tmp_path,
        {"name": "greeter", "bin": {"greet": "cli.js\n../usr-root-pwn\tcli.js"}},
        {"cli.js": b'console.log("hi");\n'},
    )

    assert proc.returncode == 1
    assert "invalid bin target" in proc.stderr
    assert not list((install / "usr" / "bin").iterdir())
    assert not (install / "usr" / "usr-root-pwn").exists()


@requires_node
@pytest.mark.parametrize(
    "target",
    [
        "/etc/passwd",
        "../outside.js",
        "a/../../outside.js",
        "cli.js;rm -rf /",
        'cli".js',
        "cli$.js",
    ],
)
def test_bad_targets_fail(tmp_path, target):
    proc, _ = run_bin_wrappers(
        tmp_path,
        {"name": "greeter", "bin": {"greet": target}},
        {"cli.js": b'console.log("hi");\n'},
    )

    assert proc.returncode == 1
    assert "invalid bin target" in proc.stderr


@requires_node
@pytest.mark.parametrize("name", ["..", "a/b", "a b", 'a"b', ""])
def test_bad_names_fail(tmp_path, name):
    proc, _ = run_bin_wrappers(
        tmp_path,
        {"name": "greeter", "bin": {name: "cli.js"}},
        {"cli.js": b'console.log("hi");\n'},
    )

    assert proc.returncode == 1
    assert "invalid bin name" in proc.stderr


@requires_node
def test_missing_target_fails(tmp_path):
    proc, _ = run_bin_wrappers(
        tmp_path,
        {"name": "greeter", "bin": {"greet": "gone.js"}},
    )

    assert proc.returncode == 1
    assert "not in the published file set" in proc.stderr


@requires_node
def test_dot_target_fails(tmp_path):
    proc, _ = run_bin_wrappers(
        tmp_path,
        {"name": "greeter", "bin": {"greet": "."}},
        {"cli.js": b'console.log("hi");\n'},
    )

    assert proc.returncode == 1
    assert "invalid bin target" in proc.stderr


@requires_node
def test_symlink_target_fails(tmp_path):
    proc, _ = run_bin_wrappers(
        tmp_path,
        {"name": "greeter", "bin": {"greet": "link.js"}},
        {"cli.js": b'console.log("hi");\n'},
        symlinks={"link.js": "cli.js"},
    )

    assert proc.returncode == 1
    assert "not a regular file" in proc.stderr


@requires_node
def test_missing_name_fails_cleanly(tmp_path):
    proc, _ = run_bin_wrappers(
        tmp_path,
        {"bin": {"greet": "cli.js"}},
        {"cli.js": b'console.log("hi");\n'},
    )

    assert proc.returncode == 1
    assert "invalid package name" in proc.stderr
    assert "TypeError" not in proc.stderr


@requires_node
def test_missing_package_json_fails_cleanly(tmp_path):
    build = tmp_path / "build"
    build.mkdir()
    proc = subprocess.run(
        ["node", "-e", extract_wrapper_script()],
        cwd=build,
        env={**os.environ, "CRAFT_PART_INSTALL": str(tmp_path / "install")},
        capture_output=True,
        text=True,
        check=False,
    )

    assert proc.returncode == 1
    assert "missing or unreadable package.json" in proc.stderr


@requires_node
def test_unset_install_dir_fails_cleanly(tmp_path):
    build = tmp_path / "build"
    build.mkdir()
    (build / "package.json").write_text('{"name": "greeter"}')
    env = {k: v for k, v in os.environ.items() if k != "CRAFT_PART_INSTALL"}
    proc = subprocess.run(
        ["node", "-e", extract_wrapper_script()],
        cwd=build,
        env=env,
        capture_output=True,
        text=True,
        check=False,
    )

    assert proc.returncode == 1
    assert "CRAFT_PART_INSTALL is not set" in proc.stderr


@requires_node
def test_empty_bin_map_creates_no_bin_dir(tmp_path):
    proc, install = run_bin_wrappers(tmp_path, {"name": "greeter", "bin": {}})

    assert proc.returncode == 0, proc.stderr
    assert not (install / "usr" / "bin").exists()


@requires_node
def test_pkg_name_missing_name_fails_cleanly(tmp_path):
    proc = run_pkg_name(tmp_path, "{}")

    assert proc.returncode == 1
    assert "invalid package name" in proc.stderr
    assert "TypeError" not in proc.stderr


@requires_node
def test_pkg_name_missing_package_json_fails_cleanly(tmp_path):
    proc = run_pkg_name(tmp_path, None)

    assert proc.returncode == 1
    assert "missing or unreadable package.json" in proc.stderr


@requires_node
def test_pkg_name_valid(tmp_path):
    proc = run_pkg_name(tmp_path, '{"name": "@scope/greeter"}')

    assert proc.returncode == 0, proc.stderr
    assert proc.stdout == "@scope/greeter"


@requires_node
def test_native_binary_target_fails(tmp_path):
    proc, _ = run_bin_wrappers(
        tmp_path,
        {"name": "greeter", "bin": {"greet": "tool"}},
        {"tool": b"\x7fELF\x02\x01\x01\x00\x00\x00"},
    )

    assert proc.returncode == 1
    assert "not a script" in proc.stderr


@requires_node
def test_no_bin_is_a_noop(tmp_path):
    proc, install = run_bin_wrappers(tmp_path, {"name": "greeter"})

    assert proc.returncode == 0, proc.stderr
    assert not (install / "usr" / "bin").exists()
