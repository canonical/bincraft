.. meta::
    :description: Reference for parts built with the JS plugin. See how npm packages are built without npm, where their files are installed, and which slices are generated.

.. _js_plugin:

JS plugin
=========

The JS plugin builds `npm <https://www.npmjs.com/>`_ packages into bins.

The plugin installs the files that upstream would publish, which is what ``npm pack``
selects, to ``/usr/share/nodejs/<name>``, where ``<name>`` is the npm package name,
including any scope. Commands declared in the package's ``bin`` field become
executables in the ``/usr/bin/`` directory.

The plugin uses neither npm nor a registry. Dependencies are never bundled: a bin
contains no ``node_modules`` directory. The generated package slices file declares a
symlink to each runtime dependency instead, so that Node.js resolves it once the
slices are installed.


Build
-----

The plugin builds a part in four steps:

#. **Link.** For each entry of the ``dependencies``, ``peerDependencies``,
   ``optionalDependencies`` and ``devDependencies`` fields of ``package.json``,
   create ``node_modules/<name>`` in the source as a symlink to the copy of the
   package in the build environment. The plugin looks for the package under
   ``/usr/share/nodejs``, where the ``build-slices`` and ``build-packages`` keys
   install it, and among the files staged by parts built earlier. A development
   dependency may also come from the files staged by a part that uses the
   :ref:`js-npm-deps plugin <js_plugin_npm_deps>`. A dependency that isn't found is
   skipped, and the build log names the slice that probably provides it.
#. **Build.** Run the ``prebuild``, ``build`` and ``postbuild`` scripts of
   ``package.json``, if they exist. The scripts run without npm, with the commands
   of the linked dependencies on the ``PATH``.
#. **Select.** Take the files that upstream would publish, following the rules of
   npm: the ``files`` field, the ``.npmignore`` and ``.gitignore`` files, and the
   files that npm always includes or excludes.
#. **Check and install.** Fail if a file declared by the ``main``, ``types``,
   ``exports`` or ``bin`` fields isn't among the selected files, which is what
   happens when a package wasn't built. Then install the files as described in
   :ref:`js_plugin_layout`.

The ``js-build-commands`` key replaces the first two steps.

The build fails for a package that declares ``bundleDependencies``, as it can't be
installed without a copy of the code of other packages.


Keys
----

This plugin provides the following unique keys.


js-build-commands
~~~~~~~~~~~~~~~~~

**Type:** list of strings

Commands that replace the linking of dependencies and the ``build`` script. They
run in the directory of the package. The plugin then selects, checks and installs
the files as usual.

Use this key for a package that has a ``build`` script that needs npm or another
package manager, or that doesn't work as it is. An empty list skips the build.


js-ignore-entry-points
~~~~~~~~~~~~~~~~~~~~~~

**Type:** list of strings

Entry points of ``package.json`` that are allowed to be missing from the bin. Each
value is a target as ``package.json`` writes it, such as ``./dist/cjs/stream.cjs``.

Use this key for a package that declares a file that upstream doesn't publish
either. A missing target of the ``bin`` field can't be ignored.


.. _js_plugin_layout:

Installed files
---------------

.. list-table::
    :header-rows: 1

    * - Files
      - Location
    * - The files of the package, including type declarations
      - ``/usr/share/nodejs/<name>/``
    * - Commands of the ``bin`` field
      - ``/usr/bin/<command>``
    * - Top-level legal files, such as ``LICENSE``, ``COPYING`` and ``NOTICE``
      - ``/usr/share/doc/<bin>/``
    * - Top-level ``README`` and ``CHANGELOG`` files
      - ``/usr/share/doc/<bin>/``

Files under ``/usr/share`` aren't executable. Manual pages and symlinks aren't
installed.

The ``README`` and ``CHANGELOG`` files are in the bin, and in none of the generated
slices.

