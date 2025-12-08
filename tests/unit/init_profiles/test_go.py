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
"""Tests for the 'go' init profile."""

import pathlib
import subprocess
import textwrap
from typing import Any

import craft_cli
import pytest
import pytest_mock
import sourcecraft
import yaml
from sourcecraft.application import APP_METADATA
from sourcecraft.init_profiles.go import (
    _create_parts,
    _get_packages,
    _GoPart,
    get_go_project_parts,
    rewrite_namespace,
    rewrite_subdir,
)

DATA_DIR = pathlib.Path(__file__).parent / "go_data"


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
def fake_parts() -> list[_GoPart]:
    """Returns a list of expected parts.

    These are the parts that are expected from parsing the 'fake_packages' fixture.
    """
    return [
        _GoPart(
            origin_version="v1.4.0",
            origin_url="github.com/BurntSushi/toml",
            parsed=True,
            part_definition={
                "go-github-burntsushi-toml": {
                    "plugin": "go-use",
                    "source": "https://github.com/BurntSushi/toml",
                    "source-type": "git",
                    "source-tag": "v1.4.0",
                }
            },
        ),
        _GoPart(
            origin_version="v0.17.0",
            origin_url="golang.org/x/mod",
            parsed=True,
            part_definition={
                "go-golang-x-mod": {
                    "plugin": "go-use",
                    "source": "https://go.googlesource.com/mod",
                    "source-type": "git",
                    "source-tag": "v0.17.0",
                }
            },
        ),
        _GoPart(
            origin_version="",
            origin_url="",
            parsed=True,
            part_definition={
                "test-name": {
                    "after": ["go-github-burntsushi-toml", "go-golang-x-mod"],
                    "build-environment": [{"GOFLAGS": "-json"}, {"GOPROXY": "off"}],
                    "build-snaps": ["go"],
                    "plugin": "go",
                    "source": ".",
                }
            },
        ),
    ]


@pytest.fixture
def fake_parts_yaml() -> str:
    """Return a YAML string of fake parts.

    This is the expected yaml from parsing the 'fake_parts' fixture.
    """
    return textwrap.dedent(
        """\
        parts:
          # github.com/BurntSushi/toml
          go-github-burntsushi-toml:
            plugin: go-use
            source: https://github.com/BurntSushi/toml
            source-type: git
            source-tag: v1.4.0

          # golang.org/x/mod
          go-golang-x-mod:
            plugin: go-use
            source: https://go.googlesource.com/mod
            source-type: git
            source-tag: v0.17.0

          test-name:
            after:
            - go-github-burntsushi-toml
            - go-golang-x-mod
            build-environment:
            - GOFLAGS: -json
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
    mocker.patch("sourcecraft.init_profiles.go._get_packages")
    mocker.patch("sourcecraft.init_profiles.go._create_parts", return_value=fake_parts)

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
    assert context["get_go_project_parts"] == get_go_project_parts
    mock_super.assert_called_once_with("test-name", project_dir=tmp_path)


def test_get_go_project_parts(tmp_path, mocker, fake_parts, fake_parts_yaml):
    """Create a yaml string from the parts dict."""
    mocker.patch("sourcecraft.init_profiles.go._get_packages")
    mocker.patch("sourcecraft.init_profiles.go._create_parts", return_value=fake_parts)

    parts_yaml = get_go_project_parts("test-name", tmp_path)

    assert parts_yaml == fake_parts_yaml


def test_get_packages(tmp_path, mocker, fake_packages, emitter):
    """Parse the packages reported by 'go mod edit'."""
    mocker.patch(
        "sourcecraft.init_profiles.go._run",
        side_effect=[
            "go version go1.22.2 linux/amd64",
            (DATA_DIR / "go-mod-edit-json.txt").read_text(),
        ],
    )
    (tmp_path / "go.mod").touch()

    packages = _get_packages(tmp_path)

    assert packages == fake_packages
    emitter.assert_debug("Found 2 packages.")


def test_get_packages_empty(tmp_path, mocker, fake_packages, emitter):
    """Get no packages if the project has no dependencies."""
    mocker.patch(
        "sourcecraft.init_profiles.go._run",
        side_effect=[
            "go version go1.22.2 linux/amd64",
            (DATA_DIR / "go-mod-edit-json-empty.txt").read_text(),
        ],
    )
    (tmp_path / "go.mod").touch()

    packages = _get_packages(tmp_path)

    assert not packages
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
        "sourcecraft.init_profiles.go._run",
        side_effect=error,
    )

    with pytest.raises(craft_cli.errors.CraftError) as err:
        _get_packages(tmp_path)

    assert (
        str(err.value)
        == "Couldn't initialize Go project because 'go' executable couldn't be found or executed."
    )
    assert err.value.resolution == "Install 'go' and try again."


def test_get_packages_missing_go_mod(tmp_path, mocker):
    """Error if go.mod isn't found."""
    mocker.patch(
        "sourcecraft.init_profiles.go._run",
        side_effect="go version go1.22.2 linux/amd64",
    )

    with pytest.raises(craft_cli.errors.CraftError) as err:
        _get_packages(tmp_path)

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
        "sourcecraft.init_profiles.go._run",
        side_effect=[
            "go version go1.22.2 linux/amd64",
            subprocess.CalledProcessError(100, ["test", "cmd"], stderr="error output"),
        ],
    )
    (tmp_path / "go.mod").touch()

    with pytest.raises(craft_cli.errors.CraftError) as err:
        _get_packages(tmp_path)

    assert str(err.value) == "Failed to get package data for the project."
    assert err.value.details == ("'test cmd' failed with error:\nerror output")
    assert err.value.resolution == "Ensure the Go project is valid."


