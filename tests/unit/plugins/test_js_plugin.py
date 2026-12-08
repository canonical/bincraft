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

"""Tests of the JS plugin.

The Node script that its build commands run is tested in test_js_build_script.py.
"""

import json
import re
from pathlib import Path
from typing import Any

import pydantic
import pytest
from bincraft import models
from bincraft.plugins import SliceContext, js_plugin
from bincraft.plugins.js_plugin import JsPlugin
from craft_application import errors
from craft_parts import Part, PartInfo, ProjectInfo

_NODE = {
    "nodejs_bins": {"arch": ["amd64", "arm64", "armhf", "ppc64el", "riscv64", "s390x"]}
}

_NODE_COMMAND = (
    "#!/usr/bin/node\n"
    'process.argv[1] = "/usr/share/nodejs/greeter/cli.js";\n'
    'require("node:module").runMain();\n'
)


def make_plugin(tmp_path: Path, **properties: Any) -> JsPlugin:
    part_info = PartInfo(
        project_info=ProjectInfo(application_name="test", cache_dir=tmp_path),
        part=Part("my-part", {}),
    )
    options = JsPlugin.properties_class.unmarshal({"source": ".", **properties})
    return JsPlugin(properties=options, part_info=part_info)


# -- The build ------------------------------------------------------------------


def test_get_build_commands(tmp_path: Path):
    commands = make_plugin(tmp_path).get_build_commands()

    # After the check of Node, one command, so that a failure of any step stops
    # the build.
    assert len(commands) == 2
    first, *script, last = commands[1].split("\n")
    assert first == "node - link build install <<'BINCRAFT_JS_PLUGIN_EOF'"
    assert "\n".join(script) == js_plugin.BUILD_SCRIPT
    assert last == "BINCRAFT_JS_PLUGIN_EOF"


def test_get_build_commands_with_build_commands(tmp_path: Path):
    plugin = make_plugin(tmp_path, **{"js-build-commands": ["make deps", "make"]})

    commands = plugin.get_build_commands()

    # They replace the linking of dependencies and the build script.
    assert commands[1:3] == ["make deps", "make"]
    assert len(commands) == 4
    assert commands[3].startswith("node - install <<'BINCRAFT_JS_PLUGIN_EOF'\n")


def test_get_build_commands_with_no_build_commands(tmp_path: Path):
    commands = make_plugin(tmp_path, **{"js-build-commands": []}).get_build_commands()

    # An empty list is a build that does nothing, not the default build.
    assert len(commands) == 2
    assert commands[1].startswith("node - install <<'BINCRAFT_JS_PLUGIN_EOF'\n")


@pytest.mark.parametrize("properties", [{}, {"js-build-commands": ["make"]}])
def test_get_build_commands_check_node_first(
    tmp_path: Path, properties: dict[str, Any]
):
    check = make_plugin(tmp_path, **properties).get_build_commands()[0]

    # The build script uses syntax that an old Node cannot parse, and the
    # commands of the recipe may need Node too: the check runs before both.
    first, *script, last = check.split("\n")
    # Only this line is in the trace of a build, and not the message.
    assert first == "node - <<'BINCRAFT_JS_PLUGIN_EOF'"
    assert script[0] == 'var version = process.versions.node.split(".").map(Number);'
    assert script[1] == (
        "if (version[0] < 18 || (version[0] === 18 && version[1] < 3)) {"
    )
    assert "js plugin: Node.js 18.3 or later is required" in script[2]
    assert "BINCRAFT_JS_PLUGIN_EOF" not in script
    assert last == "BINCRAFT_JS_PLUGIN_EOF"


def test_get_build_commands_with_ignored_entry_points(tmp_path: Path):
    plugin = make_plugin(
        tmp_path, **{"js-ignore-entry-points": ["./dist/a.cjs", "./it's $HOME.js"]}
    )

    command = plugin.get_build_commands()[1]

    assert command.startswith(
        "node - link build --ignore-entry-point=./dist/a.cjs "
        "'--ignore-entry-point=./it'\"'\"'s $HOME.js' install "
        "<<'BINCRAFT_JS_PLUGIN_EOF'\n"
    )


def test_build_script_fits_in_its_heredoc():
    lines = js_plugin.BUILD_SCRIPT.splitlines()

    # The line that would end the heredoc early.
    assert "BINCRAFT_JS_PLUGIN_EOF" not in lines
    assert lines


