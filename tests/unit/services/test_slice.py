#  This file is part of bincraft.
#
#  Copyright 2026 Canonical Ltd.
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

import json
from pathlib import Path
from typing import Any, ClassVar

import craft_parts.plugins
import pytest
import yaml
from bincraft import const, models
from bincraft.plugins import BincraftPlugin, SliceContext
from bincraft.plugins.groups import get_app_plugins
from bincraft.services.slice import SliceService
from craft_cli import errors
from pytest_mock import MockerFixture


@pytest.mark.usefixtures("default_project")
@pytest.mark.parametrize(
    ("parts", "primed_files_map", "expected_dict"),
    [
        pytest.param(
            {"nil-part": {"plugin": "nil"}},
            {"nil-part": {Path("usr/bin/tool")}},
            {
                "package": "fake-project",
                "slices": {},
            },
            id="non-bincraft-plugin-ignored",
        ),
        pytest.param(
            {"go-part": {"plugin": "go", "source": "."}},
            {"go-part": set()},
            {
                "package": "fake-project",
                "slices": {},
            },
            id="ignore-bincraft-plugin-with-no-primed-files",
        ),
        pytest.param(
            {"go-part": {"plugin": "go", "source": "."}},
            {"go-part": {Path("usr/bin/tool")}},
            {
                "package": "fake-project",
                "slices": {
                    "bins": {
                        "contents": {
                            "/usr/bin/tool": None,
                        }
                    },
                },
            },
            id="single-part",
        ),
        pytest.param(
            {
                "part-a": {"plugin": "go", "source": "."},
                "part-b": {"plugin": "go", "source": "."},
            },
            {
                "part-a": {Path("usr/bin/tool-a")},
                "part-b": {Path("usr/bin/tool-b")},
            },
            {
                "package": "fake-project",
                "slices": {
                    "bins-part-a": {
                        "contents": {
                            "/usr/bin/tool-a": None,
                        }
                    },
                    "bins-part-b": {
                        "contents": {
                            "/usr/bin/tool-b": None,
                        }
                    },
                },
            },
            id="multi-part",
        ),
    ],
)
def test_generate_package_slices_file(
    mocker: MockerFixture,
    default_factory,
    tmp_path: Path,
    parts: dict[str, Any],
    primed_files_map: dict[str, set[Path]],
    expected_dict: dict[str, Any],
) -> None:
    project_service = default_factory.get("project")
    project_service.configure(platform=None, build_for=None)
    project_service.get().parts = parts

    mock_lifecycle = mocker.Mock()
    mock_lifecycle.get_primed_files.side_effect = lambda part: primed_files_map.get(
        part, set()
    )
    default_factory._services["lifecycle"] = mock_lifecycle

    slice_service: SliceService = default_factory.get("slice")
    output_path = tmp_path / "test-pkg-generated.yaml"

    slice_service.generate_package_slices_file(output_path)

    assert output_path.is_file()
    assert yaml.safe_load(output_path.read_text()) == expected_dict


class _FakePlugin(BincraftPlugin):
    """A plugin that generates the same kind of slices for every part."""

    contexts: ClassVar[list[SliceContext]] = []

    @classmethod
    def get_slices(
        cls,
        primed_files: set[Path],
        part_name: str,
        *,
        is_multi_part: bool,
        context: SliceContext,
    ) -> dict[str, models.Slice]:
        cls.contexts.append(context)
        return {
            # Listed first: the service is what puts it last.
            "copyright": models.Slice(
                contents={f"/usr/share/doc/{context.project_name}/{part_name}": None}
            ),
            f"libs-{part_name}": models.Slice(
                essential={f"dep-of-{part_name}_libs": None},
                contents={f"/{file}": None for file in primed_files},
            ),
        }


def _generate_with_slices_of_parts(
    mocker: MockerFixture,
    default_factory,
    tmp_path: Path,
    slices_of_parts: dict[str, dict[str, models.Slice]],
) -> Path:
    """Generate the package slices file of a bin whose parts give these slices."""
    mocker.patch.object(SliceService, "_get_plugins", return_value={"nil": _FakePlugin})
    mocker.patch.object(
        _FakePlugin,
        "get_slices",
        side_effect=lambda _primed_files, part_name, **_: slices_of_parts[part_name],
    )
    project_service = default_factory.get("project")
    project_service.configure(platform=None, build_for=None)
    project_service.get().parts = dict.fromkeys(slices_of_parts, {"plugin": "nil"})
    mock_lifecycle = mocker.Mock(prime_dir=tmp_path / "prime")
    # Only a part that primes something generates slices.
    mock_lifecycle.get_primed_files.return_value = {Path("usr/lib/x")}
    default_factory._services["lifecycle"] = mock_lifecycle
    output_path = tmp_path / "fake-project-generated.yaml"

    default_factory.get("slice").generate_package_slices_file(output_path)

    return output_path


