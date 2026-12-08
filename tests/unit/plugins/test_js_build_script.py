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

"""Tests of the Node script that does the build step of the JS plugin."""

import json
import os
import shutil
import subprocess
from pathlib import Path
from typing import Any

import pytest
from bincraft.plugins import js_plugin
from craft_parts import Part, PartInfo, ProjectInfo

_SCRIPT = Path(js_plugin.__file__).parent / "js" / "build.cjs"

# What npm publishes for a set of packages, recorded from the real npm.
_PUBLISHED_FILES = json.loads(
    (Path(__file__).parent / "data" / "js_published_files.json").read_text()
)

_NODE_SHEBANG = b"#!/usr/bin/env node\n"


pytestmark = pytest.mark.skipif(
    shutil.which("node") is None, reason="requires a node executable"
)


def write_tree(directory: Path, files: dict[str, Any]) -> None:
    """Write files given as a mapping of relative path to content.

    A dictionary is written as JSON, and the content of a path that ends with
    a slash is ignored: it makes an empty directory.
    """
    for name, content in files.items():
        path = directory / name
        if name.endswith("/"):
            path.mkdir(parents=True, exist_ok=True)
            continue
        path.parent.mkdir(parents=True, exist_ok=True)
        if isinstance(content, dict):
            path.write_text(json.dumps(content))
        elif isinstance(content, bytes):
            path.write_bytes(content)
        else:
            path.write_text(content)


def list_files(directory: Path) -> list[str]:
    """List the files and symlinks under a directory, relative to it."""
    return sorted(
        str(path.relative_to(directory))
        for path in directory.rglob("*")
        if path.is_symlink() or not path.is_dir()
    )


class Project:
    """The directories of a part that the script runs in."""

    def __init__(self, root: Path) -> None:
        self.build = root / "build"
        self.install = root / "install"
        self.stage = root / "stage"
        self.build.mkdir()
        self.stage.mkdir()

    @property
    def nodejs(self) -> Path:
        """Where the packages are installed."""
        return self.install / "usr/share/nodejs"

    @property
    def doc(self) -> Path:
        """Where the documentation of the bin is installed."""
        return self.install / "usr/share/doc/js-my-bin"

    def write(self, files: dict[str, Any], *, subdir: str = ".") -> None:
        """Write files of the source."""
        write_tree(self.build / subdir, files)

    def run(
        self,
        *arguments: str,
        subdir: str = ".",
        env: dict[str, str | None] | None = None,
    ) -> subprocess.CompletedProcess[str]:
        """Run steps of the script from a directory of the source."""
        environment: dict[str, str | None] = {
            **os.environ,
            "CRAFT_PART_BUILD": str(self.build),
            "CRAFT_PART_INSTALL": str(self.install),
            "CRAFT_STAGE": str(self.stage),
            "CRAFT_PROJECT_NAME": "js-my-bin",
            **(env or {}),
        }
        return subprocess.run(
            ["node", str(_SCRIPT), *arguments],
            cwd=self.build / subdir,
            env={key: value for key, value in environment.items() if value is not None},
            capture_output=True,
            text=True,
            check=False,
        )

    def install_ok(self, *arguments: str, subdir: str = ".") -> str:
        """Run the install step, which must succeed, and return what it reported."""
        result = self.run(*arguments, "install", subdir=subdir)
        assert result.returncode == 0, result.stderr
        return result.stderr

    def install_error(self, *arguments: str, subdir: str = ".") -> str:
        """Run the install step, which must fail cleanly, and return its error."""
        result = self.run(*arguments, "install", subdir=subdir)
        assert result.returncode == 1, result.stderr
        # A failure is a message, not a JavaScript exception.
        assert "    at " not in result.stderr
        assert result.stderr.startswith("js plugin: ")
        return result.stderr


@pytest.fixture
def project(tmp_path: Path) -> Project:
    return Project(tmp_path)


# -- The selection of the files to publish ----------------------------------


@pytest.mark.parametrize("name", sorted(_PUBLISHED_FILES["cases"]))
def test_selects_the_files_npm_publishes(project: Project, name: str):
    case = _PUBLISHED_FILES["cases"][name]
    tree = _PUBLISHED_FILES["tree"]
    package_dir = project.build / case["dir"]

    write_tree(project.build, case["root"])
    if case["tree"]:
        write_tree(package_dir, tree["files"])
        for link, target in tree["symlinks"].items():
            (package_dir / link).symlink_to(target)
    write_tree(package_dir, {**case["files"], "package.json": case["package"]})

    result = project.run("list", subdir=case["dir"])

    assert result.returncode == 0, result.stderr
    assert result.stdout.splitlines() == case["expected"]


def test_bundled_dependencies_fail(project: Project):
    project.write(
        {
            "package.json": {"name": "greeter", "bundleDependencies": ["dep"]},
            "node_modules/dep/index.js": "",
        }
    )

    assert "bundles dependencies" in project.install_error()


# -- The layout of the bin ----------------------------------------------------


def test_install_layout(project: Project):
    project.write(
        {
            "package.json": {"name": "greeter", "version": "1.0.0", "main": "index.js"},
            "index.js": "",
            "lib/util.js": "",
            "LICENSE": "",
            "NOTICE.txt": "",
            "README.md": "",
            "CHANGELOG.md": "",
            "docs/README.md": "",
        }
    )
    (project.build / "lib/util.js").chmod(0o755)

    report = project.install_ok()

    assert "installed greeter to /usr/share/nodejs/greeter" in report
    assert list_files(project.install) == [
        "usr/share/doc/js-my-bin/CHANGELOG.md",
        "usr/share/doc/js-my-bin/LICENSE",
        "usr/share/doc/js-my-bin/NOTICE.txt",
        "usr/share/doc/js-my-bin/README.md",
        # Only the files at the top of the package are documentation of the bin.
        "usr/share/nodejs/greeter/docs/README.md",
        "usr/share/nodejs/greeter/index.js",
        "usr/share/nodejs/greeter/lib/util.js",
        "usr/share/nodejs/greeter/package.json",
    ]
    # Nothing under /usr/share is executable.
    assert (project.nodejs / "greeter/lib/util.js").stat().st_mode & 0o777 == 0o644


