.. meta::
    :description: Reference for parts built with the JS plugin. See how npm packages are installed to FHS paths and how bin entries become commands.

.. _js_plugin:

JS plugin
=========

The JS plugin builds `npm <https://www.npmjs.com/>`_ packages into bins.

The plugin installs the package's published file set — what ``npm pack``
produces — to ``/usr/share/nodejs/<name>``, where ``<name>`` is the npm
package name, including any scope. Commands declared in the package's
``bin`` field become wrapper scripts in ``/usr/bin``.

Dependencies are never bundled: the payload contains no ``node_modules``,
and registry access is blocked during the build. At runtime, dependencies
are expected to be present under ``/usr/share/nodejs``, provided by the
bins of those packages.


Keywords
--------

This plugin uses the common
:external+craft-parts:ref:`plugin <reference-part-properties-plugin>` and
:external+craft-parts:ref:`source <reference-part-properties-source>`
keywords. It has no keywords of its own.


Dependencies
------------

The plugin does not provision the Node.js toolchain. Declare ``node`` and
``npm`` in the project file, for example with ``build-snaps``:

.. code-block:: yaml

    parts:
      my-package:
        plugin: js
        source: .
        build-snaps:
          - node/22/stable


Example
-------

.. code-block:: yaml

    parts:
      ms:
        plugin: js
        source: .
