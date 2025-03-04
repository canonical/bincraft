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
"""Tests for sourcecraft's init service."""

import pathlib
import subprocess
import textwrap
from typing import Any

import craft_cli
import pytest
import sourcecraft
from sourcecraft.application import APP_METADATA
from sourcecraft.services import init

DATA_DIR = pathlib.Path(__file__).parent / "data"


@pytest.fixture
def fake_packages() -> list[dict[str, Any]]:
    """Return a list of fake packages.

    These are the packages that are expected from parsing the 'fake_package_data' fixture.
    """
    return [
        {
            "Path": "github.com/BurntSushi/toml",
            "Version": "v1.4.0",
        },
        {
            "Path": "golang.org/x/mod",
            "Version": "v0.17.0",
            "Indirect": True,
        },
    ]


@pytest.fixture
def fake_parts() -> dict[str, dict[str, Any]]:
    """Returns a dict of fake parts.

    These are the parts that are expected from parsing the 'fake_packages' fixture.
    """
    return {
        "go-github-burntsushi-toml": {
            "plugin": "go-use",
            "source": "https://github.com/BurntSushi/toml.git",
            "source-tag": "v1.4.0",
        },
        "go-golang-x-mod": {
            "plugin": "go-use",
            "source": "https://go.googlesource.com/mod.git",
            "source-tag": "v0.17.0",
        },
        "test-name": {
            "after": ["go-github-burntsushi-toml", "go-golang-x-mod"],
            "build-environment": [{"GOPROXY": "off"}],
            "build-snaps": ["go"],
            "plugin": "go",
            "source": ".",
        },
    }


@pytest.fixture
def fake_parts_yaml() -> str:
    """Return a YAML string of fake parts.

    This is the expected yaml from parsing the 'fake_parts' fixture.
    """
    return textwrap.dedent(
        """\
        parts:
          go-github-burntsushi-toml:
            plugin: go-use
            source: https://github.com/BurntSushi/toml.git
            source-tag: v1.4.0
          go-golang-x-mod:
            plugin: go-use
            source: https://go.googlesource.com/mod.git
            source-tag: v0.17.0
          test-name:
            after:
            - go-github-burntsushi-toml
            - go-golang-x-mod
            build-environment:
            - GOPROXY: 'off'
            build-snaps:
            - go
            plugin: go
            source: .
        """
    )


def test_profile_docs_url(init_service, mocker, fake_parts, tmp_path, emitter):
    """Test that the URL to the init profile docs is shown."""
    go_mod = tmp_path / "go.mod"
    go_mod.write_text("module example.com/hello")
    mocker.patch("sourcecraft.services.init._get_packages")
    mocker.patch("sourcecraft.services.init._create_parts", return_value=fake_parts)

    go_template = pathlib.Path(sourcecraft.__file__).parent / "templates/go"

    init_service.initialise_project(
        project_dir=tmp_path, project_name="test-name", template_dir=go_template
    )

    base_url = APP_METADATA.versioned_docs_url
    assert base_url is not None

    expected_url = base_url + "/reference/profiles/go"
    expected_message = f"Go to {expected_url} to read more about the 'go' profile."
    emitter.assert_message(expected_message)


def test_get_context(init_service, tmp_path, mocker):
    """Test that the context is set."""
    mock_super = mocker.patch(
        "craft_application.services.InitService._get_context", return_value={}
    )

    context = init_service._get_context("test-name", project_dir=tmp_path)

    assert context["project_dir"] == tmp_path
    assert context["get_go_project_parts"] == init.get_go_project_parts
    mock_super.assert_called_once_with("test-name", project_dir=tmp_path)


def test_get_go_project_parts(tmp_path, mocker, fake_parts, fake_parts_yaml):
    """Create a yaml string from the parts dict."""
    mocker.patch("sourcecraft.services.init._get_packages")
    mocker.patch("sourcecraft.services.init._create_parts", return_value=fake_parts)

    parts_yaml = init.get_go_project_parts("test-name", tmp_path)

    assert parts_yaml == fake_parts_yaml


