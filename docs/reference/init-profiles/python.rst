.. _python-profile:

Python init profile
===================

.. admonition:: Sourcecraft mode only

    This page describes features that are only available when using Bincraft in
    :ref:`Sourcecraft mode <explanation-artifact-modes>`, and when working with a
    ``sourcecraft.yaml`` project file.

The Python init profile bootstraps Bincraft projects that build sources written in
the Python programming language. This bootstrapping is done by processing the sources'
runtime dependencies and creating
:ref:`an individual part <python-profile-deps-parts>` for each dependency the project
has, plus :ref:`parts for build-time dependencies <python-profile-build-parts>` and a
:ref:`part for the Python sources themselves <python-profile-main-part>`.

Background
----------

Python packaging tools like `Pip`_ and `uv`_ make use of package registries to obtain
the dependencies for a given project. However, attempts to access remote servers that
are outside of the Source Store infrastructure are automatically blocked, which means
that the processing of Python sources can't access these registries.

.. _python-profile-build-parts:

Parts for build dependencies
----------------------------

The init profile declares a set of parts for Python packages that are typically only
needed during the build and installation of packages. This set includes parts for
`Setuptools`_ and build backends like `flit-core`_ and `hatchling`_. Not all packages
will require *all* of these build dependencies, but the majority will need at least
Setuptools. Therefore, the Setuptools part always comes first:

.. code-block:: yaml
   :caption: part declaration for Setuptools.

   setuptools:
     plugin: python
     python-packages: []
     source: https://github.com/pypa/setuptools
     source-type: git
     source-tag: v78.1.0
     build-environment:
       - PIP_NO_INDEX: "1"
       - PYTHONPATH: ${CRAFT_STAGE}/lib/python3.12/site-packages/
     stage:
       - -bin/activate*
       - -bin/pip
       - -bin/pip3*
       - -bin/python*
       - -lib/python3.12/site-packages/pip/
       - -lib/python3.12/site-packages/pip-*dist-info/
       - -pyvenv.cfg
     prime:
       - -*

Remarks:

- The ``python-packages`` key is set to an empty list because the default behavior of
  the ``python`` plugin is to install packages like Setuptools and Wheel. Since we're
  including all of our dependencies ourselves, we don't need this default behavior.
- The ``PIP_NO_INDEX`` environment variable ensures that Pip will not try to access
  the default PyPI registry, since this access is prohibited.
- The ``python`` plugin works by creating a virtual environment and installing the
  part's sources in it. All we need from the ``setuptools`` part is the contents of
  the Setuptools package, so we filter out the files related to the virtual environment
  itself via the ``stage`` key.
- Because this is a package that is only needed during the build, the ``prime`` key
  prunes the actual Setuptools code out of the packed payload.

The other parts that are necessary only at build-time have a similar, but slightly
different, structure. For example:

.. code-block:: yaml
   :caption: part declaration for flit-core.

   flit-core:
     after:
       - setuptools
     plugin: python
     python-packages: []
     source: https://github.com/pypa/flit
     source-type: git
     source-tag: 3.12.0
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
     prime:
       - -*
     source-subdir: flit_core

Remarks:

- The ``PIP_NO_BUILD_ISOLATION`` and the ``PYTHONPATH`` environment variables allow Pip
  to make use of the previously-installed packages when building flit-core.

An extra "marker" part called ``build-deps`` is added as a way to distinguish between
build-time and runtime parts; all runtime parts come ``after`` the ``build-deps`` part,
and the ``build-deps`` part itself comes ``after`` the build-time parts.

.. _python-profile-deps-parts:

Parts for runtime dependencies
------------------------------

The parts for the packages that the sources require at runtime are all built in a
similar manner. For example:

.. code-block:: yaml
   :caption: part declaration for .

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

Remarks:

- Since this part will be needed at runtime, all of its built artifacts are primed.
- The ``after`` key ensures that the package's own dependencies, in this case the
  MarkupSafe package, are built and installed before building it. This is both
  necessary and useful -- if the dependencies are not met, Pip will complain and the
  build will fail, indicating that something is wrong with the parts declaration.

.. _python-profile-main-part:

Part for the main sources
-------------------------

The final part is almost identical to the parts for the runtime dependencies:

.. code-block:: yaml
   :caption: part declaration for the main sources

   craft-cli:
     after:
       - jinja2
       - overrides
       - platformdirs
       - typing-extensions
     plugin: python
     python-packages: []
     source: .
     build-environment:
       - PIP_NO_INDEX: "1"
       - PIP_NO_BUILD_ISOLATION: "0"
       - PYTHONPATH: ${CRAFT_STAGE}/lib/python3.12/site-packages/

Remarks:

- Instead of pointing to remote sources, the ``source`` key points to the local
  directory containing the ``bincraft.yaml`` project file.
- The init profile ensures that this part is the last one built through the ``after``
  key: everything else needs to be built before this part can be processed.
- Since this is the final part being built, all of its contents are staged to be
  included in the final payload.

.. _python-profile-limitations:

Limitations
-----------

The Python init profile gives a starting point for building a Python project, but it is
not meant to be "bulletproof" in its description of the sources. The profile's
limitations include:

- The environment where ``bincraft init --profile=python`` is executed must have a
  Python interpreter capable of creating virtual environments.
- Only projects where ``pip install .`` succeeds are supported.
- Requirements files and extras are not supported.
- Build tools that are also required at runtime need to be manually adjusted. For
  example, if a project requires Setuptools at runtime then the ``prime`` declaration
  excluding those sources must be removed.
- A dependency's version is assumed to match a Git tag directly. If it doesn't, the
  corresponding ``source-tag`` key must be adjusted manually.
- The profile attempts to discover the URL for a dependency's source code through its
  metadata. If this is not possible, the placeholder
  ``fixme-unable-to-parse-source`` text is used for the ``source`` key to indicate
  that the address must be provided manually.

See also
--------

:ref:`how-to-onboard-python` describes the process of leveraging the Python init profile
to onboard a Python project to the Source Store.

.. _flit-core: https://flit.pypa.io/en/stable/
.. _hatchling: https://hatch.pypa.io/latest/
.. _Pip: https://pip.pypa.io/en/stable/
.. _Setuptools: https://setuptools.pypa.io/en/latest/
.. _uv: https://docs.astral.sh/uv/