def test_create_parts(fake_packages, fake_parts):
    """Create a parts for a simple project."""
    parts = _create_parts(fake_packages, "test-name")

    assert parts == fake_parts


def test_create_empty_parts():
    """Create empty parts for an empty project."""
    parts = _create_parts([], "test-name")

    assert parts == [
        _GoPart(
            origin_url="",
            origin_version="",
            part_definition={
                "test-name": {
                    "plugin": "go",
                    "source": ".",
                    "build-snaps": ["go"],
                    "build-environment": [{"GOFLAGS": "-json"}, {"GOPROXY": "off"}],
                }
            },
            parsed=True,
        ),
    ]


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

    parts = _create_parts(fake_packages, "test-name")

    assert parts == fake_parts
    emitter.assert_progress(
        f"Skipping package without a URL and version: {incomplete_package}",
        permanent=True,
    )


@pytest.mark.parametrize(
    "package_data",
    [
        pytest.param(
            {
                "Path": "gopkg.in",
                "Version": "v2.0.0",
            },
            id="missing_package",
        ),
        pytest.param(
            {
                "Path": "gopkg.in/tomb/pkg/v2",
                "Version": "v2.0.0",
            },
            id="incorrect_path",
        ),
    ],
)
def test_create_parts_error_out_for_incorrect_gopkg_in_packages(
    package_data, fake_packages, fake_parts, emitter
):
    """Error out on incomplete gopkg.in packages."""
    incomplete_package = {
        "Time": "2024-05-23T12:37:56Z",
        **package_data,
    }
    fake_packages.append(incomplete_package)

    with pytest.raises(craft_cli.CraftError, match="Incorrect gopkg.in definition for"):
        _ = _create_parts(fake_packages, "test-name")


