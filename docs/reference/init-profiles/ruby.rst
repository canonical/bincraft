.. meta::
    :description: Reference for the Ruby init profile, which speeds up onboarding Ruby-based projects.

.. _reference-ruby-init-profile:

Ruby init profile
=================

.. admonition:: Sourcecraft mode only

    This page describes features that are only available when using Bincraft in
    :ref:`Sourcecraft mode <explanation-artifact-modes>`, and when working with a
    ``sourcecraft.yaml`` project file.

The Ruby init profile bootstraps projects that have sources written in Ruby. This
bootstrapping is done by parsing either `Gemfile`_ or `Gemfile.lock`_ to create
a Ruby part for each direct and indirect dependency.

Background
----------

RubyGems and Bundler try to access one or more remote package
repositories, most commonly `rubygems.org`_, to download project dependencies.
However, attempts to access remote servers that are outside of the Source
Store infrastructure are automatically blocked, which means that Ruby sources
can't be built with an external gem repository.

.. _reference-ruby-init-profile-parts-project-dependencies:

Parts for project dependencies
------------------------------

For each dependency, the profile creates a part that uses the
:ref:`craft_parts_ruby_plugin`. If Bincraft can detect them, it configures the
sources for the parts with their original repository URL and source control version.

For example, running ``bincraft init --profile=ruby`` on a directory containing the
source code for `Sinatra`_ will generate a project file that includes these parts:

.. code-block:: yaml
   :caption: bincraft.yaml of Sinatra

   parts:
     # ...
     fiber-storage:
       plugin: ruby
       source: https://github.com/ioquatix/fiber-storage.git
       source-tag: v1.0.1
       source-type: git
       source-depth: 1
       build-attributes:
         - self-contained
     fiber-local:
       plugin: ruby
       source: https://github.com/socketry/fiber-local.git
       source-tag: v1.1.0
       source-type: git
       source-depth: 1
       build-attributes:
         - self-contained
       after:
         - fiber-storage
     console:
       plugin: ruby
       source: https://socketry.github.io/console
       source-tag: v1.34.2
       source-type: git
       source-depth: 1
       build-attributes:
         - self-contained
       after:
         - fiber-annotation
         - fiber-local
         - json
     # ...

If Bincraft can't find the original repository URLs, check whether the
dependencies fall under the known :ref:`reference-ruby-init-profile-limitations`.

.. _reference-ruby-init-profile-main-part:

Main project part
-----------------

The final part uses the ``ruby-use-bundler`` feature of the Ruby plugin so
that it will execute any additional setup actions in addition to installing
the gems built in the earlier parts.
Continuing with the Sinatra example, the main ``sinatra`` part is:

.. code-block:: yaml
   :caption: bincraft.yaml of sinatra

   sinatra:
    plugin: ruby
    source: .
    ruby-use-bundler: 'true'
    build-packages:
      - ruby
      - ruby-bundler
    build-attributes:
      - self-contained
    after:
      - minitest
      - asciidoctor
      - builder
      - childprocess
      # ...

The combination of the ``self-contained`` build attribute with the
``ruby-use-bundler`` key makes the plugin invoke ``bundler`` with the
``--local`` flag. Using this ensures that the part is built without any access
to external gem repositories, which means that all dependencies come from
the parts themselves.

.. _reference-ruby-init-profile-limitations:

Limitations
-----------

The Ruby init profile is designed to give a starting point for building a Ruby
project. It either parses dependencies out of a ``Gemfile.lock`` file if
present, or uses Bundler's dependency resolution logic to generate a list
of packages from a ``Gemfile``. It tries to retrieve the information from the
gem repository that may be used to build each gem.

The profile has a few limitations:

- Since this profile uses Bundler, only projects containing ``Gemfile``,
  ``gems.rb``, ``Gemfile.lock``, or ``gems.locked`` files can be processed.

- There's no clear mapping between the gem version and the commit in the
  repository. It's very likely that the versioning in the repository differs from
  gem versioning. The most common mismatches occur when:

  - A package with the ``X.Y.Z`` version format is tagged as ``vX.Y.Z`` in its
    repository.
  - Tags in the repository are detached from the gem versioning.
  - The repository has no tags.


.. _rubygems.org: https://rubygems.org
.. _Sinatra: https://github.com/sinatra/sinatra
.. _Gemfile: https://bundler.io/guides/gemfile.html
.. _Gemfile.lock: https://bundler.io/guides/using_bundler_in_applications.html#gemfilelock
