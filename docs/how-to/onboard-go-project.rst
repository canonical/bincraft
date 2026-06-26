.. _how-to-onboard-go:

Onboard a Go project
====================

.. admonition:: Sourcecraft mode only

    This page describes features that are only available when using Bincraft in
    :ref:`Sourcecraft mode <explanation-artifact-modes>`, and when working with a
    ``sourcecraft.yaml`` project file.


The page describes the steps needed to onboard a Go project to the Source Store with the
help of the :ref:`go-profile`.


Initialize the project
----------------------

Start by cloning the Go sources and running ``bincraft init --profile=go``. The Go
profile will process the existing ``go.mod`` file and create parts of each dependency,
plus a part for the Go sources themselves.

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


Add parts for missing dependencies
----------------------------------

Because of the profile's :ref:`limitations <go-profile-limitations>`, the ``init``
command will display a list of dependencies that could not be processed by the Go
profile. For each of these dependencies:

* Add a new part that uses the Go Use plugin, in the style of the
  :ref:`dependency parts <go-profile-deps-parts>`;
* Include this new part's name in the main part's ``after`` keyword.

Repeat this process until all dependencies are accounted for.


Build the Bincraft project
-----------------------------

After all Go dependencies have a corresponding part in the project file, run
``bincraft build`` to verify that the project is able to build the Go sources with
the declared parts. If this step fails, examine the error and update the corresponding
part.


Onboard the dependencies
------------------------

Once the Bincraft project has been successfully built, it's time to update each
part that maps to a dependency so that its source comes from the Source Store
instead of its original remote source control repository. For each dependency, determine
whether it has previously been onboarded.

If the dependency already exists on the Source Store, update the corresponding part
so that the ``source`` and ``source-channel`` keys reflect this fact. To illustrate,
let's say that for our Chisel case the `github.com/klauspost/compress`_ Go module has
already been previously onboarded to the Source Store. All we have to do is update the
corresponding part to read:

.. code-block:: yaml
   :caption: bincraft.yaml of Chisel
   :emphasize-lines: 5,6

   parts:
     # (...)
     go-github-klauspost-compress:
       plugin: go-use
       source: sourcecraft:go-github-klauspost-compress # new
       source-channel: latest/edge                      # new

If the dependency does not exist on the Source Store, it needs to be onboarded,
following the process described on this page.


Onboard the sources
-------------------

Finally, after all the parts for the dependencies are pulling their sources from the
Source Store, we can onboard the Go sources themselves. Refer to the
:ref:`tutorial <tutorial-onboard-a-source>` for detailed instructions on how to do this.

.. _Chisel: https://github.com/canonical/chisel
.. _github.com/klauspost/Compress: https://github.com/klauspost/compress