def test_install_scoped_package(project: Project):
    project.write({"package.json": {"name": "@scope/greeter"}, "index.js": ""})

    project.install_ok()

    assert (project.nodejs / "@scope/greeter/index.js").is_file()


def test_install_replaces_an_earlier_build(project: Project):
    project.write({"package.json": {"name": "greeter"}, "index.js": ""})
    write_tree(project.nodejs, {"greeter/stale.js": ""})

    project.install_ok()

    assert list_files(project.nodejs) == ["greeter/index.js", "greeter/package.json"]


def test_install_never_ships_node_modules(project: Project):
    project.write(
        {
            "package.json": {"name": "greeter", "dependencies": {"dep": "*"}},
            "index.js": "",
            "node_modules/dep/package.json": {"name": "dep"},
        }
    )

    project.install_ok()

    assert list_files(project.nodejs) == ["greeter/index.js", "greeter/package.json"]


@pytest.mark.parametrize(
    "manifest",
    [
        pytest.param({"man": "./man/greet.1"}, id="man"),
        pytest.param({"man": ["man/greet.1"]}, id="man-list"),
        pytest.param({"directories": {"man": "man"}}, id="directories"),
    ],
)
def test_install_skips_manual_pages(project: Project, manifest: dict[str, Any]):
    project.write(
        {
            "package.json": {"name": "greeter", **manifest},
            "index.js": "",
            "man/greet.1": "",
        }
    )

    project.install_ok()

    assert list_files(project.nodejs) == ["greeter/index.js", "greeter/package.json"]


def test_install_member_of_a_workspace_takes_the_licence_of_the_root(
    project: Project,
):
    project.write(
        {
            "package.json": {"name": "root", "workspaces": ["packages/*"]},
            "LICENSE": "the licence",
            "NOTICE": "the notice",
            "README.md": "the readme of the root",
            "packages/greeter/package.json": {"name": "greeter"},
            "packages/greeter/index.js": "",
        }
    )

    report = project.install_ok(subdir="packages/greeter")

    assert "using ../../LICENSE as a legal file of the package" in report
    # Only the legal files are inherited.
    assert list_files(project.doc) == ["LICENSE", "NOTICE"]
    assert (project.doc / "LICENSE").read_text() == "the licence"


def test_install_member_of_a_workspace_keeps_its_own_licence(project: Project):
    project.write(
        {
            "package.json": {"name": "root", "workspaces": ["packages/*"]},
            "LICENSE": "the licence of the root",
            "packages/greeter/package.json": {"name": "greeter"},
            "packages/greeter/LICENSE.md": "the licence of the member",
            "packages/greeter/index.js": "",
        }
    )

    project.install_ok(subdir="packages/greeter")

    assert list_files(project.doc) == ["LICENSE.md"]


def test_install_does_not_look_for_a_licence_above_the_source(tmp_path: Path):
    (tmp_path / "LICENSE").write_text("not of this source")
    project = Project(tmp_path)
    project.write({"package.json": {"name": "greeter"}, "index.js": ""})

    report = project.install_ok()

    assert "no licence file found for the package" in report
    assert not project.doc.exists()


@pytest.mark.parametrize(
    ("env", "error"),
    [
        ({"CRAFT_PART_INSTALL": None}, "CRAFT_PART_INSTALL is not set"),
        ({"CRAFT_PROJECT_NAME": None}, "CRAFT_PROJECT_NAME is not set"),
        ({"CRAFT_PROJECT_NAME": "../escape"}, "CRAFT_PROJECT_NAME is not set"),
    ],
)
def test_install_needs_its_environment(
    project: Project, env: dict[str, str | None], error: str
):
    project.write({"package.json": {"name": "greeter"}, "index.js": ""})

    result = project.run("install", env=env)

    assert result.returncode == 1
    assert error in result.stderr


@pytest.mark.parametrize(
    "manifest",
    [
        pytest.param("{}", id="no-name"),
        pytest.param('{"name": "../escape"}', id="traversal"),
        pytest.param('{"name": "a/b/c"}', id="nested"),
        pytest.param('{"name": "@scope"}', id="scope-only"),
        pytest.param('{"name": ".hidden"}', id="hidden"),
        pytest.param('{"name": ["greeter"]}', id="not-a-string"),
    ],
)
def test_invalid_package_name_fails(project: Project, manifest: str):
    project.write({"package.json": manifest, "index.js": ""})

    assert "invalid package name" in project.install_error()
    assert not project.install.exists()


def test_missing_package_json_fails(project: Project):
    assert "cannot read" in project.install_error()


def test_malformed_package_json_fails(project: Project):
    project.write({"package.json": "{"})

    assert "cannot read" in project.install_error()


def test_unknown_step_fails(project: Project):
    project.write({"package.json": {"name": "greeter"}})

    result = project.run("publish")

    assert result.returncode == 1
    assert "    at " not in result.stderr
    assert result.stderr.startswith("js plugin: ")
    assert "expected steps among link, build, install, list" in result.stderr


