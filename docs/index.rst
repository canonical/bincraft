.. meta::
    :description: Bincraft is the command-line tool for making bins, which are well-formed software packages for use in artifacts like snaps, charms, and rocks.


Bincraft
========

**Bincraft** is the command-line tool for making bins, which are well-formed software packages.

When Bincraft produces a bin, it's matched by one or more accompanying `Chisel slices <https://ubuntu.com/chisel/docs/latest/explanation/slices/>`__ for the bin. Each slice is a grouping of the files in the bin that have a shared purpose. When bins are put inside an artifact, only the necessary slices are included, saving space.

Bins can be built out of any programming language and build system. This tool provides a single syntax and lifecycle for packaging any Linux software.

Bincraft is for developers and package maintainers in the open source community and enterprises.


In this documentation
---------------------

.. domain::

    .. slice:: Get started

      :doc:`tutorials/register-bin`
      :doc:`tutorials/prepare-bin-version`
      :doc:`tutorials/publish-bin-version`

    .. slice:: Bin definition

      :doc:`reference/bincraft-yaml`

    .. slice:: CLI

      :doc:`reference/commands`
      :doc:`explanation/bin-lifecycle-commands`
      :doc:`how-to/work-different-infrastructures`


Language and build system support
~~~~~~~~~~~~~~~~~~~~~~~~~~~~~~~~~

.. domain::

    .. slice:: Sourcecraft mode languages

      :doc:`how-to/onboard-python-project`
      :doc:`how-to/onboard-go-project`
      :doc:`how-to/onboard-rust-project`
      :doc:`how-to/onboard-maven-project`

    .. slice:: Sourcecraft mode init profiles

      :doc:`reference/init-profiles/python`
      :doc:`reference/init-profiles/go`
      :doc:`reference/init-profiles/rust`
      :doc:`reference/init-profiles/maven`
      :doc:`reference/init-profiles/ruby`


Bin development
~~~~~~~~~~~~~~~

.. domain::

    .. slice:: Software dependencies

      :doc:`how-to/pull-dependencies-from-the-source-store`
      :doc:`how-to/validate-dependency-origins`


Bin support
~~~~~~~~~~~

.. domain::

    .. slice:: Upgrading

      :doc:`how-to/change-from-ubuntu2404-to-ubuntu2604`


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
