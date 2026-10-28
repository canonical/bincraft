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
"""Unit tests for the Bincraft meson plugin."""

import sys

import pytest
from bincraft.plugins.meson_plugin import MesonPlugin
from craft_parts import Part, PartInfo, ProjectInfo


@pytest.fixture
def part_info(tmp_path):
    part_info = PartInfo(
        project_info=ProjectInfo(application_name="test", cache_dir=tmp_path),
        part=Part("my-part", {}),
    )
    part_info.arch_triplet_build_for = (  # ty: ignore[unresolved-attribute]
        "my-arch-triplet"
    )
    return part_info


def _plugin(part_info, **extra):
    properties = MesonPlugin.properties_class.unmarshal({"source": ".", **extra})
    return MesonPlugin(properties=properties, part_info=part_info)


def test_build_packages(part_info):
    assert _plugin(part_info).get_build_packages() == {
        "apt-file",
        "meson",
        "ninja-build",
        "pkgconf",
    }


def test_build_packages_without_dependency_resolution(part_info):
    plugin = _plugin(part_info, **{"meson-resolve-dependencies": False})

    assert plugin.get_build_packages() == {"meson", "ninja-build", "pkgconf"}


SETUP_LINE = (
    'meson setup "${CRAFT_PART_BUILD}/_meson" "${CRAFT_PART_SRC_WORK}" '
    "--backend=ninja --wrap-mode=nofallback --prefix=/usr --bindir=bin --sbindir=sbin "
    "--libdir=lib/my-arch-triplet --libexecdir=libexec "
    "--includedir=include --datadir=share --sysconfdir=/etc "
    "--localstatedir=/var"
)


def test_get_build_commands(part_info):
    assert _plugin(part_info).get_build_commands() == [
        "apt-file update",
        (
            f'packages=$("{sys.executable}" -m bincraft.plugins.meson_deps '
            '"${CRAFT_PART_SRC_WORK}" --arch-triplet my-arch-triplet)'
        ),
        (
            '[ -z "${packages}" ] || '
            "apt-get install --yes --no-install-recommends ${packages}"
        ),
        SETUP_LINE,
        'meson compile -C "${CRAFT_PART_BUILD}/_meson"',
        'meson install -C "${CRAFT_PART_BUILD}/_meson" --destdir "${CRAFT_PART_INSTALL}"',
    ]


def test_get_build_commands_without_dependency_resolution(part_info):
    plugin = _plugin(part_info, **{"meson-resolve-dependencies": False})

    assert plugin.get_build_commands() == [
        SETUP_LINE,
        'meson compile -C "${CRAFT_PART_BUILD}/_meson"',
        'meson install -C "${CRAFT_PART_BUILD}/_meson" --destdir "${CRAFT_PART_INSTALL}"',
    ]


def test_meson_parameters(part_info):
    plugin = _plugin(part_info, **{"meson-parameters": ["-Dfoo=bar", "-Dbaz=true"]})

    setup = next(c for c in plugin.get_build_commands() if c.startswith("meson setup"))
    assert setup.endswith("--localstatedir=/var -Dfoo=bar -Dbaz=true")


def test_meson_parameters_are_quoted(part_info):
    plugin = _plugin(part_info, **{"meson-parameters": ["-Dname=a b", "-Dx=$HOME"]})

    setup = next(c for c in plugin.get_build_commands() if "--localstatedir" in c)
    assert setup.endswith("--localstatedir=/var '-Dname=a b' '-Dx=$HOME'")


def test_get_slices(part_info):
    assert MesonPlugin.get_slices(set(), "my-part", is_multi_part=False) == {}
