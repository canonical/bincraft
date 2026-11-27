.. meta::
    :description: Reference for parts built with the Ruby plugin. See how gems are installed to filesystem hierarchy paths and how gemspec executables become commands.

.. _ruby_plugin:

Ruby plugin
===========

The Ruby plugin builds `gems <https://rubygems.org/>`_ into bins.

The plugin packages the part's gemspec with ``gem build`` and installs it with
``gem install --local`` into ``/usr/share/rubygems-integration/all``, where the
distribution's RubyGems looks for gems. The gem's files are installed under
``gems/<name>-<version>`` and its generated gemspec under ``specifications``.
Executables declared in the gemspec are installed as RubyGems stubs in
``/usr/bin/``.

Dependencies are never bundled. During the build, ``gem install --local``
resolves runtime dependencies from gems already in the build environment:
either in the distribution's gem directories or staged by parts listed in
``after``. Missing dependencies fail the build rather than being fetched. At runtime,
dependencies are expected in ``/usr/share/rubygems-integration/all``, provided
by their own bins.


Executables
-----------

RubyGems generates a stub in ``/usr/bin/`` for each executable listed in the
gemspec. The stub activates the gem and loads the script from the gem's
directory. Its shebang is rewritten to ``#!/usr/bin/ruby`` so it does not
depend on the versioned interpreter from the build environment.

The executable bit is stripped from all files in the gem's directory.


Limitations
-----------

- The source root must contain exactly one ``.gemspec`` file, or the build
  fails.
- Gems with native extensions are not supported and fail the build.


Keywords
--------

This plugin has no unique keys.


Dependencies
------------

The plugin does not install the Ruby toolchain. Declare it in the part's
``build-packages`` key:

.. code-block:: yaml

    parts:
      my-gem:
        plugin: ruby
        source: .
        build-packages:
          - ruby


Example
-------

This example builds a library gem and a command-line gem that depends on it.
The ``after`` key ensures the library is staged before the command-line gem is
built so its dependency can be resolved:

.. code-block:: yaml

    parts:
      greeter-dep:
        plugin: ruby
        source: greeter-dep
        build-packages:
          - ruby
      greeter:
        plugin: ruby
        source: greeter
        build-packages:
          - ruby
        after:
          - greeter-dep