@pytest.mark.parametrize(
    "arguments",
    [
        pytest.param((), id="empty"),
        pytest.param(("--ignore-entry-point=./dist/index.js",), id="option-only"),
    ],
)
def test_no_steps_fails(project: Project, arguments: tuple[str, ...]):
    project.write({"package.json": {"name": "greeter"}})

    result = project.run(*arguments)

    assert result.returncode == 1
    assert "    at " not in result.stderr
    assert result.stderr.startswith("js plugin: ")
    assert "expected steps among link, build, install, list" in result.stderr


def test_unknown_option_fails(project: Project):
    project.write({"package.json": {"name": "greeter"}})

    result = project.run("--unknown", "list")

    assert result.returncode == 1
    assert "    at " not in result.stderr
    assert result.stderr.startswith("js plugin: ")
    # The option is what is reported, and not the steps.
    assert "--unknown" in result.stderr
    assert "expected steps" not in result.stderr


def test_option_without_value_fails(project: Project):
    project.write({"package.json": {"name": "greeter"}})

    result = project.run("list", "--ignore-entry-point")

    assert result.returncode == 1
    assert "    at " not in result.stderr
    assert result.stderr.startswith("js plugin: ")
    assert "--ignore-entry-point" in result.stderr
    assert "expected steps" not in result.stderr


# -- The check of the entry points --------------------------------------------


@pytest.mark.parametrize(
    ("manifest", "missing"),
    [
        pytest.param({"main": "dist/index.js"}, "main: dist/index.js", id="main"),
        pytest.param(
            {"types": "dist/index.d.ts"}, "types: dist/index.d.ts", id="types"
        ),
        pytest.param(
            {"typings": "./index.d.ts"}, "typings: ./index.d.ts", id="typings"
        ),
        pytest.param({"bin": "dist/cli.js"}, "bin greeter: dist/cli.js", id="bin"),
        pytest.param(
            {"bin": {"greet": "./dist/cli.js"}}, "bin greet: dist/cli.js", id="bin-map"
        ),
        pytest.param(
            {"exports": "./dist/index.js"}, "exports: ./dist/index.js", id="exports"
        ),
        pytest.param(
            {"exports": {".": {"import": "./dist/index.mjs", "require": "./index.js"}}},
            "exports: ./dist/index.mjs",
            id="exports-condition",
        ),
        pytest.param(
            {"exports": {".": "./index.js", "./sub": {"types": "./sub.d.ts"}}},
            "exports: ./sub.d.ts",
            id="exports-subpath",
        ),
        pytest.param(
            {"exports": {".": [{"import": "./dist/index.mjs"}, "./dist/index.js"]}},
            "exports: ./dist/index.mjs",
            id="exports-alternatives",
        ),
        pytest.param(
            {"exports": {"./*": "./dist/*.js"}},
            "exports: ./dist/*.js",
            id="exports-pattern",
        ),
        pytest.param(
            # Only the * is special: as a glob, this would match index.js.
            {"exports": {"./*": "./*.j?"}},
            "exports: ./*.j?",
            id="exports-pattern-is-not-a-glob",
        ),
        pytest.param(
            {"exports": {"./dist/": "./dist/"}},
            "exports: ./dist/",
            id="exports-directory",
        ),
    ],
)
def test_missing_entry_point_fails(
    project: Project, manifest: dict[str, Any], missing: str
):
    project.write({"package.json": {"name": "greeter", **manifest}, "index.js": ""})

    error = project.install_error()

    assert "these entry points of package.json are not among the files" in error
    assert f"  {missing}\n" in error
    assert "js-build-commands" in error
    assert not project.install.exists()


@pytest.mark.parametrize(
    "manifest",
    [
        pytest.param({}, id="nothing-declared"),
        pytest.param({"main": "index"}, id="main-without-extension"),
        pytest.param({"main": "./lib"}, id="main-directory"),
        pytest.param(
            {"main": "./index.js", "types": "index.d.ts"}, id="main-and-types"
        ),
        pytest.param({"exports": {"./package.json": "./package.json"}}, id="exports"),
        # A pattern or a directory needs one file that matches.
        pytest.param({"exports": {"./*": "./lib/*.js"}}, id="exports-pattern"),
        pytest.param({"exports": {"./lib/": "./lib/"}}, id="exports-directory"),
        # One alternative that can be used is enough.
        pytest.param(
            {"exports": {".": [{"import": "./dist/index.mjs"}, "./index.js"]}},
            id="exports-alternatives",
        ),
        pytest.param({"exports": {"./internal": None}}, id="exports-null"),
        # A condition that neither Node nor TypeScript resolves.
        pytest.param({"exports": {".": {"deno": "./mod.ts"}}}, id="exports-other"),
    ],
)
def test_declared_entry_points_present(project: Project, manifest: dict[str, Any]):
    project.write(
        {
            "package.json": {"name": "greeter", **manifest},
            "index.js": "",
            "index.d.ts": "",
            "lib/index.js": "",
        }
    )

    project.install_ok()


def test_ignored_entry_point(project: Project):
    project.write(
        {
            "package.json": {
                "name": "greeter",
                "exports": {".": "./index.js", "./stream": "./dist/stream.cjs"},
                "types": "./index.d.ts",
            },
            "index.js": "",
        }
    )

    report = project.install_ok(
        "--ignore-entry-point=./dist/stream.cjs", "--ignore-entry-point=./index.d.ts"
    )

    assert "ignoring the missing entry point exports: ./dist/stream.cjs" in report
    assert "ignoring the missing entry point types: ./index.d.ts" in report
    assert (project.nodejs / "greeter/index.js").is_file()


def test_ignored_entry_point_that_is_not_missing_fails(project: Project):
    project.write(
        {"package.json": {"name": "greeter", "main": "index.js"}, "index.js": ""}
    )

    error = project.install_error("--ignore-entry-point=index.js")

    assert "lists 'index.js', which is not a missing entry point" in error


