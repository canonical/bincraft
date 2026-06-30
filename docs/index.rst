.. meta::

    :description: Bincraft is the command-line tool for making bins, which are well-formed software packages for use in artifacts like snaps, charms, and rocks.


Bincraft
========

**Bincraft** is the command-line tool for making bins, which are well-formed software packages for use in artifacts like snaps, charms, and rocks.

Bincraft takes open source software and reconstitutes it into a standalone package with a predictable internal file system. To minimize size, only the used files in the package's dependencies are included. The package itself is also split into smaller components so that downstream packages can reuse it.

This tool is the standard interface for building and uploading bins. With its unified build lifecycle and testing, it reduces the complexity of working with different build systems.

Bincraft is for software developers and maintainers looking to modernize their packages for snaps, charms, and rocks.


In this documentation
---------------------

.. list-table::
    :widths: 35 65
    :header-rows: 0

    * - **Tutorial**
      - :ref:`tutorial-register-bin` • :ref:`tutorial-prepare-bin-version` • :ref:`tutorial-publish-bin-version`
    * - **Installation and setup**
      - :ref:`tutorial-prepare-install` • :ref:`how-to-work-different-infrastructures`
    * - **Software integration**
      - :ref:`how-to-onboard-python` • :ref:`how-to-onboard-go` • :ref:`how-to-onboard-rust` • :ref:`how-to-onboard-maven` • :ref:`reference-init-profiles`
    * - **Dependency management**
      - :ref:`how-to-pull-dependencies-store` • :ref:`how-to-validate-dependency-origins`
    * - **Vocabulary and syntax**
      - :ref:`reference-commands` • :ref:`reference-bincraft-yaml` • :ref:`explanation-bin-lifecycle-commands`
    * - **Bin migration**
      - :ref:`how-to-change-ubuntu-26-04`


How the documentation is organized
----------------------------------

The Bincraft documentation embodies the Diátaxis framework.

- The :ref:`tutorial <tutorials>` is a lesson that steps through the main process of packaging a bin.
- :ref:`how-to-guides` contain directions for crafting and debugging bins.
- :ref:`References <reference>` describe the structure and function of the individual components in Bincraft.
- :ref:`Explanations <explanation>` aid in understanding the concepts and relationships of Bincraft as a system.


Project and community
---------------------

Bincraft is a member of the Canonical family. It's an open source project that welcomes community contributions, suggestions, fixes, and constructive feedback.


Get involved
~~~~~~~~~~~~

.. - `Contribute to Bincraft <https://github.com/canonical/bincraft/blob/main/CONTRIBUTING.md>`__

- :ref:`contribute-to-this-documentation`


.. Releases and support
.. ~~~~~~~~~~~~~~~~~~~~

.. - :ref:`release-notes`


Governance and policies
~~~~~~~~~~~~~~~~~~~~~~~

- `Ubuntu Code of Conduct <https://ubuntu.com/community/code-of-conduct>`__
- `Canonical contributor licence agreement <https://ubuntu.com/legal/contributors>`__


.. toctree::
    :hidden:

    tutorials/index
    how-to/index
    reference/index
    explanation/index

.. toctree::
    :hidden:

    contribute-to-this-documentation
