.. meta::
    :description: Reference for the Gradle init profile, which bootstraps the onboarding
        of projects that use Gradle Build Tool.

.. _reference-gradle-init-profile:

Gradle init profile
===================

.. admonition:: Sourcecraft mode only

    This page describes features that are only available when using Bincraft in
    :ref:`Sourcecraft mode <explanation-artifact-modes>`, and when working with a
    ``sourcecraft.yaml`` project file.

The Gradle init profile bootstraps Bincraft projects that build sources written in
Java using the Gradle build system. This bootstrapping is done by processing the
project's dependencies and creating :ref:`an individual part
<gradle-profile-deps-parts>` for each dependency, plus
:ref:`a main part <gradle-profile-main-part>` for the Java sources themselves.

Background
----------

Gradle makes use of remote source control and package repositories to obtain the
dependencies for a given project. However, attempts to access remote servers that are
outside of the Source Store infrastructure are automatically blocked, which means that
Java sources can't build with standard Gradle.

Maven repositories
------------------

The Gradle init profile creates parts that are published to a local Maven repository.
With a local repository, you can communicate to Gradle that your project's dependencies
are available locally. Put simply, this process is:

#. Download the dependencies into a local directory. This set of dependencies includes
   both direct dependencies defined in :file:`build.gradle` and the packages *those*
   dependencies need.
#. Create a local directory to store the Maven repository.
#. Publish the sources to the local repository.
#. Tell Gradle to use the local repository.

.. _gradle-profile-deps-parts:

Parts for project dependencies
------------------------------

For each dependency, the profile creates a part that uses the Gradle plugin with
the ``self-contained`` build attribute and the ``gradle-task`` key set to "publish".
If Bincraft can detect them, it configures the sources for the parts with their original
repository URL and source control version.

For example, running ``bincraft init --profile=gradle`` inside a Gradle project
will generate a project file that includes parts like:

.. code-block:: yaml
    :caption: bincraft.yaml

    parts:
      # (...)
      org-apache-commons-commons-text-1-11-0:
        source: https://gitbox.apache.org/repos/asf/commons-text
        source-type: git
        source-tag: 1.11.0
        plugin: gradle
        gradle-task: publish
        build-attributes:
          - self-contained

If Bincraft can't find the original repository URLs, check whether the dependencies
fall under the :ref:`known limitations <gradle-profile-limitations>`.

The profile generates dependency parts using the Gradle plugin by default. If a
dependency is a Maven project, meaning it has a ``pom.xml`` file, it must instead use
the ``maven-use`` plugin. The plugin publishes artifacts to the local Maven repository
so that subsequent parts can consume them.

.. _gradle-profile-main-part:

Main project part
-----------------

The main project part is almost identical to the dependency parts:

.. code-block:: yaml
    :caption: bincraft.yaml main part

    com-example-my-project-1-0-0:
        source: .
        plugin: gradle
        build-packages:
          - default-jdk
        build-snaps:
          - gradle
        build-attributes:
          - self-contained
        after:
          - org-apache-commons-commons-text-1-11-0

The main part also declares the ``self-contained`` build attribute
to use the local Maven repository mechanism, but does not
add ``gradle-task: publish``. It also includes the
Gradle snap and the default JDK for the build base.

.. _gradle-profile-self-contained:

Self-contained mode
-------------------

Parts with the ``self-contained`` build attribute run Gradle in offline mode.
This means:

- Gradle runs with the ``--offline`` flag and cannot download dependencies from
  remote repositories.
- The Gradle wrapper (``gradlew``) is ignored, if it exists.
- An init script configures Gradle to resolve dependencies only from the local
  Maven repository populated by earlier dependency parts.
- When ``gradle-task`` is set to ``publish``, artifacts are published to the local
  Maven repository for other parts to consume.

.. _gradle-profile-limitations:

Limitations
-----------

The Gradle init profile is designed to give a starting point for building a Gradle
project. It runs a custom Gradle task to assess the project's dependencies.

The profile has limitations:

- There's no clear mapping between a project version and the commit or tag in its
  source repository, so it's very likely that the versioning in the repository differs.
  Mismatches in versioning for the plugin commonly occur when:

  - A dependency with the ``X.Y.Z`` version format is tagged as ``vX.Y.Z`` in its
    repository.

  - Tags in the repository are detached from the project versioning.

  - The repository has no tags.

  - The dependency comes from a larger repository with submodule projects. In this
    case, the top-level project must be declared as a part and all submodules will
    be built and included as well.

- Since this profile uses Gradle, only projects containing a :file:`build.gradle` file can be
  processed.

- Dependencies that are Maven projects won't build with the Gradle plugin. These must be
  changed to use the ``maven-use`` plugin as described in :ref:`gradle-profile-deps-parts`.