@pytest.mark.usefixtures("default_project")
def test_generate_package_slices_file_merges_identical_entries_of_parts(
    mocker: MockerFixture, default_factory, tmp_path: Path
) -> None:
    libs = models.Slice(
        essential={"dep_libs": {"arch": ["amd64"]}},
        contents={"/usr/lib/x": {"symlink": "y"}, "/usr/lib/y": None},
    )

    output_path = _generate_with_slices_of_parts(
        mocker,
        default_factory,
        tmp_path,
        {
            "part-a": {"libs": libs.model_copy(deep=True)},
            "part-b": {"libs": libs.model_copy(deep=True)},
        },
    )

    assert yaml.safe_load(output_path.read_text())["slices"] == {"libs": libs.marshal()}


@pytest.mark.usefixtures("default_project")
@pytest.mark.parametrize(
    "part_names", [("part-a", "part-b"), ("part-b", "part-a")], ids="-".join
)
@pytest.mark.parametrize(
    ("slice_of_part_a", "slice_of_part_b", "expected"),
    [
        pytest.param(
            {"contents": {"/usr/lib/a": None}},
            {"essential": {"dep-b_libs": None}, "contents": {"/usr/lib/b": None}},
            {
                "essential": {"dep-b_libs": None},
                "contents": {"/usr/lib/a": None, "/usr/lib/b": None},
            },
            id="essential",
        ),
        pytest.param(
            {"essential": {"dep-a_libs": None}},
            {"essential": {"dep-b_libs": None}, "contents": {"/usr/lib/b": None}},
            {
                "essential": {"dep-a_libs": None, "dep-b_libs": None},
                "contents": {"/usr/lib/b": None},
            },
            id="contents",
        ),
    ],
)
def test_generate_package_slices_file_merges_a_map_that_one_part_lacks(
    mocker: MockerFixture,
    default_factory,
    tmp_path: Path,
    part_names: tuple[str, str],
    slice_of_part_a: dict[str, Any],
    slice_of_part_b: dict[str, Any],
    expected: dict[str, Any],
) -> None:
    slices_of_parts = {
        "part-a": {"libs": models.Slice(**slice_of_part_a)},
        "part-b": {"libs": models.Slice(**slice_of_part_b)},
    }

    output_path = _generate_with_slices_of_parts(
        mocker,
        default_factory,
        tmp_path,
        {name: slices_of_parts[name] for name in part_names},
    )

    # The file has the map that only part-b gives, whichever part comes first.
    assert yaml.safe_load(output_path.read_text())["slices"] == {"libs": expected}


@pytest.mark.usefixtures("default_project")
@pytest.mark.parametrize(
    ("slice_of_parts", "message", "details"),
    [
        pytest.param(
            {
                "part-a": {"contents": {"/usr/lib/x": None}},
                "part-b": {"contents": {"/usr/lib/x": {"symlink": "y"}}},
            },
            "Parts 'part-a' and 'part-b' conflict in the slice 'libs'.",
            "'/usr/lib/x' in 'contents' is None for 'part-a' "
            "and {'symlink': 'y'} for 'part-b'.",
            id="contents",
        ),
        pytest.param(
            {
                "part-a": {"essential": {"dep_libs": {"arch": ["amd64"]}}},
                "part-b": {"essential": {"dep_libs": None}},
            },
            "Parts 'part-a' and 'part-b' conflict in the slice 'libs'.",
            "'dep_libs' in 'essential' is {'arch': ['amd64']} for 'part-a' "
            "and None for 'part-b'.",
            id="essential",
        ),
        pytest.param(
            {
                "part-a": {"contents": {"/usr/lib/a": None}},
                "part-b": {"contents": {"/usr/lib/x": None}},
                "part-c": {"contents": {"/usr/lib/x": {"symlink": "y"}}},
            },
            "Parts 'part-b' and 'part-c' conflict in the slice 'libs'.",
            "'/usr/lib/x' in 'contents' is None for 'part-b' "
            "and {'symlink': 'y'} for 'part-c'.",
            id="not-the-first-part-of-the-slice",
        ),
    ],
)
def test_generate_package_slices_file_with_conflicting_entries_of_parts(
    mocker: MockerFixture,
    default_factory,
    tmp_path: Path,
    slice_of_parts: dict[str, dict[str, Any]],
    message: str,
    details: str,
) -> None:
    slices_of_parts = {
        part_name: {"libs": models.Slice(**part_slice)}
        for part_name, part_slice in slice_of_parts.items()
    }

    # Either part winning would make the file depend on the order of the parts.
    with pytest.raises(errors.CraftError) as raised:
        _generate_with_slices_of_parts(
            mocker, default_factory, tmp_path, slices_of_parts
        )

    assert str(raised.value) == message
    assert raised.value.details == details
    assert not (tmp_path / "fake-project-generated.yaml").exists()


