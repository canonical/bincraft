.. _how-to-pull-dependencies-store:

Pull dependencies from the Source Store
=======================================

.. admonition:: Sourcecraft mode only

    This page describes features that are only available when using Bincraft in
    :ref:`Sourcecraft mode <explanation-artifact-modes>`, and when working with a
    ``sourcecraft.yaml`` project file.

When onboarding a new project, you may encounter dependencies that have already been
onboarded. These dependencies can be pulled into your project as either binaries, using
the ``bld:`` prefix, or sources, using the ``sourcecraft:`` prefix.

This page lists common use cases for ``bld`` and ``bincraft`` sources and provides
guidance on incorporating them into your project.


Confirm the dependency's availability
-------------------------------------

If you haven't already, install Bld with:

.. code-block:: bash

    sudo snap install bld --channel latest/edge

Next, confirm that the dependency has already been onboarded to the Source Store:

.. code-block:: bash

    bld find <package-name>

If the desired package is listed in the output, then you can proceed in adding it to
your project. If not, you'll need to onboard it. For guidance on onboarding a source,
refer to :ref:`tutorial-onboard-a-source`.


Determine whether to pull the binary or its source
--------------------------------------------------

While many projects can be built using either the source or the binary, certain cases
may warrant -- or even necessitate -- the use of one over the other.

If the desired package has a slow build process or build-time requirements that cannot
be easily provisioned in your source project, :ref:`pull its pre-built binary
<pull-the-dependency-binary>` with Bld.

If a binary isn't available or your project requires that the dependency be built with
specific parameters, :ref:`pull its source <pull-the-dependency-source>` instead.


.. _pull-the-dependency-binary:

Pull the dependency's binary
----------------------------

.. admonition:: Experimental feature
    :class: important

    The consumption of binary artifacts with Bld is experimental and may not be
    compatible with certain projects or packages. If you encounter unexpected behavior,
    it is recommended that you instead :ref:`pull the dependency's source
    <pull-the-dependency-source>`.

To pull the dependency's binary, update its corresponding part as follows:

.. code-block:: yaml
    :caption: bincraft.yaml

    parts:
      # (...)
      <part-name>:
        plugin: dump
        source: bld:<package-name>
        source-channel: <channel>
        # (...)

The part's ``source-channel`` key should correspond to the version required by your
project. To check which versions of the package are available, list its channels with:

.. code-block:: bash

    bld info <package-name>

Additional part configuration is dependent on the project's tooling and the binary
artifact's structure. For example, if your project depends on Python's ``setuptools``
module, you would update your project file to include:

.. code-block:: yaml
    :caption: bincraft.yaml

    parts:
      # (...)
      setuptools:
        plugin: dump
        source: bld:python-setuptools-sd
        source-channel: latest/edge
        stage:
          - lib/python3.12/site-packages/setuptools
        prime:
          - -*
      # (...)

By pulling the binary directly, the relevant files can be staged without having to build
the package from source, thereby reducing the part definition's complexity.


.. _pull-the-dependency-source:

Pull the dependency's source
----------------------------

To pull the dependency's source, update its corresponding part as follows:

.. code-block:: yaml
    :caption: bincraft.yaml

    parts:
      # (...)
      <part-name>:
        plugin: <plugin>
        source: sourcecraft:<package-name>
        source-channel: <channel>
        # (...)

The part's ``source-channel`` key should correspond to the version required by your
project. To check which versions of the package are available, list its channels with:

.. code-block:: bash

    bld info <package-name>

Lastly, ensure that the part is built with the appropriate :ref:`plugin
<reference-plugins>` for the declared package.

For example, if your project depends on version 0.24.0 of Go's ``crypto`` module, you
would update your project file to include:

.. code-block:: yaml
    :caption: bincraft.yaml

    parts:
      # (...)
      go-golang-x-crypto:
        plugin: go-use
        source: sourcecraft:go-golang-x-crypto
        source-channel: 0.24.0/edge
      # (...)


Rebuild the project
-------------------

To verify that the dependency was successfully incorporated into your project, run:

.. code-block:: bash

    bincraft build
