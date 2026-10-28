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

Subprojects are never used in place of a dependency: meson runs with
``--wrap-mode=nofallback``, so a dependency comes from the archive even when the
project ships a wrap file or the sources of a subproject for it, and it is
never downloaded nor vendored.


Dependencies
------------

Before configuring, the plugin reads the sources with ``meson introspect`` and
installs the Debian packages the project needs, so they don't have to be
listed in ``build-packages``. The packages come from the following:

- Each ``dependency()``, searched according to how Meson finds it: a pkg-config
  module, a CMake package or a ``<name>-config`` tool. Dependencies provided
  by the compiler or the C library need no package.
- Each library looked up with ``find_library()``.
- Each program looked up with ``find_program()``.

Dependencies are found with ``dpkg-query`` and ``apt-file``. Only the packages
that ship the file where the target architecture expects it are considered,
which leaves out the 32-bit and cross-compilation packages. Those left are
installed together, unless apt reports that they conflict or cannot be installed,
in which case the first one wins. The ones that are not installed, and the
names that cannot be mapped to a package, are reported in the build output.

The sources are scanned statically, so every branch of a ``meson.build`` file is
considered, and dependencies whose names are only known when the project is
configured are not installed. List those in ``build-packages``.


Slices
------

The files that the project installs are sorted into slices by location when
the slice definitions are generated. The slices that would be empty are left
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
