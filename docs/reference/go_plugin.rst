.. _bincraft_go_plugin:

Go plugin
=========

.. admonition:: Bincraft mode only

    The Go plugin is only available when using Bincraft in :ref:`Bincraft mode
    <explanation-artifact-modes>` and working with a ``bincraft.yaml`` project file.

The Go plugin builds Go modules to be packaged as bins.

Every ``main`` package in the module is compiled into the ``usr/bin/`` directory with the
``go install`` command. The module's source is copied to ``usr/share/gocode/src/<module
path>/`` so it can be accessed by dependent bins.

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
    Set to ``off``.  Offline builds cannot contact the checksum database.

``GOWORK``
    Set to ``off``.  A ``go.work`` above the module root would otherwise be
    discovered and resolve dependencies from the workspace instead of
    ``GOPROXY``.

``GOCACHE``, ``GOMODCACHE``, ``GOPATH``, ``GOTMPDIR``
    Set to directories under the part's private build tree.  This keeps
    concurrent parts from sharing Go caches and avoids requiring a writable
    ``HOME`` during the build.

``GOBIN``
    Set to ``$CRAFT_PART_INSTALL/usr/bin`` so that ``go install`` places
    compiled binaries directly at their final path with no copy step.

``GOFLAGS``
    Set to the single-token build flags listed below (see `How it works`_
    for the rationale).  Flags with a multi-word value are passed on the
    ``go install`` command line instead, because ``GOFLAGS`` splits on
    whitespace and does not honor quoting.

    * ``-trimpath``
    * ``-buildvcs=false``
    * ``-mod=mod``


Dependencies
------------

The plugin installs neither snaps nor packages.  Declare the Go toolchain
in the part using ``build-snaps:`` or ``build-packages:``.


How it works
------------

During the build step the generated script performs the following actions:

#. Creates the plugin's private cache directories under
   ``<build>/.bincraft``.

#. Builds the ``file://`` module proxy, scanning ``usr/share/gocode/src``
   under, in order:

   a. the part's own install directory, and
   b. the shared stage directory.

   Versions are taken from the project's ``go.mod``.  ``GOPROXY`` is
   exported as ``file://<build>/.bincraft/proxy,off``; the trailing
   ``off`` turns an unsatisfied import into a build failure rather than a
   download.  A requirement that no scanned root provides fails the
   build immediately, naming every module that is missing.

#. Deletes the module's ``go.sum``. Verification against ``go.sum`` is
   independent of ``GOSUMDB``, and the proxy serves archives built from the
   staged sources, so a checksum recorded against an upstream download never
   matches. The ``go`` command records the hashes of the sources that were
   actually built instead, and the trailing ``off`` in ``GOPROXY`` remains
   the guarantee that nothing is fetched.

#. Creates ``$CRAFT_PART_INSTALL/usr/bin`` and runs ``go install``.

#. Exports the module's source to
   ``$CRAFT_PART_INSTALL/usr/share/gocode/src/<module path>``,
   selecting exactly the files that the module's zip archive would
   contain.

Each action above is a command in the part's build script, located at
``parts/<part-name>/run/build.sh`` inside the build environment. It can be
re-run on its own to reproduce the build step exactly.


Layout
------
After a successful build the part install directory contains:

* ``usr/bin/<binary>`` for every ``main`` package in the module.
* ``usr/share/gocode/src/<module path>/`` with the module source.


Examples
--------

The following snippet declares a Go part that builds a module at the
project root.  The Go toolchain is declared as a build snap:

.. code-block:: yaml

    parts:
      my-tool:
        source: .
        plugin: go
        build-snaps:
          - go/1.22/stable

When a repository holds several Go modules, use one part per module with
``source-subdir:`` pointing at each module root.  Parts that supply
dependencies must appear in ``after:`` so their sources are staged before
the dependent part builds its module proxy:

.. code-block:: yaml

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