def test_every_interpreter_of_a_command_has_its_slices():
    declaration = re.search(
        r"^const COMMAND_INTERPRETERS = \{(.+)\};$", js_plugin.BUILD_SCRIPT, re.M
    )
    assert declaration is not None

    # The build script only writes a command for an interpreter of its table,
    # and the plugin must name the slices of each one.
    assert set(re.findall(r'"([^"]+)"', declaration[1])) == set(
        js_plugin._INTERPRETER_ESSENTIALS
    )


def test_get_build_environment(tmp_path: Path):
    # No registry can be reached by an npm that a build script may run.
    assert make_plugin(tmp_path).get_build_environment() == {
        "npm_config_registry": "https://localhost:1"
    }


def test_no_hardcoded_tooling(tmp_path: Path):
    plugin = make_plugin(tmp_path)

    assert plugin.get_build_snaps() == set()
    assert plugin.get_build_packages() == set()


def test_unknown_property_fails():
    with pytest.raises(pydantic.ValidationError):
        JsPlugin.properties_class.unmarshal({"source": ".", "js-node-version": "22"})


# -- The slices -----------------------------------------------------------------


class Bin:
    """The primed files of a bin."""

    def __init__(self, prime_dir: Path, name: str = "js-greeter") -> None:
        self.context = SliceContext(project_name=name, prime_dir=prime_dir)
        self.files: set[Path] = set()

    def add(self, path: str, content: str = "") -> None:
        """Add a primed file."""
        file = self.context.prime_dir / path
        file.parent.mkdir(parents=True, exist_ok=True)
        file.write_text(content)
        self.files.add(Path(path))

    def add_package(self, name: str, *files: str, **manifest: Any) -> None:
        """Add an installed npm package."""
        directory = f"usr/share/nodejs/{name}"
        self.add(f"{directory}/package.json", json.dumps({"name": name, **manifest}))
        for file in files:
            self.add(f"{directory}/{file}")

    def get_slices(
        self, *, is_multi_part: bool = False, files: set[Path] | None = None
    ) -> dict[str, Any]:
        """Get the slices of the bin, as plain data."""
        slices = JsPlugin.get_slices(
            self.files if files is None else files,
            "my-part",
            is_multi_part=is_multi_part,
            context=self.context,
        )
        assert all(isinstance(slice_, models.Slice) for slice_ in slices.values())
        return {name: slice_.marshal() for name, slice_ in slices.items()}


@pytest.fixture
def bin_(tmp_path: Path) -> Bin:
    return Bin(tmp_path / "prime")


def test_get_slices_library(bin_: Bin):
    bin_.add_package("greeter", "index.js", "esm.mjs", "lib/a.js", "lib/sub/b.js")
    bin_.add("usr/share/doc/js-greeter/LICENSE")
    bin_.add("usr/share/doc/js-greeter/README.md")

    assert bin_.get_slices() == {
        "libs": {
            # A directory at the top of the package is listed once. The package
            # itself is not: '<package>/**' would conflict with the symlinks
            # that another version of the slice may declare under it.
            "contents": {
                "/usr/share/nodejs/greeter/esm.mjs": None,
                "/usr/share/nodejs/greeter/index.js": None,
                "/usr/share/nodejs/greeter/lib/**": None,
                "/usr/share/nodejs/greeter/package.json": None,
            }
        },
        # The README is in the bin, and in no slice.
        "copyright": {"contents": {"/usr/share/doc/js-greeter/LICENSE": None}},
    }


def test_get_slices_order(bin_: Bin):
    bin_.add_package("greeter", "cli.js", bin="cli.js")
    bin_.add("usr/bin/greeter", _NODE_COMMAND)
    bin_.add("usr/share/doc/js-greeter/LICENSE")

    assert list(bin_.get_slices()) == ["libs", "scripts", "copyright"]


def test_get_slices_command(bin_: Bin):
    bin_.add_package("greeter", "cli.js", bin={"greet": "cli.js", "greet2": "./cli.js"})
    bin_.add("usr/bin/greet", _NODE_COMMAND)
    bin_.add("usr/bin/greet2", _NODE_COMMAND)

    slices = bin_.get_slices()

    # A library does not need Node: only its commands do.
    assert "essential" not in slices["libs"]
    assert slices["scripts"] == {
        "essential": {"bin-js-greeter_libs": None, **_NODE},
        "contents": {"/usr/bin/greet": None, "/usr/bin/greet2": None},
    }


