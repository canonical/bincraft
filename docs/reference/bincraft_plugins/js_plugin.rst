.. meta::
    :description: Reference for parts built with the JS plugin. See how npm packages are installed to filesystem hierarchy paths and how bin entries become commands.

.. _js_plugin:

JS plugin
=========

The JS plugin builds `npm <https://www.npmjs.com/>`_ packages into bins.

The plugin installs the package's published file set — what ``npm pack``
produces — to ``/usr/share/nodejs/<name>``, where ``<name>`` is the npm
package name, including any scope. Commands declared in the package's
``bin`` field become wrapper scripts in the ``/usr/bin/`` directory.

Dependencies are never bundled: the payload contains no ``node_modules``,
and registry access is blocked during the build. At runtime, dependencies
are expected to be present in the ``/usr/share/nodejs`` directory, provided by the
bins of those packages.


Wrapper scripts
---------------

Each ``bin`` entry becomes a small shell wrapper in the ``/usr/bin/`` directory. The
wrapper exports ``NODE_PATH=/usr/share/nodejs`` (prepended to any existing
value) so that CommonJS dependencies at their filesystem hierarchy location
resolve under stock upstream Node.js, then hands the target script to its
interpreter.

Files in the payload carry no executable bit, so the wrapper invokes the interpreter
explicitly. If the target starts with a shebang, such as ``#!/usr/bin/env node`` or
``#!/bin/sh``, the given interpreter is used. Otherwise, the target runs under ``node``.
Native binaries are not valid bin targets and cause the build to fail.

Command names and targets are validated: names and normalized targets must
match a strict character set, targets must stay inside the package
directory and exist in the published file set. The build fails on any entry
that does not conform.


Keywords
--------

This plugin uses the common
:external+craft-parts:ref:`plugin <reference-part-properties-plugin>` and
:external+craft-parts:ref:`source <reference-part-properties-source>`
keywords. This plugin has no unique keys.


Dependencies
------------

The plugin does not provision the Node.js toolchain. It must be declared in a part
with the ``build-packages`` or ``build-snaps`` keys, as in the following example:

.. code-block:: yaml

    parts:
      my-package:
        plugin: js
        source: .
        build-snaps:
          - node/22/stable


Example
-------

The following project snippet builds the npm package in the current
directory as a bin, with the Node.js toolchain provided by the ``node``
snap:

.. code-block:: yaml

    parts:
      ms:
        plugin: js
        source: .
        build-snaps:
          - node/22/stable
