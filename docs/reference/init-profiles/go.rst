.. _go-profile:

Go init profile
===============

.. admonition:: Sourcecraft mode only

    This page describes features that are only available when using Bincraft in
    :ref:`Sourcecraft mode <explanation-artifact-modes>`, and when working with a
    ``sourcecraft.yaml`` project file.

The Go init profile bootstraps Bincraft projects that build sources written in the Go
language. This bootstrapping is done by processing the sources' ``go.mod`` file and
creating :ref:`an individual part <go-profile-deps-parts>` for each dependency that the
Go project has, plus :ref:`an additional part <go-profile-main-part>` for the Go sources
themselves.

Background
----------

Go makes use of remote source control repositories and module proxies to obtain the
dependencies for a given project. However, attempts to access remote servers that are
outside of the Source Store infrastructure are automatically blocked, which means that
Go sources can't build with standard Go tooling.

Module Proxy
~~~~~~~~~~~~

The Go init profile makes use of a local ``file://`` module proxy. With a local
module proxy, you can communicate to Go that your project's dependencies are available
locally without requiring external network access. Put simply, the process is:

1. Download the dependencies into a local directory. This set of dependencies includes
   both direct dependencies defined in ``go.mod`` and the packages that *those*
   dependencies need.
2. Configure the dependency parts to export their sources to the local build environment.
3. Tell Go to use the locally generated ``file://`` module proxy via the ``GOPROXY``
   environment variable.
4. Build the project using the proxy.

.. _go-profile-deps-parts:

Parts for project dependencies
------------------------------

The profile will create a part that uses the :ref:`craft_parts_go_plugin` for each
dependency.
If Bincraft can detect them, it configures the sources for the parts with their
original repository URL and source control version.

For example, running ``bincraft init --profile=go`` on a directory containing the
source code for `Chisel`_ will generate a project file that includes these parts:

.. code-block:: yaml
   :caption: bincraft.yaml of Chisel

   parts:
     # (...)
     go-github-klauspost-compress:
       plugin: go
       source: https://github.com/klauspost/compress.git
       source-tag: v1.15.4
     go-github-ulikunitz-xz:
       plugin: go
       source: https://github.com/ulikunitz/xz.git
       source-tag: v0.5.10
     go-golang-x-crypto:
       plugin: go
       source: https://go.googlesource.com/crypto.git
       source-tag: v0.32.0
     go-golang-x-term:
       plugin: go
       source: https://go.googlesource.com/term.git
       source-tag: v0.28.0
     # (...)

If Bincraft can't find the original repository URLs, check whether the
dependencies fall under the known :ref:`go-profile-limitations`.

.. _go-profile-main-part:

Main project part
-----------------

The final part uses the standard :ref:`craft_parts_go_plugin` so it can scan the
dependencies parts and assemble the module proxy. Continuing with the Chisel example,
the final ``chisel`` part includes this:

.. code-block:: yaml
   :caption: bincraft.yaml of Chisel

   chisel:
     plugin: go
     source: .
     build-snaps:
     - go
     after:
     - go-github-blakesmith-ar
     - go-github-jessevdk-go-flags
     # Many more items here.

In addition to listing ``go`` in the ``build-snap`` key, to provide the Go compiler
during build-time, the plugin inherently isolates the build. It internally configures
``GOPROXY`` to point to the local proxy and appends ``off`` to ensure that the part
is built without any access to external repositories or proxies.

.. _go-profile-limitations:

Limitations
-----------

The Go init profile is designed to give a starting point for building a Go project,
but it only looks at the local ``go.mod`` file when assessing the project's
dependencies. It correctly covers many common cases, but since Go modules can be
described in many different forms and aren't necessarily tied to standard source
control idioms, there are some situations that the profile can't detect and that
require manual adjustment by the source author.

These limitations include:

- For module names, the profile understands modules that are hosted on code repository
  platforms like GitHub, and official experimental Go modules (those whose name start
  with ``golang.org/x``). The command will display the names of the modules that
  couldn't be processed and need to be manually added.
- For module versions, the profile is able to parse the common Go idiom of
  ``v<version>-<date>-<hash>``, like ``v0.21.1-0.20240508182429-e35e4ccd0d2d``.
  Otherwise, it will assume that the version corresponds to a Git tag.
- The profile assumes that the target module is at the root of the code
  repository. If the module is inside a subdirectory, the appropriate ``source-subdir``
  declaration should be added.
- Since this profile builds a module proxy from local sources, only projects containing
  ``go.mod`` files can be processed.


See also
--------

:ref:`how-to-onboard-go` describes the process of leveraging the Go init profile to
onboard a Go project to the Source Store.

.. _Chisel: https://github.com/canonical/chisel