def test_get_slices_command_named_after_a_scoped_package(bin_: Bin):
    bin_.add_package("@scope/greeter", "cli.js", bin="cli.js")
    bin_.add("usr/bin/greeter", _NODE_COMMAND)

    assert bin_.get_slices()["scripts"]["contents"] == {"/usr/bin/greeter": None}


_SHELL = {"base-files_bin": None, "dash_bins": None}


@pytest.mark.parametrize(
    ("command", "essential"),
    [
        pytest.param(
            'exec /usr/bin/node --no-warnings "/usr/share/nodejs/greeter/cli.js" "$@"',
            {**_SHELL, **_NODE},
            id="node-with-options",
        ),
        pytest.param(
            'exec /bin/sh "/usr/share/nodejs/greeter/cli.js" "$@"',
            # The shell of the command is the interpreter of its target too.
            _SHELL,
            id="sh",
        ),
        pytest.param(
            'exec /bin/bash -e "/usr/share/nodejs/greeter/cli.js" "$@"',
            {**_SHELL, "bash_bins": None},
            id="bash",
        ),
    ],
)
def test_get_slices_shell_command(bin_: Bin, command: str, essential: dict[str, Any]):
    bin_.add_package("greeter", "cli.js", bin="cli.js")
    bin_.add("usr/bin/greeter", f"#!/bin/sh\n{command}\n")

    assert bin_.get_slices()["scripts"]["essential"] == {
        "bin-js-greeter_libs": None,
        **essential,
    }


def test_get_slices_commands_of_both_forms(bin_: Bin):
    bin_.add_package("greeter", "cli.js", bin={"greet": "cli.js", "greet-sh": "cli.js"})
    bin_.add("usr/bin/greet", _NODE_COMMAND)
    bin_.add("usr/bin/greet-sh", '#!/bin/sh\nexec /bin/bash "/cli.js" "$@"\n')

    # One slice holds the commands, so it needs what any of them needs.
    assert bin_.get_slices()["scripts"]["essential"] == {
        "bin-js-greeter_libs": None,
        **_SHELL,
        "bash_bins": None,
        **_NODE,
    }


@pytest.mark.parametrize(
    "command",
    [
        pytest.param("", id="empty"),
        pytest.param("#!/bin/sh\n", id="shell-script-without-a-command"),
        pytest.param("#!/bin/sh\nexec\n", id="exec-of-nothing"),
        pytest.param('#!/bin/sh\nnode "/cli.js" "$@"\n', id="not-an-exec"),
        pytest.param(
            '#!/bin/sh\nexec python3 "/cli.py" "$@"\n', id="unknown-interpreter"
        ),
        pytest.param(
            '#!/bin/sh\nexec node "/cli.js" "$@"\n', id="interpreter-without-a-path"
        ),
        pytest.param('#!/bin/bash\nexec /bin/sh "/cli.js" "$@"\n', id="other-shell"),
        pytest.param("#!/usr/bin/env node\n", id="script-of-upstream"),
        pytest.param("\x7fELF\x02\x01\x01\x00", id="native-executable"),
    ],
)
def test_get_slices_fails_on_a_command_of_an_unknown_form(bin_: Bin, command: str):
    bin_.add_package("greeter", "cli.js", bin={"greet": "cli.js"})
    bin_.add("usr/bin/greet", command)

    # What it needs to run cannot be told, and a guess would not show until
    # the command fails in a root that lacks its interpreter.
    with pytest.raises(errors.CraftError) as raised:
        bin_.get_slices()

    assert str(raised.value) == "Cannot tell what the command 'greet' needs to run."
    assert raised.value.details is not None
    assert raised.value.details.startswith(
        "/usr/bin/greet does not match either form of command that the js plugin"
    )


def test_get_slices_ignores_a_command_that_is_not_primed(bin_: Bin):
    bin_.add_package("greeter", "cli.js", bin={"greet": "cli.js"})
    # A file of /usr/bin that is not a command of the package.
    bin_.add("usr/bin/other", _NODE_COMMAND)

    assert list(bin_.get_slices()) == ["libs"]


