.. _rust-profile:

Rust init profile
=================

.. admonition:: Sourcecraft mode only

    This page describes features that are only available when using Bincraft in
    :ref:`Sourcecraft mode <explanation-artifact-modes>`, and when working with a
    ``sourcecraft.yaml`` project file.

The Rust init profile bootstraps projects that have sources written in Rust. This
bootstrapping is done by parsing the output of :literalref:`cargo metadata
<https://doc.rust-lang.org/cargo/commands/cargo-metadata.html>` to create a :ref:`main
part <rust-profile-main-part>` for each Rust source and additional :ref:`parts
<rust-profile-deps-parts>` for each dependency.

Background
----------

Rust build tools try to access a `Cargo registry`_ (most commonly `crates.io`_)
to download project dependencies. However, attempts to access remote servers that are
outside of the Source Store infrastructure are automatically blocked, which means that
Rust sources can't be built with an external registry.

Local Cargo registry
~~~~~~~~~~~~~~~~~~~~

The Rust init profile creates parts that are published to local `Cargo registry`_,
With a local registry, you can communicate to Cargo tool that your project's
dependencies are available locally. Put simply, the process is:

1. Download the dependencies into a local directory. This set of dependencies includes
   both direct dependencies defined in ``Cargo.toml`` and the packages that *those*
   dependencies need.
2. Create a local directory to store the Cargo registry.
3. Copy the sources to the local registry.
4. Tell Rust to use the local registry.

.. _rust-profile-deps-parts:

Parts for project dependencies
------------------------------

For each dependency, the profile creates a part that uses the
:ref:`craft_parts_cargo_use_plugin`. Use of the plugin indicates that the part is
required to build the main part. If Bincraft can detect them, it configures the
sources for the parts with their original repository URL and source control version.

For example, running ``bincraft init --profile=rust`` on a directory containing the
source code for `oxidizr`_ will generate a project file that includes these parts:

.. code-block:: yaml
   :caption: bincraft.yaml of oxidizr

   parts:
     # ...
     newline-converter:
       source: https://github.com/spitfire05/rnc/tree/master/crates/newline-converter
       source-type: git
       source-tag: 0.3.0
       source-depth: 1
       plugin: cargo-use
     nu-ansi-term:
       source: https://github.com/nushell/nu-ansi-term
       source-type: git
       source-tag: 0.46.0
       source-depth: 1
       plugin: cargo-use
     once_cell:
       source: https://github.com/matklad/once_cell
       source-type: git
       source-tag: 1.20.3
       source-depth: 1
       plugin: cargo-use
     overload:
       source: https://github.com/danaugrs/overload
       source-type: git
       source-tag: 0.1.1
       source-depth: 1
       plugin: cargo-use
     # ...

If Bincraft can't find the original repository URLs, check whether the
dependencies fall under the known :ref:`rust-profile-limitations`.

.. _rust-profile-main-part:

Main project part
-----------------

The final part uses the standard :ref:`craft_parts_rust_plugin` so it can use
local registry that is automatically created for the dependencies' parts.
Continuing with the oxidizr example, the main ``oxidizr`` part is:

.. code-block:: yaml
   :caption: bincraft.yaml of oxidizr

   oxidizr:
    source: .
    plugin: rust
    build-packages:
      - cargo
      - rustc
    build-environment:
      - CARGO_NET_OFFLINE: 'true'
    after:
      - anstream
      - anstyle
      - anstyle-parse
      - anstyle-query
      # ...

In addition to listing ``cargo`` and ``rustc`` in the ``build-packages``` key,
to provide the Rust toolchain management during build-time,
this part also declares a build-environment with ``CARGO_NET_OFFLINE=true``.
Declaring this ensures that the part is built without any access to external
repositories or registries, which means that all Rust dependencies come from the parts
themselves.

.. _rust-profile-limitations:

Limitations
-----------

The Rust init profile is designed to give a starting point for building a Rust project.
It looks at the result of the ``cargo metadata`` command when assessing the project's
dependencies. It tries to retrieve the information about the repository that may
be used to build a certain ``crate``. It provides the user with a package version
that comes from the `Cargo registry`_.

The profile has a few limitations:

- There's no clear mapping between the ``crate`` version and the commit in the
  repository. It's very likely that the versioning in the repository differs from
  ``crate`` versioning. The most common mismatches occur when:

  - A package with the ``X.Y.Z`` version format is tagged as ``vX.Y.Z`` in its
    repository.
  - Tags in the repository are detached from the ``crate`` versioning.
  - The repository has no tags.

- Multiple crates (also known as `Cargo workspaces`_) may originate from a single
  repository. If that's the case, you must set ``source-subdir`` to build a certain
  ``crate``.
- Conditional dependencies aren't filtered out -- there is a ``target`` field in the
  `Cargo metadata`_ that may be used to limit package to the specific platform.
- Since this profile uses Cargo, only projects containing ``Cargo.toml`` files can be
  processed.


See also
--------

:ref:`how-to-onboard-rust` describes the process of leveraging the Rust init profile to
onboard a Rust project to the Source Store.

.. _oxidizr: https://github.com/jnsgruk/oxidizr
.. _crates.io: https://crates.io
.. _cargo metadata: https://doc.rust-lang.org/cargo/commands/cargo-metadata.html
.. _Cargo registry: https://doc.rust-lang.org/cargo/reference/registries.html
.. _Cargo workspaces: https://doc.rust-lang.org/cargo/reference/workspaces.html