def test_missing_command_cannot_be_ignored(project: Project):
    project.write(
        {
            "package.json": {"name": "greeter", "bin": {"greet": "cli.js"}},
            "index.js": "",
        }
    )

    error = project.install_error("--ignore-entry-point=cli.js")

    assert "  bin greet: cli.js\n" in error


# -- The commands ---------------------------------------------------------------


def install_command(
    project: Project, target: bytes, *, name: str = "greeter", bin_field: Any = None
) -> Path:
    """Install a package that has one command, and return the directory of commands."""
    project.write(
        {
            "package.json": {
                "name": name,
                "bin": {"greet": "cli.js"} if bin_field is None else bin_field,
            },
            "cli.js": target,
        }
    )
    project.install_ok()
    return project.install / "usr/bin"


@pytest.mark.parametrize(
    "target",
    [
        pytest.param(_NODE_SHEBANG + b"main();\n", id="env-node"),
        pytest.param(b"#!/usr/bin/node\nmain();\n", id="node"),
        pytest.param(b"#! /usr/bin/env  nodejs \nmain();\n", id="nodejs"),
        pytest.param(b"main();\n", id="no-shebang"),
        pytest.param(b"", id="empty"),
    ],
)
def test_command_of_a_node_script(project: Project, target: bytes):
    command = install_command(project, target) / "greet"

    assert command.read_text() == (
        "#!/usr/bin/node\n"
        'process.argv[1] = "/usr/share/nodejs/greeter/cli.js";\n'
        'require("node:module").runMain();\n'
    )
    assert command.stat().st_mode & 0o777 == 0o755
    # The target is not executable: it is reached through the command.
    assert (project.nodejs / "greeter/cli.js").stat().st_mode & 0o777 == 0o644


@pytest.mark.parametrize(
    ("first_line", "interpreter"),
    [
        # Node only takes options on its command line, which a shell passes.
        pytest.param(
            b"#!/usr/bin/env -S node --no-warnings --stack-size=2000",
            "/usr/bin/node --no-warnings --stack-size=2000",
            id="node-options",
        ),
        # Linux would not split these words, but macOS and npm on Windows do.
        pytest.param(
            b"#!/usr/bin/env node --no-warnings",
            "/usr/bin/node --no-warnings",
            id="node-options-without-env-S",
        ),
        pytest.param(
            b"#!/usr/local/bin/nodejs --no-warnings",
            "/usr/bin/node --no-warnings",
            id="node-options-without-env",
        ),
        pytest.param(b"#!/bin/sh", "/bin/sh", id="sh"),
        pytest.param(b"#! /usr/bin/env  sh -eu\r", "/bin/sh -eu", id="env-sh"),
        pytest.param(b"#!/usr/bin/env bash", "/bin/bash", id="env-bash"),
        # An interpreter is named by its path in Ubuntu, wherever upstream has it.
        pytest.param(b"#!/usr/local/bin/bash -e", "/bin/bash -e", id="bash"),
    ],
)
def test_command_of_a_script_that_needs_a_shell(
    project: Project, first_line: bytes, interpreter: str
):
    command = install_command(project, first_line + b"\n") / "greet"

    assert command.read_text() == (
        f'#!/bin/sh\nexec {interpreter} "/usr/share/nodejs/greeter/cli.js" "$@"\n'
    )
    assert command.stat().st_mode & 0o777 == 0o755


@pytest.mark.parametrize(
    ("first_line", "essentials"),
    [
        pytest.param(b"#!/usr/bin/env node", ["nodejs_bins"], id="node"),
        pytest.param(
            b"#!/usr/bin/env -S node --no-warnings",
            ["base-files_bin", "dash_bins", "nodejs_bins"],
            id="node-options",
        ),
        pytest.param(b"#!/bin/sh", ["base-files_bin", "dash_bins"], id="sh"),
        pytest.param(
            b"#!/bin/bash", ["base-files_bin", "bash_bins", "dash_bins"], id="bash"
        ),
    ],
)
def test_plugin_knows_the_slices_of_a_command(
    project: Project, first_line: bytes, essentials: list[str]
):
    command = install_command(project, first_line + b"\n") / "greet"

    # The plugin reads the command back when it generates the slices.
    assert sorted(js_plugin._get_wrapper_essentials(command)) == essentials


@pytest.mark.parametrize("interpreter", ["python3", "perl", "zsh", "deno", "bun"])
def test_command_of_an_unknown_interpreter_fails(project: Project, interpreter: str):
    project.write(
        {
            "package.json": {"name": "greeter", "bin": {"greet": "lib/cli"}},
            "lib/cli": f"#!/usr/bin/env {interpreter}\n",
        }
    )

    # Its slice could not be named in the essentials of the command.
    assert (
        f"cannot install the command 'greet' (lib/cli): it runs under '{interpreter}',"
        " and the plugin only knows the slices of node, sh, bash\n"
    ) in project.install_error()
    assert not (project.install / "usr/bin").exists()


def test_command_named_after_a_scoped_package(project: Project):
    commands = install_command(project, b"", name="@scope/greeter", bin_field="cli.js")

    assert list_files(commands) == ["greeter"]
    assert (
        '"/usr/share/nodejs/@scope/greeter/cli.js"'
        in (commands / "greeter").read_text()
    )


def test_command_target_is_kept_inside_the_package(project: Project):
    # As npm does, a target is resolved inside the package, whatever it says.
    commands = install_command(project, b"", bin_field={"greet": "../../../cli.js"})

    assert '"/usr/share/nodejs/greeter/cli.js"' in (commands / "greet").read_text()