def test_get_slices_dependencies(bin_: Bin):
    bin_.add_package(
        "greeter",
        "index.js",
        dependencies={"dep": "^1.0.0", "@scope/my_dep": "*", "@types/node": "*"},
        devDependencies={"dev": "*"},
        peerDependencies={"peer": "*", "optional-peer": "*"},
        peerDependenciesMeta={
            "optional-peer": {"optional": True},
            "undeclared-optional-peer": {"optional": True},
            "peer": {"optional": False},
        },
        optionalDependencies={"optional": "*"},
    )

    libs = bin_.get_slices()["libs"]

    # Every dependency that can be present at run time has a symlink, so that
    # an optional one works once it is installed.
    package = "/usr/share/nodejs/greeter"
    assert libs["contents"] == {
        f"{package}/index.js": None,
        f"{package}/package.json": None,
        f"{package}/node_modules/dep": {"symlink": "../../dep"},
        f"{package}/node_modules/@scope/my_dep": {"symlink": "../../../@scope/my_dep"},
        f"{package}/node_modules/@types/node": {"symlink": "../../../@types/node"},
        f"{package}/node_modules/peer": {"symlink": "../../peer"},
        f"{package}/node_modules/optional-peer": {"symlink": "../../optional-peer"},
        f"{package}/node_modules/undeclared-optional-peer": {
            "symlink": "../../undeclared-optional-peer"
        },
        f"{package}/node_modules/optional": {"symlink": "../../optional"},
    }
    # Only a required one is pulled in. The slices are guessed from the names.
    assert libs["essential"] == {
        "bin-js-dep_libs": None,
        "bin-js-scope-my-dep_libs": None,
        "bin-ts-types-node_types": None,
        "bin-js-peer_libs": None,
    }


def test_get_slices_dependency_of_a_scoped_package(bin_: Bin):
    bin_.add_package(
        "@scope/greeter", "index.js", dependencies={"dep": "*", "@a/b": "*"}
    )

    contents = bin_.get_slices()["libs"]["contents"]

    package = "/usr/share/nodejs/@scope/greeter"
    assert contents[f"{package}/node_modules/dep"] == {"symlink": "../../../dep"}
    assert contents[f"{package}/node_modules/@a/b"] == {"symlink": "../../../../@a/b"}


def test_get_slices_optional_dependency_overrides_a_regular_one(bin_: Bin):
    # As in npm, a package in both lists is optional.
    bin_.add_package(
        "greeter", dependencies={"dep": "*"}, optionalDependencies={"dep": "*"}
    )

    libs = bin_.get_slices()["libs"]

    assert "/usr/share/nodejs/greeter/node_modules/dep" in libs["contents"]
    assert "essential" not in libs


def test_get_slices_dependency_alias(bin_: Bin):
    bin_.add_package(
        "greeter",
        dependencies={"alias": "npm:real-pkg@^1.0.0", "scoped": "npm:@scope/real@1"},
    )

    libs = bin_.get_slices()["libs"]

    # The link has the name the package uses, and points at the real package.
    assert libs["contents"]["/usr/share/nodejs/greeter/node_modules/alias"] == {
        "symlink": "../../real-pkg"
    }
    assert libs["contents"]["/usr/share/nodejs/greeter/node_modules/scoped"] == {
        "symlink": "../../@scope/real"
    }
    assert libs["essential"] == {
        "bin-js-real-pkg_libs": None,
        "bin-js-scope-real_libs": None,
    }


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
def test_get_slices_dependency_declared_twice(bin_: Bin, dependencies: dict[str, Any]):
    bin_.add_package("greeter", **dependencies)

    libs = bin_.get_slices()["libs"]

    # The same declaration wins as in the build, which makes this link.
    assert libs["contents"]["/usr/share/nodejs/greeter/node_modules/dep"] == {
        "symlink": "../../real-pkg"
    }


def test_get_slices_ignores_a_dependency_on_itself(bin_: Bin):
    bin_.add_package("greeter", peerDependencies={"greeter": "*"})

    libs = bin_.get_slices()["libs"]

    assert libs == {"contents": {"/usr/share/nodejs/greeter/package.json": None}}


@pytest.mark.parametrize(
    "dependency",
    [
        pytest.param({"../../escape": "*"}, id="name-outside-the-package"),
        pytest.param({"a/b/c": "*"}, id="name-with-directories"),
        pytest.param({".bin": "*"}, id="name-of-a-hidden-file"),
        pytest.param({"a b": "*"}, id="name-with-a-space"),
        pytest.param({"dep\n": "*"}, id="name-with-a-newline"),
        pytest.param({"alias": "npm:../../outside@1"}, id="target-outside-nodejs"),
        pytest.param({"alias": "npm:@1"}, id="target-without-a-name"),
    ],
)
def test_get_slices_skips_a_dependency_that_the_build_does_not_link(
    bin_: Bin, dependency: dict[str, str]
):
    bin_.add_package("greeter", dependencies={**dependency, "dep": "*"})

    libs = bin_.get_slices()["libs"]

    # The name of a dependency and the target of an alias end up in a path, so
    # one that is not a package name gets no link and no essential.
    assert libs == {
        "essential": {"bin-js-dep_libs": None},
        "contents": {
            "/usr/share/nodejs/greeter/package.json": None,
            "/usr/share/nodejs/greeter/node_modules/dep": {"symlink": "../../dep"},
        },
    }


