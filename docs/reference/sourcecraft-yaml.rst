.. _reference-sourcecraft-yaml:

sourcecraft.yaml
================

This reference describes the purpose, usage, and examples of all available keys in a
source's project file, ``sourcecraft.yaml``.


Top-level keys
--------------

The top-level keys declare the source's packaging information and the essential details
of how it builds.

Top-level details include the source's name, version, and description, alongside
operational values such as its supported architectures and build environment.

.. py:currentmodule:: sourcecraft.models

.. kitbash-field:: SourceProject name

.. kitbash-field:: SourceProject title

.. kitbash-field:: SourceProject summary

.. kitbash-field:: SourceProject description

.. kitbash-field:: SourceProject version

.. kitbash-field:: SourceProject base

.. kitbash-field:: SourceProject build_base

.. kitbash-field:: SourceProject source_code
    :override-type: str

.. kitbash-field:: SourceProject license

.. kitbash-field:: SourceProject contact
    :override-type: str | list[str]

.. kitbash-field:: SourceProject issues
    :override-type: str | list[str]

.. kitbash-field:: SourceProject adopt_info

.. kitbash-field:: SourceProject package_repositories
    :override-type: list[dict[str, Any]]


Platform keys
-------------

.. kitbash-field:: SourceProject platforms
    :override-type: dict[str, Platform]

.. py:currentmodule:: craft_application.models

.. kitbash-field:: Platform build_on
    :prepend-name: platforms.<platform-name>
    :override-type: str | list[str]

.. kitbash-field:: Platform build_for
    :prepend-name: platforms.<platform-name>
    :override-type: str | list[str]


Part keys
---------

The ``parts`` key and its values declare the source's parts and detail how they're
built.

.. py:currentmodule:: sourcecraft.models

.. kitbash-field:: SourceProject parts
    :override-type: dict[str, Part]

.. py:currentmodule:: craft_parts.parts

.. Main keys

.. kitbash-field:: PartSpec plugin
    :prepend-name: parts.<part-name>

.. kitbash-field:: PartSpec after
    :prepend-name: parts.<part-name>

.. kitbash-field:: PartSpec disable_parallel
    :prepend-name: parts.<part-name>

.. Pull step keys

.. kitbash-field:: PartSpec source
    :prepend-name: parts.<part-name>

.. kitbash-field:: PartSpec source_type
    :prepend-name: parts.<part-name>

.. kitbash-field:: PartSpec source_checksum
    :prepend-name: parts.<part-name>

.. kitbash-field:: PartSpec source_branch
    :prepend-name: parts.<part-name>

.. kitbash-field:: PartSpec source_tag
    :prepend-name: parts.<part-name>

.. kitbash-field:: PartSpec source_commit
    :prepend-name: parts.<part-name>

.. kitbash-field:: PartSpec source_depth
    :prepend-name: parts.<part-name>

.. kitbash-field:: PartSpec source_submodules
    :prepend-name: parts.<part-name>

.. kitbash-field:: PartSpec source_channel
    :prepend-name: parts.<part-name>

    If the source is pulled from the Source Store, this key declares the target track
    and channel, formatted as ``<track>/<channel>``.

    This key is only compatible with ``sourcecraft`` and ``bld`` sources.

    **Examples**

    .. code-block:: yaml

        source-channel: 0.24.0/edge

.. kitbash-field:: PartSpec source_subdir
    :prepend-name: parts.<part-name>

.. kitbash-field:: PartSpec override_pull
    :prepend-name: parts.<part-name>

.. Build step keys

.. kitbash-field:: PartSpec build_environment
    :prepend-name: parts.<part-name>

.. kitbash-field:: PartSpec build_packages
    :prepend-name: parts.<part-name>

.. kitbash-field:: PartSpec build_snaps
    :prepend-name: parts.<part-name>

.. kitbash-field:: PartSpec organize_files
    :prepend-name: parts.<part-name>

.. kitbash-field:: PartSpec override_build
    :prepend-name: parts.<part-name>

.. Stage step keys

.. kitbash-field:: PartSpec stage_files
    :prepend-name: parts.<part-name>
    :override-type: list[str]

.. kitbash-field:: PartSpec stage_packages
    :prepend-name: parts.<part-name>

.. kitbash-field:: PartSpec stage_snaps
    :prepend-name: parts.<part-name>

.. kitbash-field:: PartSpec override_stage
    :prepend-name: parts.<part-name>

.. Prime step keys

.. kitbash-field:: PartSpec prime_files
    :prepend-name: parts.<part-name>
    :override-type: list[str]

.. kitbash-field:: PartSpec override_prime
    :prepend-name: parts.<part-name>

.. Permission keys

.. kitbash-field:: PartSpec permissions
    :prepend-name: parts.<part-name>

.. py:currentmodule:: craft_parts.permissions

.. kitbash-field:: Permissions path
    :prepend-name: parts.<part-name>.permissions.<permission>

.. kitbash-field:: Permissions owner
    :prepend-name: parts.<part-name>.permissions.<permission>

.. kitbash-field:: Permissions group
    :prepend-name: parts.<part-name>.permissions.<permission>

.. kitbash-field:: Permissions mode
    :prepend-name: parts.<part-name>.permissions.<permission>