def test_command_name_is_kept_inside_the_directory_of_commands(project: Project):
    # As npm does, only the last component of a name is used.
    commands = install_command(project, b"", bin_field={"../../etc/greet": "cli.js"})

    assert list_files(commands) == ["greet"]
    assert not (project.install / "etc").exists()


@pytest.mark.parametrize("name", ["..", "a b", 'a"b', "a$b", "a;b", ".hidden", "a\nb"])
def test_invalid_command_name_fails(project: Project, name: str):
    project.write(
        {"package.json": {"name": "greeter", "bin": {name: "cli.js"}}, "cli.js": ""}
    )

    assert "invalid command name" in project.install_error()
    assert not (project.install / "usr/bin").exists()


@pytest.mark.parametrize(
    "bin_field",
    [
        pytest.param({}, id="empty"),
        pytest.param({"": "cli.js"}, id="empty-name"),
        pytest.param({"greet": ""}, id="empty-target"),
        pytest.param({"greet": 1}, id="target-not-a-string"),
        pytest.param(["cli.js"], id="list"),
        pytest.param(None, id="null"),
    ],
)
def test_no_valid_command_installs_none(project: Project, bin_field: Any):
    project.write({"package.json": {"name": "greeter", "bin": bin_field}, "cli.js": ""})

    project.install_ok()

    assert not (project.install / "usr/bin").exists()


def test_command_target_with_a_newline_fails_and_writes_nothing(project: Project):
    # A newline once smuggled a second, unchecked entry into a shell loop.
    project.write(
        {
            "package.json": {
                "name": "greeter",
                "bin": {"greet": "cli.js\n../usr-root-pwn\tcli.js"},
            },
            "cli.js": "",
        }
    )

    assert "not among the files to publish" in project.install_error()
    assert not project.install.exists()


@pytest.mark.parametrize(
    "target", ['cli".js', "cli$.js", "cli;rm -rf .js", "cli`id`.js"]
)
def test_command_target_is_never_parsed_by_a_shell(project: Project, target: str):
    # In a command that runs under Node, the path is a JSON string.
    project.write(
        {"package.json": {"name": "greeter", "bin": {"greet": target}}, target: ""}
    )

    project.install_ok()

    command = (project.install / "usr/bin/greet").read_text().splitlines()
    assert command[1] == (
        f"process.argv[1] = {json.dumps('/usr/share/nodejs/greeter/' + target)};"
    )


@pytest.mark.parametrize(
    "target",
    [
        'cli".sh',
        "cli$HOME.sh",
        "cli$(id).sh",
        "cli;rm -rf .sh",
        "cli`id`.sh",
        "cli'.sh",
        "cli ?[a].sh",
        "~cli.sh",
    ],
)
def test_shell_command_quotes_its_target(project: Project, target: str):
    project.write(
        {
            "package.json": {"name": "greeter", "bin": {"greet": target}},
            target: "#!/bin/sh\n",
        }
    )

    project.install_ok()

    shebang, command = (project.install / "usr/bin/greet").read_text().splitlines()
    assert shebang == "#!/bin/sh"
    assert command.startswith("exec /bin/sh ")
    # What a shell makes of the command: one word for the target, as it is.
    words = subprocess.run(
        ["sh", "-c", command.replace("exec", "printf '%s\\n'", 1), "sh", "a", "b c"],
        capture_output=True,
        text=True,
        check=True,
    )
    assert words.stdout.splitlines() == [
        "/bin/sh",
        f"/usr/share/nodejs/greeter/{target}",
        "a",
        "b c",
    ]


@pytest.mark.parametrize(
    "first_line",
    [
        pytest.param("#!/bin/sh -c $(reboot)", id="expansion"),
        pytest.param('#!/usr/bin/env -S node "--title=a b"', id="quotes"),
        pytest.param("#!/usr/bin/env -S node --title=a\\ b", id="escape"),
        pytest.param("#!/usr/bin/env -i node", id="env-option"),
        pytest.param("#!/usr/bin/env -S -i node", id="env-option-after-S"),
        pytest.param("#!/usr/bin/env -Snode", id="env-S-without-a-blank"),
        pytest.param("#!/usr/bin/env NODE_ENV=production node", id="env-variable"),
        pytest.param("#!/usr/bin/env", id="env-alone"),
        pytest.param("#!/usr/bin/env -S", id="env-S-alone"),
        pytest.param("#!", id="empty"),
        pytest.param("#!/usr/bin/n\u00f6de", id="not-ascii"),
    ],
)
def test_command_with_an_unsupported_first_line_fails(
    project: Project, first_line: str
):
    project.write(
        {
            "package.json": {"name": "greeter", "bin": {"greet": "cli.js"}},
            "cli.js": first_line + "\n",
        }
    )

    # Neither guessed at nor handed to a shell.
    assert (
        "cannot install the command 'greet' (cli.js): "
        f"its first line is not supported: {first_line}\n"
    ) in project.install_error()
    assert not (project.install / "usr/bin").exists()


def test_command_with_an_endless_first_line_fails(project: Project):
    project.write(
        {
            "package.json": {"name": "greeter", "bin": {"greet": "cli.js"}},
            "cli.js": "#!/usr/bin/node " + "--no-warnings " * 100,
        }
    )

    assert "its first line is not supported" in project.install_error()
    assert not (project.install / "usr/bin").exists()


def test_command_of_a_symlink_fails(project: Project):
    project.write(
        {"package.json": {"name": "greeter", "bin": {"greet": "link.js"}}, "cli.js": ""}
    )
    (project.build / "link.js").symlink_to("cli.js")

    # npm never publishes a symlink.
    assert "  bin greet: link.js\n" in project.install_error()