def test_dependency_names_are_the_ones_the_build_script_accepts():
    declaration = re.search(r"^const NAME_RE = /(.+)/;$", js_plugin.BUILD_SCRIPT, re.M)
    assert declaration is not None

    # The slices must not declare a link that the build script refuses to make.
    assert js_plugin._NAME_RE.pattern == declaration[1]


def test_get_slices_ignores_malformed_dependencies(bin_: Bin):
    bin_.add_package(
        "greeter",
        dependencies=["dep"],
        peerDependencies={"peer": 1},
        peerDependenciesMeta={"peer": "optional"},
        optionalDependencies=None,
        bin=3,
    )

    assert bin_.get_slices() == {
        "libs": {"contents": {"/usr/share/nodejs/greeter/package.json": None}}
    }


def test_get_slices_types_package(bin_: Bin):
    bin_ = Bin(bin_.context.prime_dir, name="ts-types-node")
    bin_.add_package("@types/node", "index.d.ts", dependencies={"undici-types": "*"})
    bin_.add("usr/share/doc/ts-types-node/LICENSE")

    assert bin_.get_slices() == {
        "types": {
            "essential": {"bin-js-undici-types_libs": None},
            "contents": {
                "/usr/share/nodejs/@types/node/index.d.ts": None,
                "/usr/share/nodejs/@types/node/node_modules/undici-types": {
                    "symlink": "../../../undici-types"
                },
                "/usr/share/nodejs/@types/node/package.json": None,
            },
        },
        "copyright": {"contents": {"/usr/share/doc/ts-types-node/LICENSE": None}},
    }


def test_get_slices_several_packages(bin_: Bin):
    bin_.add_package(
        "greeter", "cli.js", bin="cli.js", dependencies={"@scope/core": "*"}
    )
    bin_.add_package("@scope/core", "index.js", dependencies={"@types/core": "*"})
    bin_.add_package("@types/core", "index.d.ts")
    bin_.add("usr/bin/greeter", _NODE_COMMAND)
    bin_.add("usr/share/doc/js-greeter/LICENSE")
    bin_.add("usr/share/doc/js-greeter/NOTICE.md")

    slices = bin_.get_slices()

    # The slices are named after the packages, in the order of their names.
    assert list(slices) == [
        "scope-core-libs",
        "types-core-types",
        "greeter-libs",
        "greeter-scripts",
        "copyright",
    ]
    # A package of the same bin is not guessed: its slice is known.
    assert slices["greeter-libs"]["essential"] == {
        "bin-js-greeter_scope-core-libs": None
    }
    assert slices["scope-core-libs"]["essential"] == {
        "bin-js-greeter_types-core-types": None
    }
    assert slices["greeter-scripts"]["essential"] == {
        "bin-js-greeter_greeter-libs": None,
        **_NODE,
    }
    assert slices["copyright"]["contents"] == {
        "/usr/share/doc/js-greeter/LICENSE": None,
        "/usr/share/doc/js-greeter/NOTICE.md": None,
    }


def test_get_slices_part_of_a_multi_part_bin(bin_: Bin):
    bin_.add_package("greeter", "index.js", dependencies={"core": "*"})
    own_files = set(bin_.files)
    # A package that another part of the bin installs.
    bin_.add_package("core", "index.js")

    slices = bin_.get_slices(is_multi_part=True, files=own_files)

    # The name of a slice does not depend on the name of the part.
    assert list(slices) == ["greeter-libs"]
    assert slices["greeter-libs"]["essential"] == {"bin-js-greeter_core-libs": None}