def test_get_packages(tmp_path, mocker, fake_packages, emitter):
    """Parse the packages reported by 'go mod edit'."""
    mocker.patch(
        "sourcecraft.services.init._run",
        side_effect=[
            "go version go1.22.2 linux/amd64",
            (DATA_DIR / "go-mod-edit-json.txt").read_text(),
        ],
    )
    (tmp_path / "go.mod").touch()

    packages = init._get_packages(tmp_path)

    assert packages == fake_packages
    emitter.assert_debug("Found 2 packages.")


def test_get_packages_empty(tmp_path, mocker, fake_packages, emitter):
    """Get no packages if the project has no dependencies."""
    mocker.patch(
        "sourcecraft.services.init._run",
        side_effect=[
            "go version go1.22.2 linux/amd64",
            (DATA_DIR / "go-mod-edit-json-empty.txt").read_text(),
        ],
    )
    (tmp_path / "go.mod").touch()

    packages = init._get_packages(tmp_path)

    assert packages == []
    emitter.assert_debug("Found 0 packages.")


@pytest.mark.parametrize(
    "error",
    [
        subprocess.CalledProcessError(100, ["test", "cmd"]),
        FileNotFoundError(),
        OSError(),
    ],
)
def test_get_packages_missing_go(tmp_path, mocker, error):
    """Error if 'go version' fails."""
    """Test that an error is raised when go is not found."""
    mocker.patch(
        "sourcecraft.services.init._run",
        side_effect=error,
    )

    with pytest.raises(craft_cli.errors.CraftError) as err:
        init._get_packages(tmp_path)

    assert (
        str(err.value)
        == "Couldn't initialize Go project because 'go' executable couldn't be found or executed."
    )
    assert err.value.resolution == "Install 'go' and try again."


def test_get_packages_missing_go_mod(tmp_path, mocker):
    """Error if go.mod isn't found."""
    mocker.patch(
        "sourcecraft.services.init._run", side_effect="go version go1.22.2 linux/amd64"
    )

    with pytest.raises(craft_cli.errors.CraftError) as err:
        init._get_packages(tmp_path)

    assert (
        str(err.value)
        == f"Could not find a 'go.mod' file in the project directory {str(tmp_path)!r}"
    )
    assert (
        err.value.resolution
        == "Change to the directory containing the Go project or use '--project-dir'"
    )


def test_get_packages_go_mod_edit_error(tmp_path, mocker):
    """Error if 'go mod edit' fails."""
    mocker.patch(
        "sourcecraft.services.init._run",
        side_effect=[
            "go version go1.22.2 linux/amd64",
            subprocess.CalledProcessError(100, ["test", "cmd"], stderr="error output"),
        ],
    )
    (tmp_path / "go.mod").touch()

    with pytest.raises(craft_cli.errors.CraftError) as err:
        init._get_packages(tmp_path)

    assert str(err.value) == "Failed to get package data for the project."
    assert err.value.details == ("'test cmd' failed with error:\nerror output")
    assert err.value.resolution == "Ensure the Go project is valid."


def test_create_parts(fake_packages, fake_parts):
    """Create a parts for a simple project."""
    parts = init._create_parts(fake_packages, "test-name")

    assert parts == fake_parts


def test_create_empty_parts():
    """Create empty parts for an empty project."""
    parts = init._create_parts([], "test-name")

    assert parts == {
        "test-name": {
            "plugin": "go",
            "source": ".",
            "build-snaps": ["go"],
            "build-environment": [{"GOPROXY": "off"}],
        }
    }