@pytest.mark.usefixtures("default_project")
def test_generate_package_slices_file_with_slices_shared_by_parts(
    mocker: MockerFixture, default_factory, tmp_path: Path
) -> None:
    mocker.patch.object(_FakePlugin, "contexts", [])
    # The parts name a plugin that the project accepts, and the service is
    # given the fake one under that name.
    mocker.patch.object(SliceService, "_get_plugins", return_value={"nil": _FakePlugin})
    project_service = default_factory.get("project")
    project_service.configure(platform=None, build_for=None)
    project_service.get().parts = {
        "part-a": {"plugin": "nil"},
        "part-b": {"plugin": "nil"},
    }
    primed_files = {"part-a": {Path("usr/lib/a")}, "part-b": {Path("usr/lib/b")}}
    mock_lifecycle = mocker.Mock(prime_dir=tmp_path / "prime")
    mock_lifecycle.get_primed_files.side_effect = primed_files.__getitem__
    default_factory._services["lifecycle"] = mock_lifecycle
    output_path = tmp_path / "fake-project-generated.yaml"

    default_factory.get("slice").generate_package_slices_file(output_path)

    # Each plugin is told about the bin that its part belongs to.
    assert (
        _FakePlugin.contexts
        == [SliceContext(project_name="fake-project", prime_dir=tmp_path / "prime")] * 2
    )
    generated = yaml.safe_load(output_path.read_text())
    assert generated == {
        "package": "fake-project",
        # Every slice of the bin needs its legal files.
        "essential": {"bin-fake-project_copyright": None},
        "slices": {
            "libs-part-a": {
                "essential": {"dep-of-part-a_libs": None},
                "contents": {"/usr/lib/a": None},
            },
            "libs-part-b": {
                "essential": {"dep-of-part-b_libs": None},
                "contents": {"/usr/lib/b": None},
            },
            # The parts share the slice: each one adds to it.
            "copyright": {
                "contents": {
                    "/usr/share/doc/fake-project/part-a": None,
                    "/usr/share/doc/fake-project/part-b": None,
                }
            },
        },
    }
    assert list(generated["slices"]) == ["libs-part-a", "libs-part-b", "copyright"]


@pytest.fixture
def js_plugins():
    """Register the JS plugins, as the application does for a bin."""
    app_plugins = get_app_plugins(None, const.ProjectType.BINCRAFT)
    js_plugins = {name: app_plugins[name] for name in ("js", "js-npm-deps")}
    craft_parts.plugins.register(js_plugins)
    yield
    craft_parts.plugins.unregister(*js_plugins)


def _prime_js_package(
    prime_dir: Path, name: str, manifest: dict[str, Any], *files: str
) -> set[Path]:
    """Prime an npm package, and return its files relative to the prime directory."""
    package_dir = Path("usr/share/nodejs") / name
    primed = {package_dir / "package.json", *(Path(file) for file in files)}
    for file in primed:
        (prime_dir / file).parent.mkdir(parents=True, exist_ok=True)
        (prime_dir / file).write_text("")
    (prime_dir / package_dir / "package.json").write_text(
        json.dumps({"name": name, **manifest})
    )
    return primed


