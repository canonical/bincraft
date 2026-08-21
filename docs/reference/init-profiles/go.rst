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

Go Workspaces
~~~~~~~~~~~~~

The Go init profile makes use of `Go workspaces`_. With multi-module workspaces, you can
communicate to Go that your project's dependencies are available locally. Put simply,
the process is:

1. Download the dependencies into a local directory. This set of dependencies includes
   both direct dependencies defined in ``go.mod`` and the packages that *those*
   dependencies need.
2. Create a Go workspace in that directory.
3. Tell Go to use each dependency.
4. Build the workspace-enabled project.


.. _go-profile-deps-parts:

Parts for project dependencies
------------------------------

The profile will create a part that uses the :ref:`craft_parts_go_use_plugin` for each
dependency, to indicate that the dependency belongs to a Go Workspace.
If Bincraft can detect them, it configures the sources for the parts with their
original repository URL and source control version.

For example, running ``bincraft init --profile=go`` on a directory containing the
source code for `Chisel`_ will generate a project file that includes these parts:

.. code-block:: yaml
   :caption: bincraft.yaml of Chisel

   parts:
     # (...)
     go-github-klauspost-compress:
       plugin: go-use
       source: https://github.com/klauspost/compress.git
       source-tag: v1.15.4
     go-github-ulikunitz-xz:
       plugin: go-use
       source: https://github.com/ulikunitz/xz.git
       source-tag: v0.5.10
     go-golang-x-crypto:
       plugin: go-use
       source: https://go.googlesource.com/crypto.git
       source-tag: v0.32.0
     go-golang-x-term:
       plugin: go-use
       source: https://go.googlesource.com/term.git
       source-tag: v0.28.0
     # (...)

If Bincraft can't find the original repository URLs, check whether the
dependencies fall under the known :ref:`go-profile-limitations`.

.. _go-profile-main-part:

Main project part
-----------------

The final part uses the standard :ref:`craft_parts_go_plugin` so it can share the
workspace that is automatically created for the dependencies parts. Continuing with
the Chisel example, the final ``chisel`` part includes this:

.. code-block:: yaml
   :caption: bincraft.yaml of Chisel

   chisel:
     plugin: go
     source: .
     build-snaps:
     - go
     build-environment:
     - GOFLAGS: -json
     - GOPROXY: 'off'
     after:
     - go-github-blakesmith-ar
     - go-github-jessevdk-go-flags
     # Many more items here.

In addition to listing ``go`` in the ``build-snap`` key, to provide the Go compiler
during build-time, this part also declares a build-environment with ``GOPROXY=off``.
Declaring this ensures that the part is built without any access to external
repositories or proxies, which means that all Go dependencies come from the parts
themselves.

Finally, due to an `upstream issue in Go <https://github.com/golang/go/issues/72896>`_,
the part declares a build-environment with ``GOFLAGS=-json`` to better present missing
dependency errors that have not been made part of the workspace.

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
- Since this profile makes use of Go workspaces, only projects containing ``go.mod``
  files can be processed.


See also
--------

:ref:`how-to-onboard-go` describes the process of leveraging the Go init profile to
onboard a Go project to the Source Store.

.. _Go workspaces: https://go.dev/doc/tutorial/workspaces
.. _Chisel: https://github.com/canonical/chisel
