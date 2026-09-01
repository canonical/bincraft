.. _bincraft_go_plugin:

Go plugin
=========

.. admonition:: Bincraft mode only

    The Go plugin is only available when using Bincraft in :ref:`Bincraft mode
    <explanation-artifact-modes>` and working with a ``bincraft.yaml`` project file.

The Go plugin builds Go modules to be packaged as bins.

Every ``main`` package in the module is compiled into the ``usr/bin/`` directory with the
``go install`` command. The module's source is copied to
``usr/share/gocode/src/<module-path>/`` so it can be accessed by dependent bins.

Dependencies are resolved offline from the ``usr/share/gocode/src/`` directories. They
are served through a local ``file://`` module proxy so the ``go version -m`` command can
read the dependency versions and hashes from the built binary. The build never fetches
from the network, so an unsatisfied import will cause the build to fail.


Environment variables
---------------------

The plugin sets the following environment variables during the build step.
These variables can be overridden by declaring the ``build-environment`` key in the
part.

``GOTOOLCHAIN``
    Set to ``local`` so the build uses the toolchain present in the build
    environment.

``GOSUMDB``
    Set to ``off`` so offline builds can't contact the checksum database.

``GOWORK``
    Set to ``off`` so dependencies are resolved from the module proxy
    instead of the workspace.

``GOCACHE``, ``GOMODCACHE``, ``GOPATH``, ``GOTMPDIR``
    Set to directories under the part's private build tree to prevent concurrent parts
    from sharing Go caches. This also makes it so that the build environment doesn't need
    a writable ``HOME`` directory.

``GOBIN``
    Set to ``$CRAFT_PART_INSTALL/usr/bin/`` so the ``go install`` command places compiled
    binaries at their final path without needing to be copied.

``GOFLAGS``
    Set to the following build flags:

    * ``-trimpath``
    * ``-buildvcs=false``
    * ``-mod=mod``

    Flags containing whitespace are instead passed on the ``go install`` command line.
    This is because the ``GOFLAGS`` value splits on whitespace and does not allow for
    quoting.


Dependencies
------------

The plugin does not install any external software. The Go toolchain must be declared in
the part with the ``build-snaps`` or ``build-packages`` keys.


How it works
------------

During the build step, the plugin performs the following actions:

#. Creates the plugin's private caches under the ``$CRAFT_PART_BUILD/.bincraft/``
   directory.

#. Builds the ``file://`` module proxy, scanning the ``usr/share/gocode/src/`` directory
   in the part's install directory, then in the stage directory.

   Versions are taken from the project's ``go.mod`` file. The ``GOPROXY`` environment
   variable is exported as ``file://<build>/.bincraft/proxy,off``. The trailing ``off``
   causes the build to fail on an unsatisfied import. A requirement that no scanned
   directory provides fails the build immediately, naming every module that is missing.

#. Deletes the module's ``go.sum`` file. Verification against ``go.sum`` is independent
   of ``GOSUMDB``, and the proxy serves archives built from the staged sources, so a
   checksum recorded against an upstream download never matches. The ``go`` command
   records the hashes of the sources that were actually built instead, and the trailing
   ``off`` in ``GOPROXY`` remains the guarantee that nothing is fetched.

#. Creates the ``$CRAFT_PART_INSTALL/usr/bin/`` directory and runs ``go install``.

#. Exports the files the module's zip archive would contain to the
   ``$CRAFT_PART_INSTALL/usr/share/gocode/src/<module-path>/`` directory.

Each action above is a command in the part's build script, located at
``parts/<part-name>/run/build.sh`` inside the build environment. It can be
re-run on its own to reproduce the build step exactly.


Layout
------

After a successful build, the part's install directory contains:

* a ``usr/bin/<binary>`` bin for every ``main`` package in the module
* a ``usr/share/gocode/src/<module-path>/`` directory containing the module source


Examples
--------

The following snippet declares a Go part that builds a module at the
project root. The Go toolchain is declared as a build snap:

.. code-block:: yaml
    :caption: bincraft.yaml

    parts:
      my-tool:
        source: .
        plugin: go
        build-snaps:
          - go/1.22/stable

When a repository holds several Go modules, use one part per module with the
``source-subdir`` key pointing at each module root. Parts that supply dependencies must
be listed in the ``after`` key of dependent parts. This ensures their sources are staged
before a dependent part builds its module proxy:

.. code-block:: yaml
    :caption: bincraft.yaml

    parts:
      libfoo:
        source: .
        source-subdir: libs/foo
        plugin: go
        build-snaps:
          - go/1.22/stable

      my-tool:
        source: .
        source-subdir: cmd/my-tool
        plugin: go
        build-snaps:
          - go/1.22/stable
        after:
          - libfoo
