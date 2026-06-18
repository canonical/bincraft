.. meta::
    :description: Explanation about Bincraft's two different modes of operation. Bincraft by default makes bins, but in Sourcecraft mode can pack legacy sources.

.. _explanation-artifact-modes:

Artifact modes
==============

The default operation mode in Bincraft is for creating bins, and is called *Bincraft mode*.

A previous iteration of Bincraft, called Sourcecraft, built software artifacts with a different
structure. It built primarily through the source code of the project and all of its dependencies,
and was less rigid about the structure of the resulting package.

The transition from Sourcecraft to Bincraft is a significant redesign and breaking change.
In order to facilitate this transition, Bincraft supports Sourcecraft-style operation and
results, called Sourcecraft mode. This mode is temporary, and will be removed once existing
projects have been migrated.

There are significant differences between the two modes that require careful attention.

.. list-table::
   :header-rows: 1
   :widths: 50 50

   * - Bincraft mode
     - Sourcecraft mode
   * - Enabled when the project file is named ``bincraft.yaml``, or when there is no project file.
     - Enabled exclusively when the project file is called ``sourcecraft.yaml``.
   * - Generates files complying with Debian policy and the Filesystem Hierarchy Standard.
     - Has no defined file structure in the resulting artifact.
   * - Supports dependency declaration exclusively through bin slices or Debian packages.
     - Supports dependency declaration primarily through separate parts that employ plugins with
       the ``-use`` suffix.
   * - Supports filesystem paths and remote URLs for the ``source`` key.
     - Supports the ``sourcecraft:`` and ``bld:`` types for the ``source`` key.
   * - Has at the moment fewer supported plugins.
     - Supports a wider range of plugins.

This documentation includes sections that only apply to  Sourcecraft mode.
