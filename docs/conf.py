#
# Copyright 2024 Canonical Ltd.
#
# This program is free software: you can redistribute it and/or modify it
# under the terms of the GNU General Public License version 3, as published
# by the Free Software Foundation.
#
# This program is distributed in the hope that it will be useful, but WITHOUT
# ANY WARRANTY; without even the implied warranties of MERCHANTABILITY,
# SATISFACTORY QUALITY, or FITNESS FOR A PARTICULAR PURPOSE.  See the GNU
# General Public License for more details.
#
# You should have received a copy of the GNU General Public License along
# with this program.  If not, see <http://www.gnu.org/licenses/>.

import datetime
import os
import pathlib
import sys

import craft_parts_docs  # type: ignore

project = "Sourcecraft"
author = "Canonical"

copyright = "2023-%s, %s" % (datetime.date.today().year, author)

# region Configuration for canonical-sphinx
ogp_site_url = "https://canonical-sourcecraft.readthedocs-hosted.com/"
ogp_site_name = project
ogp_image = "https://assets.ubuntu.com/v1/253da317-image-document-ubuntudocs.svg"

html_context = {
    "product_page": "github.com/canonical/sourcecraft",
    "github_url": "https://github.com/canonical/sourcecraft",
    "repo_default_branch": "main",
    "repo_folder": "/docs/",
    "github_issues": "enabled",
    "discourse": "",  # Hide Discourse link
}

html_theme_options = {
    "source_edit_link": "https://github.com/canonical/sourcecraft",
}

html_static_path = ["_static"]
templates_path = ["_templates"]

# Static resources for Google Analytics
html_css_files = ["css/cookie-banner.css"]

html_js_files = [
    "js/bundle.js",
]

extensions = [
    "canonical_sphinx",
    "pydantic_kitbash",
    "sphinx_sitemap",
]
# endregion

# region General configuration
# https://www.sphinx-doc.org/en/master/usage/configuration.html#general-configuration

extensions.extend(
    [
        "sphinx.ext.intersphinx",
        "sphinx.ext.viewcode",
        "sphinx.ext.coverage",
        "sphinx.ext.doctest",
        "sphinx.ext.ifconfig",
        "sphinx-pydantic",
        "sphinx_toolbox",
        "sphinx_toolbox.more_autodoc",
        "sphinx.ext.autodoc",  # Must be loaded after more_autodoc
        "sphinx_toolbox.collapse",
        "sphinxcontrib.details.directive",
        "canonical.terminal-output",
        "sphinxext.rediraffe",
    ]
)

# endregion

exclude_patterns = [
    "_build",
    "Thumbs.db",
    ".DS_Store",
    "env",
    "sphinx-starter-pack",
    # Excluded here because they are either included explicitly in other
    # documents (so they generate "duplicate label" errors) or they aren't
    # used in this documentation at all (so they generate "unreferenced"
    # errors).
    "common/craft-parts/explanation/*",
    "common/craft-parts/how-to/*",
    "common/craft-parts/reference/*.rst",
    # The Python Plugin v2 docs will be added in SCRCRAFT-75
    "common/craft-parts/reference/plugins/python_v2_plugin.rst",
    "common/craft-parts/reference/plugins/colcon_plugin.rst",
    # Extra non-craft-parts exclusions can be added after this comment
]

# region Options for extensions
# Intersphinx extension
# https://www.sphinx-doc.org/en/master/usage/extensions/intersphinx.html#configuration

intersphinx_mapping = {
    "python": ("https://docs.python.org/3", None),
    "craft-parts": (
        "https://canonical-craft-parts.readthedocs-hosted.com/en/latest/",
        None,
    ),
    "launchpad": (
        "https://documentation.ubuntu.com/launchpad/en/latest/",
        None,
    ),
    "snap": (
        "https://snapcraft.io/docs/",
        None,
    )
}

# Reusable reST declarations
rst_epilog = """
.. include:: /reuse/links.txt
"""

# Type hints configuration
set_type_checking_flag = True
typehints_fully_qualified = False
always_document_param_types = True

# Github config
github_username = "canonical"
github_repository = "sourcecraft"

# Client-side page redirects.
rediraffe_redirects = "redirects.txt"

# Sitemap configuration: https://sphinx-sitemap.readthedocs.io/
html_baseurl = "https://canonical-sourcecraft.readthedocs-hosted.com/"

if "READTHEDOCS_VERSION" in os.environ:
    version = os.environ["READTHEDOCS_VERSION"]
    sitemap_url_scheme = "{version}{link}"
else:
    sitemap_url_scheme = "latest/{link}"

# endregion

# region Automated documentation

project_dir = pathlib.Path(__file__).parents[1].resolve()
sys.path.insert(0, str(project_dir.absolute()))

# Setup libraries documentation snippets for use in Sourcecraft docs.
common_docs_path = pathlib.Path(__file__).parent / "common"
craft_parts_docs_path = pathlib.Path(craft_parts_docs.__file__).parent / "craft-parts"
(common_docs_path / "craft-parts").unlink(missing_ok=True)
(common_docs_path / "craft-parts").symlink_to(
    craft_parts_docs_path, target_is_directory=True
)


def generate_cli_docs(nil):
    gen_cli_docs_path = (project_dir / "tools/docs/gen_cli_docs.py").resolve()
    os.system("%s %s" % (gen_cli_docs_path, project_dir / "docs"))


def setup(app):
    app.connect("builder-inited", generate_cli_docs)


# endregion
