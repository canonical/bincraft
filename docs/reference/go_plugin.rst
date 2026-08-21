.. _bincraft_go_plugin:

Go plugin
=========

.. admonition:: Bincraft mode only

    This page describes a plugin that is only available when using Bincraft in
    :ref:`Bincraft mode <explanation-artifact-modes>`, and when working with a
    ``bincraft.yaml`` project file.

The Go plugin builds a Go module for packaging as a bin.

Every ``main`` package in the module is compiled into ``usr/bin`` using
``go install``. The module's own source is published to
``usr/share/gocode/src/<module path>`` so that it can be consumed as a
dependency by other bins.

Dependencies are resolved offline from ``usr/share/gocode/src`` trees .
They are served through a local ``file://`` module proxy so that the resolved
version and hash of every dependency are recorded in the built binary where
``go version -m`` can read them.  The build never fetches from the network; an
unsatisfied import fails the build instead.


Keys
----

This plugin provides the following unique keys.


go-buildtags
~~~~~~~~~~~~

**Type:** list of strings

Build tags to pass to the compiler.  Equivalent to
``-tags=<tag1>,<tag2>,...`` on the ``go install`` invocation.


go-generate
~~~~~~~~~~~

**Type:** list of strings

Commands to pass to ``go generate`` before building.  Each entry is run as
``go generate <entry>`` immediately before the ``go install`` step.


Environment variables
---------------------

The plugin sets the following environment variables during the build step.
Variables set by the plugin can be overridden with a part-level
``build-environment:`` entry.

``GOTOOLCHAIN``
    Set to ``local``.  The build uses the toolchain present in the build
    environment and never fetches a replacement from the network.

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


Dependencies
------------

The plugin installs neither snaps nor packages.  Declare the Go toolchain
in the part using ``build-snaps:`` or ``build-packages:``.


How it works
------------

During the build step the plugin performs the following actions:

#. Builds the ``file://`` module proxy.  The plugin scans
   ``usr/share/gocode/src`` under, in order:

   a. the part's own install directory,
   b. the shared stage directory, and

   Versions are taken from the project's ``go.mod``.  ``GOPROXY`` is
   exported as ``file://<build>/.bincraft/proxy,off``; the trailing
   ``off`` turns an unsatisfied import into a build failure rather than a
   download.

#. Runs any ``go-generate`` commands.

#. Creates ``$CRAFT_PART_INSTALL/usr/bin`` and runs ``go install``.

#. Exports the module's source to
   ``$CRAFT_PART_INSTALL/usr/share/gocode/src/<module path>``,
   selecting exactly the files that the module's zip archive would
   contain.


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