def test_create_part_include_commented_out_parts(fake_packages, fake_parts, emitter):
    """Include packages that cannot be parsed in the after keyword."""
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
                "Path": "go.sterlerk.net",
                "Version": "v0.0.0-20220328144851-d1966c6b9fcd",
                "Time": "2022-03-28T14:48:51Z",
                "Dir": "/home/test/go/pkg/mod/go.sterlerk.net@v0.0.0-20220328144851-d1966c6b9fcd",
                "GoMod": "/home/test/go/pkg/mod/cache/download/go.sterlerk.net/@v/v0.0.0-20220328144851-d1966c6b9fcd.mod",
                "GoVersion": "1.13",
            },
        ]
    )

    parts = _create_parts(fake_packages, "test-name")

    expected_tomb_part_name = "go-gopkg-tomb-v2"
    expected_yaml_part_name = "go-gopkg-yaml-v3"
    expected_starlark_part_name = "go-sterlerk"

    main_part = fake_parts[-1]
    for part_definition in main_part.part_definition.values():
        part_definition["after"].extend(
            [
                expected_tomb_part_name,
                expected_yaml_part_name,
                expected_starlark_part_name,
            ]
        )

    assert parts == [
        *fake_parts[:-1],
        _GoPart(
            origin_url="gopkg.in/tomb.v2",
            origin_version="v2.0.0",
            part_definition={
                expected_tomb_part_name: {
                    "plugin": "go-use",
                    "source": "https://github.com/go-tomb/tomb",
                    "source-tag": "v2.0.0",
                    "source-type": "git",
                }
            },
            parsed=True,
        ),
        _GoPart(
            origin_url="gopkg.in/yaml.v3",
            origin_version="v3.0.1",
            part_definition={
                expected_yaml_part_name: {
                    "plugin": "go-use",
                    "source": "https://github.com/go-yaml/yaml",
                    "source-tag": "v3.0.1",
                    "source-type": "git",
                }
            },
            parsed=True,
        ),
        _GoPart(
            origin_url="go.sterlerk.net",
            origin_version="v0.0.0-20220328144851-d1966c6b9fcd",
            part_definition={
                expected_starlark_part_name: {
                    "plugin": "go-use",
                    "source": "https://go.sterlerk.net",
                    "source-commit": "d1966c6b9fcd",
                    "source-type": "git",
                }
            },
            parsed=False,
        ),
        main_part,
    ]
    emitter.assert_progress(
        "The following modules couldn't be parsed and were ignored:\n"
        "- go.sterlerk.net v0.0.0-20220328144851-d1966c6b9fcd\n",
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
    """Create a part that uses short commit notation."""
    fake_package_url = "github.com/blakesmith/ar"
    fake_packages.append(
        {
            "Path": fake_package_url,
            "Version": version,
        }
    )

    parts = _create_parts(fake_packages, "test-name")

    for part in parts:
        if part.origin_url == fake_package_url and part.origin_version == version:
            assert part.part_definition["go-github-blakesmith-ar"] == {
                "plugin": "go-use",
                "source": f"https://{fake_package_url}",
                "source-commit": package_hash,
                "source-type": "git",
            }
            break
    else:
        pytest.fail("Additional part not found")


def test_create_parts_wraps_yaml_decode_error_correctly(
    tmp_path, fake_parts, mocker: pytest_mock.MockerFixture
) -> None:
    mocker.patch("sourcecraft.init_profiles.go.dump_yaml", side_effect=yaml.YAMLError)
    mocker.patch("sourcecraft.init_profiles.go._get_packages")
    mocker.patch("sourcecraft.init_profiles.go._create_parts", return_value=fake_parts)
    with pytest.raises(craft_cli.CraftError, match="Failed to parse 'go.mod' file."):
        _ = get_go_project_parts("test-name", tmp_path)


def test_create_golang_part(fake_packages):
    """Create a part from a golang.org package."""
    additional_part_url = "golang.org/x/net"
    additional_part_version = "v0.33.0"
    fake_packages.append(
        {
            "Path": additional_part_url,
            "Version": additional_part_version,
        }
    )

    parts = _create_parts(fake_packages, "test-name")
    assert len(parts) == len(fake_packages) + 1, (
        "Parts collection should include all packages + main part"
    )

    for part in parts:
        if (
            part.origin_url == additional_part_url
            and part.origin_version == additional_part_version
        ):
            assert part.part_definition["go-golang-x-net"] == {
                "plugin": "go-use",
                "source": "https://go.googlesource.com/net",
                "source-tag": additional_part_version,
                "source-type": "git",
            }
        break
    else:
        pytest.fail(
            f"Additional part {additional_part_url!r} "
            f"{additional_part_version!r} not found"
        )


@pytest.mark.parametrize(
    ("given", "expected"),
    [
        ("rsc.io/quote/v3", "github.com/rsc/quote/v3"),
        (
            "cloud.google.com/go/compute/metadata",
            "github.com/googleapis/google-cloud-go/compute/metadata",
        ),
        ("go.starlark.net", "github.com/google/starlark-go"),
    ],
)
def test_rewrite_namespace(given: str, expected: str):
    assert rewrite_namespace(given) == expected


@pytest.mark.parametrize(
    "package",
    [
        # Test values taken from the lxd go.mod.
        "github.com/NVIDIA/nvidia-container-toolkit",
        "github.com/armon/go-proxyproto",
        "github.com/canonical/go-dqlite/v3",
        "github.com/checkpoint-restore/go-criu/v6",
        "github.com/dell/goscaleio",
        "github.com/digitalocean/go-qemu",
        "github.com/digitalocean/go-smbios",
        "github.com/dustinkirkland/golang-petname",
        "github.com/flosch/pongo2",
        "github.com/fvbommel/sortorder",
        "github.com/go-acme/lego/v4",
        "github.com/go-chi/chi/v5",
        "github.com/go-jose/go-jose/v4",
        "github.com/google/gopacket",
        "github.com/google/uuid",
        "github.com/gorilla/mux",
        "github.com/gorilla/securecookie",
        "github.com/gorilla/websocket",
        "github.com/gosexy/gettext",
        "github.com/j-keck/arping",
        "github.com/jaypipes/pcidb",
        "github.com/jochenvg/go-udev",
        "github.com/juju/gomaasapi",
        "github.com/kballard/go-shellquote",
        "github.com/lxc/go-lxc",
        "github.com/mattn/go-colorable",
        "github.com/mattn/go-sqlite3",
        "github.com/mdlayher/ndp",
        "github.com/mdlayher/netx",
        "github.com/mdlayher/vsock",
        "github.com/miekg/dns",
        "github.com/minio/minio-go/v7",
        "github.com/mitchellh/mapstructure",
        "github.com/moby/sys/capability",
        "github.com/oklog/ulid/v2",
        "github.com/olekukonko/tablewriter",
        "github.com/openfga/api/proto",
        "github.com/openfga/language/pkg/go",
        "github.com/openfga/openfga",
        "github.com/osrg/gobgp/v3",
        "github.com/pkg/sftp",
        "github.com/pkg/xattr",
        "github.com/robfig/cron/v3",
        "github.com/sirupsen/logrus",
        "github.com/spf13/cobra",
        "github.com/stretchr/testify",
        "github.com/vishvananda/netlink",
        "github.com/zitadel/oidc/v3",
        "go.uber.org/zap",
        "golang.org/x/crypto",
        "golang.org/x/exp",
        "golang.org/x/oauth2",
        "golang.org/x/sync",
        "golang.org/x/sys",
        "golang.org/x/term",
        "golang.org/x/text",
        "golang.org/x/tools",
        "google.golang.org/protobuf",
        "gopkg.in/tomb.v2",
        "gopkg.in/yaml.v2",
        "k8s.io/utils",
        "tags.cncf.io/container-device-interface",
        "tags.cncf.io/container-device-interface/specs-go",
    ],
)
def test_rewrite_namespace_unchanged(package: str):
    assert rewrite_namespace(package) == package


@pytest.mark.parametrize(
    ("part", "expected_source", "expected_subdir"),
    [
        (
            {"source": "https://randomurl.com/this/never/gets/rewritten"},
            "https://randomurl.com/this/never/gets/rewritten",
            None,
        ),
        (
            {"source": "https://github.com/canonical/go-project/some/really/deep/path"},
            "https://github.com/canonical/go-project",
            "some/really/deep/path",
        ),
        (
            {"source": "https://github.com/canonical/lxd"},
            "https://github.com/canonical/lxd",
            None,
        ),
    ],
)
def test_rewrite_subdir(part, expected_source, expected_subdir):
    rewrite_subdir(part)

    assert part["source"] == expected_source
    assert part.get("source-subdir") == expected_subdir