@pytest.mark.parametrize(
    "package_data",
    [
        pytest.param({"Version": "v1.2.3"}, id="no path"),
        pytest.param({"Path": "go-project"}, id="no version"),
        pytest.param({}, id="no path or version"),
    ],
)
def test_create_part_ignore_incomplete_part(
    package_data, fake_packages, fake_parts, emitter
):
    """Ignore parts that have incomplete metadata."""
    incomplete_package = {
        "Time": "2024-05-23T12:37:56Z",
        **package_data,
    }
    fake_packages.append(incomplete_package)

    parts = init._create_parts(fake_packages, "test-name")

    assert parts == fake_parts
    emitter.assert_progress(
        f"Skipping package without a URL and version: {incomplete_package}",
        permanent=True,
    )


def test_create_part_ignore_parts(fake_packages, fake_parts, emitter):
    """Ignore packages that can't be parsed."""
    fake_packages.extend(
        [
            {
                "Path": "gopkg.in/tomb.v2",
                "Version": "v2.0.0",
                "Time": "2016-12-08T15:16:19Z",
                "Dir": "/home/test/go/pkg/mod/gopkg.in/tomb.v2@v2.0.0",
                "GoMod": "/home/test/go/pkg/mod/cache/download/gopkg.in/tomb.v2/@v/v2.0.0.mod",
            },
            {
                "Path": "gopkg.in/yaml.v3",
                "Version": "v3.0.1",
                "Time": "2022-05-27T08:35:30Z",
                "Dir": "/home/test/go/pkg/mod/gopkg.in/yaml.v3@v3.0.1",
                "GoMod": "/home/test/go/pkg/mod/cache/download/gopkg.in/yaml.v3/@v/v3.0.1.mod",
            },
            {
                "Path": "go.starlark.net",
                "Version": "v0.0.0-20220328144851-d1966c6b9fcd",
                "Time": "2022-03-28T14:48:51Z",
                "Dir": "/home/test/go/pkg/mod/go.starlark.net@v0.0.0-20220328144851-d1966c6b9fcd",
                "GoMod": "/home/test/go/pkg/mod/cache/download/go.starlark.net/@v/v0.0.0-20220328144851-d1966c6b9fcd.mod",
                "GoVersion": "1.13",
            },
        ]
    )

    parts = init._create_parts(fake_packages, "test-name")

    assert parts == fake_parts
    emitter.assert_progress(
        "The following modules couldn't be parsed and were ignored:\n"
        "- gopkg.in/tomb.v2 v2.0.0\n"
        "- gopkg.in/yaml.v3 v3.0.1\n"
        "- go.starlark.net v0.0.0-20220328144851-d1966c6b9fcd\n",
        permanent=True,
    )


@pytest.mark.parametrize(
    ("version", "package_hash"),
    [
        ("v0.0.0-20190502131153-809d4375e1fb", "809d4375e1fb"),
        ("v0.21.1-0.20240508182429-e35e4ccd0d2d", "e35e4ccd0d2d"),
    ],
)
def test_create_part_with_hash(fake_packages, version, package_hash):
    """Create a part that checks out a specific hash."""
    fake_packages.append(
        {
            "Path": "github.com/blakesmith/ar",
            "Version": version,
        }
    )

    parts = init._create_parts(fake_packages, "test-name")

    assert parts["go-github-blakesmith-ar"] == {
        "plugin": "go-use",
        "source": "https://github.com/blakesmith/ar.git",
        "override-pull": (
            "# remove this override pull once this dependency has been onboarded\n"
            "craftctl default\n"
            f"git checkout {package_hash}\n"
        ),
    }


def test_create_golang_part(fake_packages):
    """Create a part from a golang.org package."""
    fake_packages.append(
        {
            "Path": "golang.org/x/net",
            "Version": "v0.33.0",
        }
    )

    parts = init._create_parts(fake_packages, "test-name")

    assert parts["go-golang-x-net"] == {
        "plugin": "go-use",
        "source": "https://go.googlesource.com/net.git",
        "source-tag": "v0.33.0",
    }
