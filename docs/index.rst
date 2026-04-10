.. meta::

    :description: Sourcecraft is the command-line tool for adapting software sources and their dependencies to be buildable from scratch.


Sourcecraft
===========

**Sourcecraft** is the command-line tool for adapting software sources and their
dependencies to be buildable from scratch.

Sourcecraft abstracts the software's source and dependencies into a single syntax. It
then builds and tests the source and its dependencies in a cross-platform container
environment. It supports the most popular programming languages, including Python, Rust,
and Go.

This tool is the standard interface for developing existing software into sources and
publishing them to the Source Store. With its unified build lifecycle and testing, it
reduces the complexity of working with different build systems.

Sourcecraft is for software developers and maintainers who publish their projects to the
Canonical Source Store.


In this documentation
---------------------

.. list-table::
    :widths: 35 65
    :header-rows: 0

    * - **Tutorial**
      - :ref:`tutorial-register-a-project` • :ref:`tutorial-prepare-a-version` •
        :ref:`tutorial-publish-the-version`
    * - **Installation and setup**
      - :ref:`tutorial-prepare-install` • :ref:`how-to-select-a-source-store-deployment`
    * - **Software integration**
      - :ref:`how-to-onboard-python` • :ref:`how-to-onboard-go` •
        :ref:`how-to-onboard-rust` • :ref:`how-to-onboard-maven` •
        :ref:`reference-init-profiles`
    * - **Dependency management**
      - :ref:`how-to-pull-dependencies-store` •
        :ref:`how-to-validate-dependency-origins`
    * - **Vocabulary and syntax**
      - :ref:`reference-commands` • :ref:`reference-sourcecraft-yaml` •
        :ref:`explanation-source-lifecycle-commands`
    * - **Source migration**
      - :ref:`how-to-change-ubuntu-26-04`


How the documentation is organized
----------------------------------

The Snapcraft documentation embodies the Diátaxis framework.

- The :ref:`tutorial <tutorials>` is a lesson that steps through the main process of
  packaging a source.
- :ref:`how-to-guides` contain directions for crafting and debugging sources.
- :ref:`References <reference>` describe the structure and function of the individual components in Sourcecraft.
- :ref:`Explanations <explanation>` aid in understanding the concepts and relationships
  of Sourcecraft as a system.


Project and community
---------------------

Sourcecraft is a member of the Canonical family. It's an open source project that welcomes community contributions, suggestions, fixes, and constructive feedback.


Get involved
~~~~~~~~~~~~

.. - `Contribute to Sourcecraft
  <https://github.com/canonical/sourcecraft/blob/main/CONTRIBUTING.md>`__

- :ref:`contribute-to-this-documentation`


Releases and support
~~~~~~~~~~~~~~~~~~~~

- `Superdistro Onboarding channel in Mattermost
  <https://chat.canonical.com/canonical/channels/superdistro-onboarding>`__


Governance and policies
~~~~~~~~~~~~~~~~~~~~~~~

- `Ubuntu Code of Conduct <https://ubuntu.com/community/code-of-conduct>`__
- `Canonical contributor licence agreement <https://ubuntu.com/legal/contributors>`__


.. toctree::
    :hidden:

    tutorials/index
    howto/index
    reference/index
    explanation/index

.. toctree::
    :hidden:

    contribute-to-this-documentation
