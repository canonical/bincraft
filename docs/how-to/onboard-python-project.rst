.. _how-to-onboard-python:

Onboard a Python project
========================

.. admonition:: Sourcecraft mode only

    This page describes features that are only available when using Bincraft in
    :ref:`Sourcecraft mode <explanation-artifact-modes>`, and when working with a
    ``sourcecraft.yaml`` project file.

This page describes the steps needed to onboard a Python project to the Source Store
with the help of the :ref:`python-profile`.


Initialize the project
----------------------

Start by cloning the Python sources and running ``bincraft init --profile=python``.
The Python profile will process the existing Python project and create parts for the
build dependencies, the runtime dependencies, and for the Python sources themselves.

For example, running ``bincraft init --profile=python`` on a directory containing the
source code for `Craft CLI`_ will generate a project file that includes these parts:

.. code-block:: yaml
   :caption: bincraft.yaml of Craft CLI

   parts:
     # (...)
     typing-extensions:
       after:
         - build-deps
       plugin: python
       python-packages: []
       source: https://github.com/python/typing_extensions
       source-type: git
       source-tag: 4.13.1
       build-environment:
         - PIP_NO_INDEX: "1"
         - PIP_NO_BUILD_ISOLATION: "0"
         - PYTHONPATH: ${CRAFT_STAGE}/lib/python3.12/site-packages/
       stage:
         - -bin/activate*
         - -bin/pip
         - -bin/pip3*
         - -bin/python*
         - -lib/python3.12/site-packages/pip/
         - -lib/python3.12/site-packages/pip-*dist-info/
         - -pyvenv.cfg
     jinja2:
       after:
         - markupsafe
       plugin: python
       python-packages: []
       source: https://github.com/pallets/jinja/
       source-type: git
       source-tag: 3.1.6
       build-environment:
         - PIP_NO_INDEX: "1"
         - PIP_NO_BUILD_ISOLATION: "0"
         - PYTHONPATH: ${CRAFT_STAGE}/lib/python3.12/site-packages/
       stage:
         - -bin/activate*
         - -bin/pip
         - -bin/pip3*
         - -bin/python*
         - -lib/python3.12/site-packages/pip/
         - -lib/python3.12/site-packages/pip-*dist-info/
         - -pyvenv.cfg
     # (...)


As described on the profile's :ref:`documentation <python-profile>`, the ``parts`` key
will include parts for build-time dependencies and parts for runtime dependencies. For
the Craft CLI project, the full list looks like this:

.. _python-all-parts:

.. code-block:: yaml
   :caption: all parts for Craft CLI
   :emphasize-lines: 11

   parts:
     setuptools:
     flit-core:
     packaging:
     pathspec:
     setuptools-scm:
     pluggy:
     trove-classifiers:
     hatchling:
     hatch-vcs:
     build-deps:
     markupsafe:
     overrides:
     platformdirs:
     typing-extensions:
     jinja2:
     craft-cli:


The ``build-deps`` part acts as a "signpost": the parts that are needed during the
build come before it, and the parts that are needed at runtime come after it.


Build the Bincraft project
-----------------------------

Run ``bincraft build`` to verify that Bincraft is able to build the Python sources
with the declared parts. If this step fails, examine the error and update the
corresponding part. Keep in mind the existing
:ref:`limitations <python-profile-limitations>` of the profile.


Remove unnecessary build-time dependencies
------------------------------------------

Since the profile adds parts for
:ref:`common build-time dependencies <python-profile-build-parts>`, it's likely that
some of them aren't needed. One-by-one, remove the unnecessary parts from the project
file and then verify that ``bincraft build`` still works. You can use the
:ref:`build-deps <python-all-parts>` part to identify the parts that are build-time
only.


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
that the ``source`` and ``source-channel`` keys point to it. For our Craft CLI example,
let's say that the `Jinja2`_ dependency is onboarded under the name jinja2. In that
case, you would update the corresponding part to read:

.. code-block:: yaml
   :caption: bincraft.yaml of Craft CLI
   :emphasize-lines: 8,9

   parts:
     # (...)
    jinja2:
      after:
        - markupsafe
      plugin: python
      python-packages: []
      source: sourcecraft:jinja2
      source-channel: latest/edge
      build-environment:
        - PIP_NO_INDEX: "1"
        - PIP_NO_BUILD_ISOLATION: "0"
        - PYTHONPATH: ${CRAFT_STAGE}/lib/python3.12/site-packages/
      stage:
        - -bin/activate*
        - -bin/pip
        - -bin/pip3*
        - -bin/python*
        - -lib/python3.12/site-packages/pip/
        - -lib/python3.12/site-packages/pip-*dist-info/
        - -pyvenv.cfg

The source's binary can also be pulled directly, assuming it exists on the Source Store.
This allows the binary's contents to be staged without having to build it from source.
To pull the binary of the `Jinja2`_ dependency from the previous example, you would
instead update the part definition to read:

.. code-block:: yaml
    :caption: bincraft.yaml of Craft CLI

    jinja2:
      after:
        - markupsafe
      plugin: dump
      source: bld:jinja2
      source-channel: latest/edge
      stage:
        - lib/python3.12/site-packages/jinja2

.. admonition:: Experimental feature
    :class: important

    The consumption of binary artifacts with Bld is experimental and may not be
    compatible with certain projects or packages.

To see which approach is more appropriate for your project, refer to
:ref:`how-to-pull-dependencies-store`.

If the dependency doesn't exist on the Source Store, you must onboard it, following the
process described on this page.


Onboard the sources
-------------------

Finally, after all the parts for the dependencies are pulling their sources from the
Source Store, we can onboard the Python sources themselves. Refer to the
:ref:`tutorial <tutorial-onboard-a-source>` for detailed instructions on how to do this.

.. _Bld: https://canonical-bld.readthedocs-hosted.com/en/latest/index.html
.. _Craft CLI: https://github.com/canonical/craft-cli
.. _Jinja2: https://jinja.palletsprojects.com/en/stable/
