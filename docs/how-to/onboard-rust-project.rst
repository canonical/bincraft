.. _how-to-onboard-rust:

Onboard a Rust project
======================

.. admonition:: Sourcecraft mode only

    This page describes features that are only available when using Bincraft in
    :ref:`Sourcecraft mode <explanation-artifact-modes>`, and when working with a
    ``sourcecraft.yaml`` project file.

The page describes the steps needed to onboard a Rust project to the Source Store
with the help of the :ref:`rust-profile`.


Initialize the project
----------------------

Start by cloning the Rust sources and running ``bincraft init --profile=rust``. The
Rust profile will process the existing project using Cargo and create parts of each
dependency, plus a part for the project Rust sources themselves.

For example, running ``bincraft init --profile=rust`` on a directory containing the
source code for `oxidizr`_ will generate a project file that includes these parts:

.. code-block:: yaml
   :caption: bincraft.yaml of oxidizr

   parts:
     # (...)
     newline-converter:
       plugin: cargo-use
       source: https://github.com/spitfire05/rnc/tree/master/crates/newline-converter
       source-type: git
       source-tag: 0.3.0
       source-depth: 1
     nu-ansi-term:
       plugin: cargo-use
       source: https://github.com/nushell/nu-ansi-term
       source-type: git
       source-tag: 0.46.0
       source-depth: 1
     once_cell:
       plugin: cargo-use
       source: https://github.com/matklad/once_cell
       source-type: git
       source-tag: 1.20.3
       source-depth: 1
     overload:
       plugin: cargo-use
       source: https://github.com/danaugrs/overload
       source-type: git
       source-tag: 0.1.1
       source-depth: 1
     # (...)


Update parts for dependencies
-----------------------------

Because of the profile's :ref:`limitations <rust-profile-limitations>`, the ``init``
command will provide you with the best effort approximation of all the dependencies
that have to be onboarded. Unfortunately, due to the nature of Rust project,
they rely on the `Cargo registry`_ (most commonly `crates.io`_) and there is no
direct mapping between the version of the ``crate`` and the source commit.
Due to this, it will require manual interaction from the user.

For each of these dependencies:

#. Try pulling the sources using ``bincraft pull``.
#. Remove parts that are irrelevant for your target platform (e.g. Windows
   dependencies).
#. Check which part is failing to be pulled.
#. Search the source repository to find a ``source-tag``
   or ``source-commit`` that corresponds to the version that is required.

Some of the most common adjustments that might be required include:

* Adding the ``v`` prefix to the ``source-tag``

.. code-block:: yaml
   :caption: once_cell dependency of oxidizr
   :emphasize-lines: 6

   parts:
     # (...)
     once_cell:
       source: https://github.com/matklad/once_cell
       source-type: git
       source-tag: v1.21.3
       source-depth: 1
       plugin: cargo-use

* Changing the ``source-tag`` entirely

.. code-block:: yaml
   :caption: anstyle-parse dependency of oxidizr
   :emphasize-lines: 6

   parts:
     # (...)
     anstyle-parse:
       source: https://github.com/rust-cli/anstyle.git
       source-type: git
       source-tag: v1.0.10
       source-subdir: crates/anstyle-parse
       source-depth: 1
       plugin: cargo-use


* Changing the ``source-tag`` to a ``source-commit`` that corresponds with
  given release

.. code-block:: yaml
   :caption: heck dependency of oxidizr
   :emphasize-lines: 6

   parts:
     # (...)
     heck:
       source: https://github.com/withoutboats/heck
       source-type: git
       source-commit: "07069332"
       source-depth: 1
       plugin: cargo-use


* Adding the ``source-subdir`` to the part, if dependency is a part of tha e
  `Cargo workspace`_

.. code-block:: yaml
   :caption: anstyle-parse dependency of oxidizr
   :emphasize-lines: 7

   parts:
     # (...)
     anstyle-parse:
       source: https://github.com/rust-cli/anstyle.git
       source-type: git
       source-tag: v1.0.10
       source-subdir: crates/anstyle-parse
       source-depth: 1
       plugin: cargo-use


Repeat this process until all dependencies can be correctly pulled.


Build the Bincraft project
-----------------------------

After all Rust dependencies have a corresponding part in the project file, run
``bincraft build`` to verify that the project is able to build the Rust sources with
the declared parts. If this step fails, examine the error and update the corresponding
part.


Onboard the dependencies
------------------------

Once the Bincraft project has been successfully built, it's time to update each
part that maps to a dependency so that its source comes from the Source Store
instead of its original remote source control repository.

For each dependency, determine whether it has previously been onboarded. Use `Bld`_ to
check for existing binaries on the Source Store:

.. code-block:: bash

    bld find <package>

If the dependency already exists on the Source Store, update the corresponding part so
that the ``source`` and ``source-channel`` keys point to it. For our oxidizr example,
let's say that the `cfg-if`_ Rust crate is onboarded under the name
librust-cfg-if. In that case, you would update the corresponding part to read:

.. code-block:: yaml
   :caption: bincraft.yaml of oxidizr
   :emphasize-lines: 4,5

   parts:
     # (...)
     cfg-if:
       source: sourcecraft:librust-cfg-if
       source-channel: latest/edge
       plugin: cargo-use

If the dependency doesn't exist on the Source Store, you must onboard it, following the
process described on this page.


Onboard the sources
-------------------

Finally, after all the parts for the dependencies are pulling their sources from the
Source Store, we can onboard the Rust sources themselves. Refer to the
:ref:`tutorial <tutorial-onboard-a-source>` for detailed instructions on how to do this.

.. _Bld: https://canonical-bld.readthedocs-hosted.com/en/latest/index.html
.. _oxidizr: https://github.com/jnsgruk/oxidizr
.. _cfg-if:  https://github.com/alexcrichton/cfg-if
.. _crates.io: https://crates.io
.. _Cargo registry: https://doc.rust-lang.org/cargo/reference/registries.html
.. _Cargo workspace: https://doc.rust-lang.org/cargo/reference/workspaces.html