def test_command_of_a_native_executable_fails(project: Project):
    project.write(
        {
            "package.json": {"name": "greeter", "bin": {"greet": "tool"}},
            "tool": b"\x7fELF\x02\x01\x01\x00\x00\x00",
        }
    )

    assert (
        "cannot install the command 'greet' (tool): it is not a script\n"
    ) in project.install_error()
    assert not (project.install / "usr/bin").exists()


# -- The linking of dependencies ------------------------------------------------


def stage_package(project: Project, name: str, **manifest: Any) -> Path:
    """Put a package where the bins of the build root are, and return its directory."""
    directory = project.stage / "usr/share/nodejs" / name
    write_tree(directory, {"package.json": {"name": name, **manifest}, "index.js": ""})
    return directory


def stage_npm_package(
    project: Project, name: str, *, under: str = ".", **manifest: Any
) -> Path:
    """Put a package in the tree of a js-npm-deps part, and return its directory."""
    directory = project.stage / "js-npm-deps" / under / "node_modules" / name
    write_tree(directory, {"package.json": {"name": name, **manifest}, "index.js": ""})
    return directory


def test_link_runtime_dependencies_from_the_build_root(project: Project):
    dep = stage_package(project, "dep")
    scoped = stage_package(project, "@scope/dep")
    peer = stage_package(project, "peer")
    optional = stage_package(project, "optional")
    project.write(
        {
            "package.json": {
                "name": "greeter",
                "dependencies": {"dep": "^1.0.0", "@scope/dep": "*"},
                "peerDependencies": {"peer": "*"},
                "optionalDependencies": {"optional": "*"},
            }
        }
    )

    result = project.run("link")

    assert result.returncode == 0, result.stderr
    modules = project.build / "node_modules"
    assert (modules / "dep").readlink() == dep
    assert (modules / "@scope/dep").readlink() == scoped
    assert (modules / "peer").readlink() == peer
    assert (modules / "optional").readlink() == optional
    assert f"linked node_modules/dep -> {dep}" in result.stderr


def test_link_reports_a_runtime_dependency_that_is_missing(project: Project):
    project.write(
        {
            "package.json": {
                "name": "greeter",
                "dependencies": {"@scope/my_dep": "*", "@types/my-dep": "*"},
            }
        }
    )

    result = project.run("link")

    assert result.returncode == 0, result.stderr
    assert not (project.build / "node_modules").exists()
    assert (
        "the dependency '@scope/my_dep' is not in the build root "
        "(/usr/share/nodejs/@scope/my_dep). If the build needs it, add its slice "
        "to build-slices, probably bin-js-scope-my-dep_libs."
    ) in result.stderr
    assert "probably bin-ts-types-my-dep_types." in result.stderr


def test_link_dev_dependencies_from_the_npm_tree(project: Project):
    tool = stage_npm_package(project, "tool")
    project.write(
        {"package.json": {"name": "greeter", "devDependencies": {"tool": "*"}}}
    )

    result = project.run("link")

    assert result.returncode == 0, result.stderr
    assert (project.build / "node_modules/tool").readlink() == tool


def test_link_prefers_the_build_root_for_a_dev_dependency(project: Project):
    stage_npm_package(project, "tool")
    tool = stage_package(project, "tool")
    project.write(
        {"package.json": {"name": "greeter", "devDependencies": {"tool": "*"}}}
    )

    project.run("link")

    assert (project.build / "node_modules/tool").readlink() == tool


def test_link_never_takes_a_runtime_dependency_from_the_npm_tree(project: Project):
    stage_npm_package(project, "dep")
    stage_npm_package(project, "both")
    project.write(
        {
            "package.json": {
                "name": "greeter",
                "dependencies": {"dep": "*", "both": "*"},
                # What ships decides: a runtime dependency that is also a
                # devDependency is still a runtime dependency.
                "devDependencies": {"both": "*"},
            }
        }
    )

    result = project.run("link")

    assert result.returncode == 0, result.stderr
    assert not (project.build / "node_modules").exists()
    assert "the dependency 'dep' is not in the build root" in result.stderr
    assert "the dependency 'both' is not in the build root" in result.stderr


def test_link_alias(project: Project):
    real = stage_package(project, "real-pkg")
    project.write(
        {
            "package.json": {
                "name": "greeter",
                "dependencies": {"alias": "npm:real-pkg@^1"},
            }
        }
    )

    project.run("link")

    assert (project.build / "node_modules/alias").readlink() == real


@pytest.mark.parametrize(
    "dependencies",
    [
        pytest.param(
            {
                "peerDependencies": {"dep": "npm:real-pkg@1"},
                "peerDependenciesMeta": {"dep": {"optional": True}},
            },
            id="optional-peer",
        ),
        pytest.param(
            {
                "dependencies": {"dep": "npm:real-pkg@1"},
                "peerDependencies": {"dep": "*"},
            },
            id="regular-over-peer",
        ),
        pytest.param(
            {
                "dependencies": {"dep": "*"},
                "optionalDependencies": {"dep": "npm:real-pkg@1"},
            },
            id="optional-over-regular",
        ),
    ],
)
def test_link_dependency_declared_twice(project: Project, dependencies: dict[str, Any]):
    real = stage_package(project, "real-pkg")
    project.write({"package.json": {"name": "greeter", **dependencies}})

    project.run("link")

    # The same declaration wins as in the slices, which declare this link.
    assert (project.build / "node_modules/dep").readlink() == real


def test_link_ignores_a_peer_that_is_only_described(project: Project):
    stage_package(project, "dep")
    project.write(
        {
            "package.json": {
                "name": "greeter",
                "peerDependenciesMeta": {"dep": {"optional": False}},
            }
        }
    )

    result = project.run("link")

    # Only an optional peer may be named in peerDependenciesMeta alone.
    assert result.returncode == 0, result.stderr
    assert not (project.build / "node_modules").exists()


