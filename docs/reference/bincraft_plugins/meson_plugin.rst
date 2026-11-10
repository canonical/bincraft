.. meta::
    :description: Reference for parts built with the Meson plugin. See how dependencies are found and installed, and how the project is configured with filesystem hierarchy paths.

.. _meson_plugin:

Meson plugin
============

The Meson plugin builds projects that use the `Meson <https://mesonbuild.com/>`_
build system, with the Ninja backend.

The project is configured with the filesystem hierarchy paths used by the
:doc:`autotools plugin </common/craft-parts/reference/plugins/autotools_plugin>`: the prefix is ``/usr``,
libraries go to ``/usr/lib/<triplet>``, and the system configuration and variable
data to ``/etc`` and ``/var``.

Subprojects are never used in place of a dependency, and are only built when
they are explicitly vendored. See :ref:`meson_plugin_subprojects`.


Dependencies
------------

Before configuring, the plugin reads the sources with ``meson introspect`` and
installs the Debian packages the project needs, so they don't have to be
listed in ``build-packages``. The packages come from the following:

- The compiler of each language of the project, unless one that Meson would use
  is already installed. Meson's own list of candidates for the language is
  used, such as ``cc``, ``gcc`` and ``clang`` for C, or the compiler set in the
  environment, such as ``CC``, and the package of the first candidate that has
  one is installed. The plugin does not choose the compiler.
- Each ``dependency()``, searched according to how Meson finds it: a pkg-config
  module, a CMake package or a ``<name>-config`` tool. For the dependencies that
  Meson finds with its own logic, such as ``pcap`` or ``sdl2``, the names and
  methods that Meson registers for them are used. Dependencies provided by the
  compiler or the C library, such as ``threads`` or ``dl``, need no package.
- Each library looked up with ``find_library()``. For the Vala compiler, this is
  the package of the VAPI file, unless the project ships it.
- Each program looked up with ``find_program()``.

When a package already installed provides what is looked up, nothing else is
installed for it.

Dependencies are found with ``dpkg-query`` and ``apt-file``, whose index is
downloaded the first time only, as ``apt-get update`` keeps it current
afterwards. Only the packages
that ship the file where the target architecture expects it are considered,
which leaves out the 32-bit and cross-compilation packages. Those left are
installed together, unless apt reports that they conflict or cannot be installed,
in which case the first one wins. The ones that are not installed are reported
in the build output.

The build fails before configuring when no package provides something that the
project requires. What is optional is skipped, with a note in the build output:
dependencies and lookups with ``required: false``, those that depend on a
feature option, such as ``required: get_option('docs')``, and those made in an
``if`` branch, which depend on the configuration. Meson then disables what
needs them, as its ``auto`` features do by default. To build without
something that is required, or to make the build fail when a feature cannot be
enabled, set the options with ``meson-parameters``, such as
``-Dvnc=disabled`` or ``-Dauto_features=enabled``.

The sources are scanned statically, so every branch of a ``meson.build`` file is
considered, and dependencies whose names are only known when the project is
configured are not installed. The programs that Meson modules run on their own, such
as ``itstool``, are not detected either. List those in ``build-packages``.


.. _meson_plugin_subprojects:

Subprojects
-----------

Subprojects are other projects that a Meson project builds with its own, from
the sources that a wrap file fetches or that are in its ``subprojects``
directory. Building them vendors them, while what a bin depends on must come
from the archive. The plugin doesn't vendor them:

- Meson runs with ``--wrap-mode=nofallback``, so it never builds a subproject in
  place of a dependency, even one that the project gives as a ``fallback``, or
  one that a wrap file provides. A dependency that the archive doesn't provide
  is reported as missing, with the subproject that the project would have used
  instead and where it comes from.
- A subproject that the project builds itself with ``subproject()`` makes the
  build fail, with where the subproject comes from: the repository and revision
  of its wrap file, and whether the wrap file patches it. A wrap file means that
  the subproject comes from elsewhere, even when its sources are in the source
  tree. To build it anyway, list it in ``meson-vendored-subprojects``; its
  sources must be in the source tree, as they are never downloaded.

The dependencies of a vendored subproject are installed as those of the project,
and so are the subprojects that it builds itself. The files that it installs go
into a separate ``vendor-<subproject>`` slice.


Slices
------

The files that the project installs are sorted into slices when the slice
definitions are generated, by their install tag when Meson gives one and by
location otherwise. The slices that would be empty are left
out, and the slice names get the part name as a suffix, such as ``bins-my-part``,
when the project has several parts.

.. list-table::
    :header-rows: 1

    * - Slice
      - Contents
    * - ``bins``
      - Executables in ``/usr/bin``, ``/usr/sbin`` and ``/usr/libexec``.
    * - ``libs``
      - Shared libraries, typelibs, and the modules in subdirectories of the library
        directory.
    * - ``dev``
      - Headers, unversioned library links, static libraries, pkg-config and CMake
        files, and the GIR and Vala bindings.
    * - ``data``
      - The rest of ``/usr/share``, and any other file.
    * - ``doc``
      - Manual pages, documentation and help.
    * - ``config``
      - The files in ``/etc``.
    * - ``tests``
      - The files that Meson tags as ``tests``, such as the installed tests.
    * - ``vendor-<subproject>``
      - The files that a vendored subproject installs.

Meson tags what it installs, with the ``install_tag`` keyword of the project and
its own defaults. A file tagged ``devel`` goes into ``dev``, ``doc`` and ``man``
into ``doc``, ``i18n`` into ``data`` and ``tests`` into ``tests``, wherever it is
installed, which sorts out the files that a project installs outside the usual
directories. Files tagged ``runtime`` stay where their location puts them,
except for the shared libraries and modules, which go into ``libs``. The
tags come from the install plan that Meson keeps in the build directory.

Directories with many files are listed once, with a glob. Dependencies between
slices are not generated: add them as ``essential`` keys.


Keywords
--------

meson-parameters
~~~~~~~~~~~~~~~~

**Type:** list of strings

Additional arguments for ``meson setup``, such as ``-Dfeature=disabled``.

meson-resolve-dependencies
~~~~~~~~~~~~~~~~~~~~~~~~~~

**Type:** boolean

**Default:** ``true``

Whether to install the packages that the sources need, as described above. Set
it to ``false`` to list every package in ``build-packages``. This also stops
the plugin from installing ``apt-file`` and updating its index.

meson-vendored-subprojects
~~~~~~~~~~~~~~~~~~~~~~~~~~

**Type:** list of strings

**Default:** ``[]``

The subprojects that the project may build with ``subproject()``, which vendors
them. Their sources must be in the source tree. See
:ref:`meson_plugin_subprojects`.


Example
-------

The following project snippet builds the Meson project in the current directory
as a bin, with the dependencies found automatically:

.. code-block:: yaml

    parts:
      my-project:
        plugin: meson
        source: .
        meson-parameters:
          - -Ddocs=false
