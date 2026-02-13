#  This file is part of sourcecraft.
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
"""Utility functions for parsing pom files."""

import dataclasses
import re

from lxml import etree

# Created so these lint silencers don't need to be repeated every single time.
# lxml's `Element` is actually a free-form function that returns the private
# `_Element` class, so for typing's sake, a "private" type needs to be referenced.
Element = etree._Element  # type: ignore[reportPrivateUsage] # noqa: SLF001


@dataclasses.dataclass(frozen=True)
class PomCoordinates:
    """Maven coordinates (groupId, artifactId, version)."""

    group_id: str
    artifact_id: str
    version: str


def parse_scm(scm: Element) -> tuple[str, str | None]:
    """Extract connection url and tag from scm element."""
    url = "unknown-source-url"
    namespaces = scm.nsmap
    if (el := scm.find("connection", namespaces)) is not None and el.text:
        # strip "scm:<provider>:" prefix
        url = re.sub(r"^scm:[^:]+:", "", el.text)

    tag = None
    if (tag_el := scm.find("tag", namespaces)) is not None and tag_el.text:
        tag = tag_el.text

    return url, tag


def get_parent_coordinates(project: Element) -> PomCoordinates | None:
    """Extract parent POM coordinates."""
    namespaces = project.nsmap
    if (parent := project.find("parent", namespaces)) is None:
        return None

    parent_group = parent.find("groupId", namespaces)
    parent_artifact = parent.find("artifactId", namespaces)
    parent_version = parent.find("version", namespaces)

    if (
        parent_group is None
        or parent_group.text is None
        or parent_artifact is None
        or parent_artifact.text is None
        or parent_version is None
        or parent_version.text is None
    ):
        return None

    return PomCoordinates(parent_group.text, parent_artifact.text, parent_version.text)