@pytest.mark.parametrize(
    ("first", "second"),
    [
        ("foo.bar", "foobar"),
        ("foo-bar", "foo_bar"),
        ("@scope/pkg", "scope-pkg"),
    ],
)
def test_get_slices_fails_on_packages_with_the_same_slice_names(
    bin_: Bin, first: str, second: str
):
    bin_.add_package(first, "index.js")
    bin_.add_package(second, "index.js")

    # The slices of one package would replace those of the other.
    with pytest.raises(errors.CraftError) as raised:
        bin_.get_slices()

    assert str(raised.value) == (
        f"Cannot generate the slices of the npm packages {first!r} and {second!r}."
    )
    assert raised.value.details is not None
    assert js_plugin.sanitise_name(first) in raised.value.details


def test_get_slices_fails_on_a_package_of_another_part_with_the_same_slice_names(
    bin_: Bin,
):
    bin_.add_package("foo_bar", "index.js")
    own_files = set(bin_.files)
    # A package that another part of the bin installs.
    bin_.add_package("foo-bar", "index.js")

    # The slices of the two parts would be merged into one.
    with pytest.raises(errors.CraftError) as raised:
        bin_.get_slices(is_multi_part=True, files=own_files)

    assert str(raised.value) == (
        "Cannot generate the slices of the npm packages 'foo_bar' and 'foo-bar'."
    )


def test_get_slices_uses_the_prefix_of_the_context(bin_: Bin):
    bin_.context = SliceContext(
        project_name="js-greeter", prime_dir=bin_.context.prime_dir, prefix="store-"
    )
    bin_.add_package("greeter", "cli.js", bin="cli.js", dependencies={"dep": "*"})
    bin_.add("usr/bin/greeter", _NODE_COMMAND)

    slices = bin_.get_slices()

    assert slices["libs"]["essential"] == {"store-js-dep_libs": None}
    assert "store-js-greeter_libs" in slices["scripts"]["essential"]


def test_get_slices_ignores_the_package_json_files_inside_a_package(bin_: Bin):
    bin_.add_package("greeter", "index.js", "dist/cjs/package.json", "sub/package.json")
    bin_.add_package("@scope/greeter", "index.js", "esm/package.json")
    # Not a package: a scope holds packages, it is not one.
    bin_.add("usr/share/nodejs/@scope/package.json", "{}")

    slices = bin_.get_slices()

    assert list(slices) == ["scope-greeter-libs", "greeter-libs"]
    assert slices["greeter-libs"]["contents"] == {
        "/usr/share/nodejs/greeter/dist/**": None,
        "/usr/share/nodejs/greeter/index.js": None,
        "/usr/share/nodejs/greeter/package.json": None,
        "/usr/share/nodejs/greeter/sub/**": None,
    }


def test_get_slices_without_a_package(bin_: Bin):
    bin_.add("usr/bin/tool")
    bin_.add("usr/share/doc/js-greeter/README.md")
    # The legal files of another bin's directory are not this bin's.
    bin_.add("usr/share/doc/other/LICENSE")

    assert bin_.get_slices() == {}


@pytest.mark.parametrize("content", ["{", "[]", '"greeter"'])
def test_get_slices_with_a_bad_package_json(bin_: Bin, content: str):
    bin_.add("usr/share/nodejs/greeter/package.json", content)

    with pytest.raises(errors.CraftError, match="slices of the npm package 'greeter'"):
        bin_.get_slices()


@pytest.mark.parametrize(
    "legal_file",
    [
        "LICENSE",
        "LICENCE",
        "license.md",
        "LICENSE-MIT.txt",
        "COPYING",
        "COPYING.LESSER",
        "NOTICE",
        "ThirdPartyNotices.txt",
    ],
)
def test_get_slices_legal_files(bin_: Bin, legal_file: str):
    bin_.add_package("greeter")
    bin_.add(f"usr/share/doc/js-greeter/{legal_file}")
    bin_.add("usr/share/doc/js-greeter/CHANGELOG.md")
    bin_.add("usr/share/doc/js-greeter/sub/LICENSE")

    assert bin_.get_slices()["copyright"] == {
        "contents": {f"/usr/share/doc/js-greeter/{legal_file}": None}
    }


@pytest.mark.parametrize(
    ("name", "expected"),
    [
        ("picocolors", "picocolors"),
        ("@babel/core", "babel-core"),
        ("@scope/my_pkg", "scope-my-pkg"),
        ("JSONStream", "jsonstream"),
        ("lodash.merge", "lodashmerge"),
        ("a--b", "a-b"),
        ("-a-", "a"),
    ],
)
def test_sanitise_name(name: str, expected: str):
    assert js_plugin.sanitise_name(name) == expected