A package that has no license file of its own, such as a member of a workspace,
gets the legal files of the nearest parent directory in the source.

When several parts of a project install a legal file of the same name, the files
must be identical.


.. _js_plugin_commands:

Commands
~~~~~~~~

Each entry of the ``bin`` field becomes a wrapper in the ``/usr/bin/`` directory: a
small executable that runs the target of the entry. The target itself isn't
executable, and its first line usually calls ``env``, which a root made of slices
may not have.

A wrapper is a Node.js script that runs the target as the main module of Node.js, so
the target behaves as if it were run directly. It needs no shell, and runs on
Node.js 18.3 or later:

.. code-block:: javascript

    #!/usr/bin/node
    process.argv[1] = "/usr/share/nodejs/<name>/<target>";
    require("node:module").runMain();

Such a script can't pass options to Node.js, and can't run a target that isn't
written for Node.js. The wrapper of these targets is a shell script instead:

.. code-block:: shell

    #!/bin/sh
    exec /usr/bin/node --no-warnings "/usr/share/nodejs/<name>/<target>" "$@"

The first line of the target decides which wrapper it gets.

.. list-table::
    :header-rows: 1

    * - First line of the target
      - Wrapper
    * - Names ``node`` or ``nodejs``, as in ``#!/usr/bin/env node``, or doesn't
        start with ``#!``
      - Node.js script
    * - Names ``node`` or ``nodejs`` with options, as in
        ``#!/usr/bin/env -S node --no-warnings``
      - Shell script that runs ``/usr/bin/node`` with these options
    * - Names ``sh`` or ``bash``, as in ``#!/bin/sh`` and ``#!/usr/bin/env bash``
      - Shell script that runs ``/bin/sh`` or ``/bin/bash``, with the options of
        the line

The plugin identifies an interpreter by its name. The wrapper calls it at its path
in Ubuntu, whatever path the line gives.

The build fails if a target:

- Is a native executable.
- Runs under another interpreter, such as Python or Perl. The plugin couldn't name
  the slice that provides it.
- Has a first line that sets a variable, that passes ``env`` an option other than
  ``-S``, or that contains a quote, an escape or an expansion.

The build also fails on a command name that has characters other than letters,
digits, ``.``, ``_`` and ``-``. As npm does, the plugin resolves a target inside the
directory of the package.


Slices
------

The plugin generates the following slices for the package slices file of the bin.

.. list-table::
    :header-rows: 1

    * - Slice
      - Contents
    * - ``libs``
      - The files of the package and a symlink for each of its dependencies
    * - ``types``
      - The same, for a package of the ``@types`` scope. It replaces ``libs``.
    * - ``scripts``
      - The commands, if the package has any
    * - ``copyright``
      - The legal files. Every slice of the bin requires it.

The ``copyright`` slice holds what must come with any slice of the bin: the licenses
and the notices. The ``README`` and ``CHANGELOG`` files in ``/usr/share/doc/<bin>/``
aren't in any slice: they stay in the bin for whoever inspects it, and a root made
of slices doesn't have them.

When a project installs several npm packages, the name of each package's slices
starts with the name of the package, as in ``csv-parse-libs``. The name is written in
lowercase, with ``-`` in place of ``/`` and ``_``, and without ``@``, ``.`` or any
other punctuation. Two packages of a project can't have the same name once written
this way, as ``@scope/pkg`` and ``scope-pkg`` do: their slices would have the same
names, so the plugin fails instead of generating them.

For each runtime, peer and optional dependency, the ``libs`` slice declares a symlink
at ``/usr/share/nodejs/<name>/node_modules/<dependency>`` that points to the
dependency's own directory in ``/usr/share/nodejs``. For each of them that is
required, the slice also lists the slice that provides it as an essential. Optional
dependencies and optional peers get the symlink only.

The plugin sees one bin at a time, so it guesses the slice that provides a
dependency from the dependency's name:

.. list-table::
    :header-rows: 1

    * - Dependency
      - Guessed slice
    * - ``commander``
      - ``bin-js-commander_libs``
    * - ``@jridgewell/sourcemap-codec``
      - ``bin-js-jridgewell-sourcemap-codec_libs``
    * - ``@types/node``
      - ``bin-ts-types-node_types``

Review the generated essentials before publishing the file. A guess is wrong if the
bin of the dependency has another name, and different npm names can give the same
guess: ``@babel/core`` and ``babel-core`` both give ``bin-js-babel-core_libs``. A
dependency on a package of the same project is resolved exactly.

A dependency whose name, or whose alias target, isn't a valid package name, such as
``../outside``, gets neither a symlink nor an essential. The build doesn't link it
either.

The ``scripts`` slice requires the ``libs`` slice of its package, and the slices
that its :ref:`wrappers <js_plugin_commands>` need to run. The ``libs`` slice doesn't
require Node.js.

.. list-table::
    :header-rows: 1

    * - Wrapper
      - Essentials
    * - Node.js script
      - ``nodejs_bins``
    * - Shell script
      - ``base-files_bin`` and ``dash_bins``, and the slice of what it runs:
        ``nodejs_bins`` for Node.js, ``bash_bins`` for Bash

The generated file has no ``store`` and ``default-track`` keys, which belong to the
publisher of the bin. Without them, Chisel can't load the file.


Dependencies
------------

The plugin doesn't provision Node.js. It must be declared in the part.

The plugin needs Node.js 18.3 or later, both in the build environment and where the
commands of the bin run. The build stops with a message on an older version. Ubuntu
provides a recent enough Node.js from 24.04 LTS. Ubuntu 22.04 LTS has Node.js 12, and
its Chisel release has no ``nodejs_bins`` slice, which the ``scripts`` slice requires.

With the ``build-slices`` key, Bash, to run the build, and Node.js are all the
plugin needs. Add the slice of each dependency that the build needs, and the slices
of any other tool that the ``build`` script or ``js-build-commands`` calls.

.. code-block:: yaml

    parts:
      my-package:
        plugin: js
        source: .
        build-slices:
          - base-files_bin
          - bash_bins
          - nodejs_bins
          - bin-js-commander_libs

Node.js can also come from the ``build-packages`` or ``build-snaps`` keys.

A dependency named in ``build-slices`` must be published: its package slices file
must be in the Chisel release and its bin must be in the store.


.. _js_plugin_npm_deps:

Build tools from an npm registry
--------------------------------

Most npm packages are built with tools, such as the TypeScript compiler, that are
their development dependencies. Until these tools are available as bins, a separate
part can install them from an npm registry with the temporary ``js-npm-deps``
plugin.

The ``js-npm-deps`` plugin runs ``npm ci``, or ``npm install`` if the source has no
lock file, without running install scripts. It stages every ``node_modules``
directory under ``js-npm-deps/``. It has no unique keys. A part that uses it:

- Must provide npm, for example with ``build-snaps``. It can't use ``build-slices``,
  as no slice provides npm.
- Must set ``prime: ["-*"]``, so that nothing it installs reaches the bin.

The JS plugin links development dependencies from this tree when the build
environment doesn't have them. It never links a runtime dependency from it: runtime
dependencies come from ``build-slices`` or ``build-packages``, so that the build
sees the code that ships.


Example
-------

The following project snippet builds a TypeScript command-line tool. The first part
fetches the build tools from the npm registry. The second part compiles the package
in a sliced build environment that holds its runtime dependency.

.. code-block:: yaml

    parts:
      npm-deps:
        plugin: js-npm-deps
        source: .
        build-snaps:
          - node/22/stable
        prime:
          - "-*"
      my-package:
        after: [npm-deps]
        plugin: js
        source: .
        build-slices:
          - base-files_bin
          - bash_bins
          - nodejs_bins
          - bin-js-commander_libs