@pytest.mark.usefixtures("default_project", "js_plugins")
def test_generate_package_slices_file_js(
    mocker: MockerFixture, default_factory, tmp_path: Path
) -> None:
    prime_dir = tmp_path / "prime"
    project_service = default_factory.get("project")
    project_service.configure(platform=None, build_for=None)
    project_service.get().parts = {
        # A part that primes nothing does not make the bin a multi-part one.
        "npm-deps": {"plugin": "js-npm-deps", "source": "."},
        "greeter": {"plugin": "js", "source": "."},
    }
    primed_files = {
        "greeter": _prime_js_package(
            prime_dir,
            "greeter",
            {"bin": "cli.js", "dependencies": {"dep": "*"}},
            "usr/share/nodejs/greeter/cli.js",
            "usr/bin/greeter",
            "usr/share/doc/fake-project/LICENSE",
        )
    }
    # The command, as the plugin writes it.
    (prime_dir / "usr/bin/greeter").write_text(
        "#!/usr/bin/node\n"
        'process.argv[1] = "/usr/share/nodejs/greeter/cli.js";\n'
        'require("node:module").runMain();\n'
    )
    mock_lifecycle = mocker.Mock(prime_dir=prime_dir)
    mock_lifecycle.get_primed_files.side_effect = lambda part: primed_files.get(
        part, set()
    )
    default_factory._services["lifecycle"] = mock_lifecycle
    output_path = tmp_path / "fake-project-generated.yaml"

    default_factory.get("slice").generate_package_slices_file(output_path)

    generated = yaml.safe_load(output_path.read_text())
    assert generated == {
        "package": "fake-project",
        # Every slice needs the legal files.
        "essential": {"bin-fake-project_copyright": None},
        "slices": {
            "libs": {
                "essential": {"bin-js-dep_libs": None},
                "contents": {
                    "/usr/share/nodejs/greeter/cli.js": None,
                    "/usr/share/nodejs/greeter/node_modules/dep": {
                        "symlink": "../../dep"
                    },
                    "/usr/share/nodejs/greeter/package.json": None,
                },
            },
            "scripts": {
                "essential": {
                    "bin-fake-project_libs": None,
                    "nodejs_bins": {
                        "arch": [
                            "amd64",
                            "arm64",
                            "armhf",
                            "ppc64el",
                            "riscv64",
                            "s390x",
                        ]
                    },
                },
                "contents": {"/usr/bin/greeter": None},
            },
            "copyright": {"contents": {"/usr/share/doc/fake-project/LICENSE": None}},
        },
    }
    assert list(generated["slices"]) == ["libs", "scripts", "copyright"]
    # Bincraft knows neither the store nor the track of the bin.
    assert "store" not in generated
    assert "default-track" not in generated


@pytest.mark.usefixtures("default_project", "js_plugins")
def test_generate_package_slices_file_merges_the_copyright_of_parts(
    mocker: MockerFixture, default_factory, tmp_path: Path
) -> None:
    prime_dir = tmp_path / "prime"
    project_service = default_factory.get("project")
    project_service.configure(platform=None, build_for=None)
    project_service.get().parts = {
        "core": {"plugin": "js", "source": "."},
        "greeter": {"plugin": "js", "source": "."},
    }
    primed_files = {
        "core": _prime_js_package(
            prime_dir, "core", {}, "usr/share/doc/fake-project/LICENSE"
        ),
        "greeter": _prime_js_package(
            prime_dir,
            "greeter",
            {"dependencies": {"core": "*"}},
            "usr/share/doc/fake-project/NOTICE",
        ),
    }
    mock_lifecycle = mocker.Mock(prime_dir=prime_dir)
    mock_lifecycle.get_primed_files.side_effect = primed_files.__getitem__
    default_factory._services["lifecycle"] = mock_lifecycle
    output_path = tmp_path / "fake-project-generated.yaml"

    default_factory.get("slice").generate_package_slices_file(output_path)

    generated = yaml.safe_load(output_path.read_text())
    assert generated["essential"] == {"bin-fake-project_copyright": None}
    assert list(generated["slices"]) == ["core-libs", "greeter-libs", "copyright"]
    # A package of another part of the bin is found, not guessed.
    assert generated["slices"]["greeter-libs"]["essential"] == {
        "bin-fake-project_core-libs": None
    }
    assert generated["slices"]["copyright"] == {
        "contents": {
            "/usr/share/doc/fake-project/LICENSE": None,
            "/usr/share/doc/fake-project/NOTICE": None,
        }
    }
