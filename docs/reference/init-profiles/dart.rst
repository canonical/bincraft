.. meta::
    :description: Reference for the Dart init profile, which bootstraps local Dart packages discovered from pubspec.yaml manifests in the source tree.

.. _dart-profile:

Dart init profile
=================

The Dart init profile bootstraps Bincraft projects that build sources written in the Dart language.
It scans the source tree for ``pubspec.yaml`` files and generates one ``dart`` part per detected package directory.

Background
----------

Dart projects are described by ``pubspec.yaml`` files. In the Source Store environment,
the init profile now limits itself to those manifests that are already present in the source tree.

Parts for detected packages
---------------------------

For each detected package directory, the profile creates a ``dart`` plugin-backed part whose ``source-subdir`` points at the package directory.
The part name is derived from the package name.
Nested packages are skipped, as they're assumed to be test fixtures or otherwise not intended for production use.

Part behavior
-------------

Each emitted part uses the ``dart`` plugin.
During the build, this plugin runs ``dart pub deps --json`` to determine the package name and version,
creates a target directory under ``/usr/share/src/pub/hosted/pub.dev/``, and copies the working source tree there.

Limitations
-----------

The Dart init profile is intended to be a starting point. Its current limitations include:

- Only local packages already present in the source tree are considered.
- Remote hosted dependencies are not analyzed or converted into parts.
- Package discovery depends on valid ``pubspec.yaml`` files in each relevant directory.
