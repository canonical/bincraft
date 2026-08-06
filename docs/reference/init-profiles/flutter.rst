.. meta::
    :description: Reference for the Flutter init profile, which bootstraps local Flutter packages discovered from pubspec.yaml manifests in the source tree.

.. _flutter-profile:

Flutter init profile
====================

The Flutter init profile bootstraps Bincraft projects that build sources written with Flutter.
It scans the source tree for ``pubspec.yaml`` files and generates one ``flutter`` part per detected package directory.

Background
----------

Flutter projects are described by ``pubspec.yaml`` files.
This profile shares the same pubspec helpers and template flow as the Dart profile,
switching only the plugin-specific fields at render time.

Parts for detected packages
---------------------------

For each detected package directory, the profile creates a ``flutter`` plugin-backed part whose ``source-subdir`` points at the package directory.
The part name is derived from the package name.
Nested package directories are skipped when their parent package has already been detected.

Part behavior
-------------

Each emitted part uses the ``flutter`` plugin.
During the build, this plugin runs ``flutter build linux --release``, copies the built bundle into
``/usr/lib/${CRAFT_ARCH_TRIPLET_BUILD_FOR}/${CRAFT_PART_NAME}``, and creates a top-level symlink to the built executable.

The generated project file also includes a bootstrap ``flutter`` part that initializes
the Flutter snap with ``flutter doctor`` before dependent parts run.

Naming behavior
---------------

Unlike the Dart profile, the generated project name is not prefixed with ``flutter-``.

Limitations
-----------

The Flutter init profile is intended to be a starting point. Its current limitations include:

- Only local packages already present in the source tree are considered.
- Linux artifact builds are the supported path for the Flutter plugin.
- Package discovery depends on valid ``pubspec.yaml`` files in each relevant directory.
