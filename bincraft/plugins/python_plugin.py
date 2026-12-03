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

"""The Bincraft Python plugin."""

from __future__ import annotations

import pathlib
import textwrap
from typing import TYPE_CHECKING, Literal

from craft_parts.plugins import PluginProperties
from typing_extensions import override

from bincraft.plugins.base_plugin import BincraftPlugin, SliceContext

if TYPE_CHECKING:
    from bincraft import models


class PythonPluginProperties(PluginProperties, frozen=True):
    """The part properties used by the Python plugin."""

    plugin: Literal["python"] = "python"

    python_test_command: str = "pytest"
    """The command to execute in order to run unit tests."""


class PythonPlugin(BincraftPlugin):
    """Python plugin for Bincraft.

    This intentionally does not override the base Python plugin, as
    we would have to override virtually all behavior anyways.
    """

    properties_class = PythonPluginProperties
    _options: PythonPluginProperties

    @override
    @classmethod
    def supported_build_attributes(cls) -> set[str]:
        return {*super().supported_build_attributes(), "enable-usrmerge"}

    @override
    def get_build_packages(self) -> set[str]:
        return set()

    @override
    def get_build_snaps(self) -> set[str]:
        return set()

    @override
    def get_build_environment(self) -> dict[str, str]:
        return {
            "PIP_NO_INDEX": "1",
            "PIP_FIND_LINKS": "/usr/share/python-wheels",
            "PYTHONPATH": f"{self._part_info.part_install_dir / 'usr/lib/python3/dist-packages'}",
            # Keep the source root off sys.path for the whole build, so a
            # flat-layout package imports the installed wheel (with its compiled
            # extensions) rather than the un-built source tree.
            "PYTHONSAFEPATH": "1",
        }

    @override
    def get_build_commands(self) -> list[str]:
        build_commands: list[str] = []

        # 1) Build the project's sdist, then the wheel from the sdist
        build_commands.append(
            f'python3 -m build --outdir="{self._part_info.part_install_dir / "usr/share/python-wheels"}"'
        )

        # 2) Install the wheel into the Debian path for Python packages

        # This ugliness is because "pip install --prefix" creates a structure that isn't
        # compatible with Debian's.
        build_commands.extend(
            [
                f'mkdir -p "{self._part_info.part_install_dir / "usr/lib/python3"}"',
                f'mkdir -p "{self._part_info.part_build_dir / ".fake-root/usr/lib"}"',
                """py_ver=$(python3 -c "import sys; print(f'{sys.version_info.major}.{sys.version_info.minor}')")""",
                f'[ -L "{self._part_info.part_build_dir / ".fake-root/usr/lib"}/python${{py_ver}}" ] || ln -sf "{self._part_info.part_install_dir / "usr/lib/python3/"}" "{self._part_info.part_build_dir / ".fake-root/usr/lib"}/python${{py_ver}}"',
                f'[ -L "{self._part_info.part_build_dir / ".fake-root/usr/bin"}" ] || ln -sf "{self._part_info.part_install_dir / "usr/bin/"}" "{self._part_info.part_build_dir / ".fake-root/usr/bin"}"',
                f'[ -L "{self._part_info.part_build_dir / ".fake-root/local"}" ] || ln -sf usr "{self._part_info.part_build_dir / ".fake-root/local"}"',
            ]
        )

        # Now actually install
        build_commands.append(
            "pip install "
            f'"{str(self._part_info.part_install_dir / "usr/share/python-wheels")}"/*.whl '
            f"--prefix={self._part_info.part_build_dir / '.fake-root'} "
            "--root-user-action=ignore"
        )

        # 3) Run unit tests (before cleanup, as running the tests re-imports the
        # installed package and regenerates __pycache__ / *.pyc files)
        build_commands.append(self._options.python_test_command)

        # 4) Remove __pycache__ or *.pyc files
        build_commands.extend(
            [
                f'find "{self._part_info.part_install_dir}" -depth -name "__pycache__" -type d -exec rm -rf {{}} \\;',
                f'find "{self._part_info.part_install_dir}" -name "*.pyc" -delete',
            ]
        )

        # 5) Rewrite shebangs
        build_commands.append(
            textwrap.dedent(f"""\
                if [ -d "{self._part_info.part_install_dir}/usr/bin" ]; then
                    for f in "{self._part_info.part_install_dir}/usr/bin"/*; do
                        if [ -f "$f" ] && ! [ -L "$f" ] && head -n 1 "$f" | grep -q "python"; then
                            sed -i '1s|.*|#!/usr/bin/python3|' "$f"
                        fi
                    done
                fi""")
        )

        # 6) Clean up file permissions
        build_commands.append(
            f'find "{self._part_info.part_install_dir}" -type f \\( -name "*.so.*" -o -name "*.so" \\) -exec chmod -x {{}} +'
        )

        return build_commands

    @override
    @classmethod
    def get_slices(
        cls,
        primed_files: set[pathlib.Path],
        part_name: str,
        *,
        is_multi_part: bool,
        context: SliceContext,
    ) -> dict[str, models.Slice]:
        return {}