def test_link_keeps_what_the_source_ships(project: Project):
    stage_package(project, "dep")
    project.write(
        {
            "package.json": {"name": "greeter", "dependencies": {"dep": "*"}},
            "node_modules/dep/own.js": "",
        }
    )

    project.run("link")

    assert not (project.build / "node_modules/dep").is_symlink()
    assert (project.build / "node_modules/dep/own.js").is_file()


def test_link_is_repeatable(project: Project):
    dep = stage_package(project, "dep")
    project.write({"package.json": {"name": "greeter", "dependencies": {"dep": "*"}}})

    assert project.run("link").returncode == 0
    result = project.run("link")

    assert result.returncode == 0, result.stderr
    assert (project.build / "node_modules/dep").readlink() == dep


@pytest.mark.parametrize("name", ["../escape", "a/b/c", ".bin", "a b"])
def test_link_skips_an_invalid_dependency_name(project: Project, name: str):
    project.write({"package.json": {"name": "greeter", "dependencies": {name: "*"}}})

    result = project.run("link")

    assert result.returncode == 0, result.stderr
    assert "unsupported name" in result.stderr
    assert list_files(project.build) == ["package.json"]


def test_link_member_of_a_workspace(project: Project):
    hoisted = stage_npm_package(project, "hoisted")
    nested = stage_npm_package(project, "nested", under="packages/greeter")
    root_tool = stage_npm_package(project, "root-tool")
    project.write(
        {
            "package.json": {
                "name": "root",
                "workspaces": ["packages/*"],
                "devDependencies": {"root-tool": "*"},
            },
            "packages/greeter/package.json": {
                "name": "greeter",
                "devDependencies": {"hoisted": "*", "nested": "*"},
            },
        }
    )

    result = project.run("link", subdir="packages/greeter")

    assert result.returncode == 0, result.stderr
    member = project.build / "packages/greeter/node_modules"
    assert (member / "hoisted").readlink() == hoisted
    assert (member / "nested").readlink() == nested
    # The tools of the root are where the scripts of a member find them.
    assert (project.build / "node_modules/root-tool").readlink() == root_tool
    assert "linked ../../node_modules/root-tool" in result.stderr


def test_link_does_not_read_above_the_source(tmp_path: Path):
    write_tree(
        tmp_path, {"package.json": {"name": "above", "dependencies": {"dep": "*"}}}
    )
    project = Project(tmp_path)
    stage_package(project, "dep")
    project.write({"package.json": {"name": "greeter"}})

    result = project.run("link")

    assert result.returncode == 0, result.stderr
    assert not (tmp_path / "node_modules").exists()


# -- The launchers of the commands of dependencies, and the build ----------------


def test_link_writes_launchers_that_run_as_the_main_module(project: Project):
    tool = stage_npm_package(
        project, "tool", bin={"tool-cjs": "cli.js", "tool-esm": "cli.mjs"}
    )
    write_tree(
        tool,
        {
            # Not executable, and its shebang names an `env` that a sliced build
            # root does not have.
            "cli.js": (
                "#!/usr/bin/env node\n"
                "console.log(require.main === module, process.argv.slice(2).join());\n"
            ),
            "cli.mjs": (
                "#!/usr/bin/env node\n"
                'import { pathToFileURL } from "node:url";\n'
                "const main = import.meta.url === pathToFileURL(process.argv[1]).href;\n"
                "console.log(main, process.argv.slice(2).join());\n"
            ),
        },
    )
    project.write(
        {"package.json": {"name": "greeter", "devDependencies": {"tool": "*"}}}
    )

    assert project.run("link").returncode == 0

    for command in ("tool-cjs", "tool-esm"):
        launcher = project.build / "node_modules/.bin" / command
        assert launcher.stat().st_mode & 0o777 == 0o755
        result = subprocess.run(
            [str(launcher), "a", "b c"], capture_output=True, text=True, check=False
        )
        assert result.returncode == 0, result.stderr
        assert result.stdout == "true a,b c\n"


def test_link_writes_launchers_for_scripts_that_need_a_shell(tmp_path: Path):
    # Characters that a shell interprets, in every path the launchers hold.
    root = tmp_path / 'a "b" $HOME `id` \\c'
    root.mkdir()
    project = Project(root)
    tool = stage_npm_package(
        project, "tool", bin={"tool-node": "cli.js", "tool-sh": "cli.sh"}
    )
    write_tree(
        tool,
        {
            "cli.js": (
                "#!/usr/bin/env -S node --no-warnings --stack-size=2000\n"
                "console.log(require.main === module, process.execArgv.join(), "
                "process.argv.slice(2).join());\n"
            ),
            "cli.sh": '#!/bin/sh\nprintf "%s %s %s\\n" "$0" "$#" "$2"\nexit 3\n',
        },
    )
    project.write(
        {"package.json": {"name": "greeter", "devDependencies": {"tool": "*"}}}
    )

    assert project.run("link").returncode == 0

    launchers = project.build / "node_modules/.bin"
    result = subprocess.run(
        [str(launchers / "tool-node"), "a", "b c"],
        capture_output=True,
        text=True,
        check=False,
    )
    assert result.returncode == 0, result.stderr
    assert result.stdout == "true --no-warnings,--stack-size=2000 a,b c\n"

    result = subprocess.run(
        [str(launchers / "tool-sh"), "a", "b c"],
        capture_output=True,
        text=True,
        check=False,
    )
    assert result.stdout == f"{tool.resolve()}/cli.sh 2 b c\n"
    # The status of the command is that of its script.
    assert result.returncode == 3


