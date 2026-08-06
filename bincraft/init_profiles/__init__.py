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
"""Functions for the init profiles."""

from typing import Any

from .dart import (
    get_pubspec_bincraft_version,
    get_pubspec_project_name,
    get_pubspec_project_parts,
)
from .go import get_go_project_parts
from .gradle import get_gradle_project_parts
from .maven import get_maven_project_parts
from .python import get_python_project_parts
from .ruby import get_ruby_project_parts
from .rust import get_rust_project_parts


__all__ = ["fill_init_context"]


def fill_init_context(context: dict[str, Any]) -> None:
    """Fill ``context`` with profile-specific functions."""
    context["get_pubspec_bincraft_version"] = get_pubspec_bincraft_version
    context["get_pubspec_project_name"] = get_pubspec_project_name
    context["get_pubspec_project_parts"] = get_pubspec_project_parts
    context["get_go_project_parts"] = get_go_project_parts
    context["get_gradle_project_parts"] = get_gradle_project_parts
    context["get_maven_project_parts"] = get_maven_project_parts
    context["get_python_project_parts"] = get_python_project_parts
    context["get_ruby_project_parts"] = get_ruby_project_parts
    context["get_rust_project_parts"] = get_rust_project_parts