def test_link_skips_the_launcher_of_a_command_it_cannot_run(project: Project):
    tool = stage_npm_package(
        project,
        "tool",
        bin={"tool-native": "native", "tool-env": "env.js", "tool": "cli.js"},
    )
    write_tree(
        tool,
        {
            "native": b"\x7fELF\x02\x01\x01\x00\x00\x00",
            "env.js": "#!/usr/bin/env -i node\n",
            "cli.js": "",
        },
    )
    project.write(
        {"package.json": {"name": "greeter", "devDependencies": {"tool": "*"}}}
    )

    result = project.run("link")

    # The build may not need these commands: it fails by itself if it does.
    assert result.returncode == 0, result.stderr
    assert (
        "no launcher for the command 'tool-native' of tool: it is not a script\n"
    ) in result.stderr
    assert (
        "no launcher for the command 'tool-env' of tool: "
        "its first line is not supported: #!/usr/bin/env -i node\n"
    ) in result.stderr
    assert list_files(project.build / "node_modules/.bin") == ["tool"]


def test_build_runs_the_build_script_with_the_commands_of_dependencies(
    project: Project,
):
    tool = stage_npm_package(project, "tool", bin="cli.js")
    write_tree(
        tool,
        {
            "cli.js": (
                'require("node:fs").writeFileSync(process.argv[2], '
                "[process.env.npm_lifecycle_event, process.env.npm_package_name].join());\n"
            )
        },
    )
    project.write(
        {
            "package.json": {
                "name": "greeter",
                "main": "dist/index.js",
                "devDependencies": {"tool": "*"},
                "scripts": {
                    "prebuild": "echo pre > order.txt",
                    "build": "tool dist/index.js && echo build >> order.txt",
                    "postbuild": "echo post >> order.txt",
                },
                "files": ["dist"],
            },
            "dist/": None,
        }
    )

    result = project.run("link", "build", "install")

    assert result.returncode == 0, result.stderr
    assert "running the build script: tool dist/index.js" in result.stderr
    assert (project.build / "order.txt").read_text() == "pre\nbuild\npost\n"
    assert (project.nodejs / "greeter/dist/index.js").read_text() == "build,greeter"


def test_build_without_a_build_script(project: Project):
    project.write({"package.json": {"name": "greeter", "scripts": {"test": "false"}}})

    result = project.run("build")

    assert result.returncode == 0, result.stderr
    assert "package.json has no build script: nothing to build" in result.stderr


def test_build_script_failure_stops_the_build(project: Project):
    project.write(
        {
            "package.json": {"name": "greeter", "scripts": {"build": "exit 3"}},
            "index.js": "",
        }
    )

    result = project.run("build", "install")

    assert result.returncode == 1
    assert "the build script failed (exit code 3)" in result.stderr
    assert "js-build-commands" in result.stderr
    assert not project.install.exists()


# -- The script as the plugin runs it -------------------------------------------


def run_build_commands(
    project: Project, tmp_path: Path, **properties: Any
) -> subprocess.CompletedProcess[str]:
    """Run the commands as Craft Parts does: in a Bash script, Node reading stdin."""
    part_info = PartInfo(
        project_info=ProjectInfo(application_name="test", cache_dir=tmp_path),
        part=Part("my-part", {}),
    )
    options = js_plugin.JsPlugin.properties_class.unmarshal(
        {"source": ".", **properties}
    )
    plugin = js_plugin.JsPlugin(properties=options, part_info=part_info)
    script = project.build / "build.sh"
    script.write_text(
        "set -euo pipefail\n" + "\n".join(plugin.get_build_commands()) + "\n"
    )
    return subprocess.run(
        ["bash", str(script)],
        cwd=project.build,
        env={
            **os.environ,
            "CRAFT_PART_BUILD": str(project.build),
            "CRAFT_PART_INSTALL": str(project.install),
            "CRAFT_PROJECT_NAME": "js-my-bin",
        },
        capture_output=True,
        text=True,
        check=False,
    )


@pytest.mark.skipif(shutil.which("bash") is None, reason="requires bash")
def test_build_commands_of_the_plugin(project: Project, tmp_path: Path):
    project.write(
        {
            "package.json": {
                "name": "greeter",
                "main": "index.js",
                "exports": {".": "./index.js", "./other": "./it's missing.js"},
            }
        }
    )

    result = run_build_commands(
        project,
        tmp_path,
        **{
            "js-build-commands": ["echo 'module.exports = 1;' > index.js"],
            "js-ignore-entry-points": ["./it's missing.js"],
        },
    )

    assert result.returncode == 0, result.stderr
    assert (
        "ignoring the missing entry point exports: ./it's missing.js" in result.stderr
    )
    assert (project.nodejs / "greeter/index.js").read_text() == "module.exports = 1;\n"


@pytest.mark.skipif(shutil.which("bash") is None, reason="requires bash")
def test_build_commands_stop_on_a_node_that_is_too_old(
    project: Project, tmp_path: Path, monkeypatch: pytest.MonkeyPatch
):
    # No Node has this version, so the one that runs the test is too old.
    monkeypatch.setattr(js_plugin, "_MINIMUM_NODE_VERSION", (1000, 0))
    project.write({"package.json": {"name": "greeter"}, "index.js": ""})
    node_version = subprocess.run(
        ["node", "--version"], capture_output=True, text=True, check=True
    ).stdout.strip()

    result = run_build_commands(
        project, tmp_path, **{"js-build-commands": ["echo built > built.txt"]}
    )

    assert result.returncode == 1
    assert result.stderr.startswith(
        "js plugin: Node.js 1000.0 or later is required, "
        f"and the build environment has {node_version}. "
    )
    # Neither the commands of the recipe nor the build script ran.
    assert not (project.build / "built.txt").exists()
    assert not project.install.exists()
