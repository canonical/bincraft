.. _maven-profile:

Maven init profile
==================

.. admonition:: Sourcecraft mode only

    This page describes features that are only available when using Bincraft in
    :ref:`Sourcecraft mode <explanation-artifact-modes>`, and when working with a
    ``sourcecraft.yaml`` project file.

The Maven init profile bootstraps Bincraft projects that build sources written in
Java using the Maven build system. This bootstrapping is done by processing the
sources' :file:`pom.xml` file and creating :ref:`an individual part
<maven-profile-deps-parts>` for each dependency that the Maven project has, plus
:ref:`a main part <maven-profile-main-part>` for the Java sources themselves.

Background
----------

Maven makes use of remote source control and package repositories to obtain the
dependencies for a given project. However, attempts to access remote servers that are
outside of the Source Store infrastructure are automatically blocked, which means that
Java sources can't build with standard Maven.

Maven repositories
------------------

The Maven init profile creates parts that are published to a local Maven repository.
With a local repository, you can communicate to Maven that your project's dependencies
are available locally. Put simply, this process is:

#. Download the dependencies into a local directory. This set of dependencies includes
   both direct dependencies defined in :file:`pom.xml` and the packages *those*
   dependencies need.
#. Create a local directory to store the Maven repository.
#. Copy the sources to the local repository.
#. Tell Maven to use the local repository.

.. _maven-profile-deps-parts:

Parts for project dependencies
------------------------------

For each dependency, the profile creates a part that selects the Maven Use plugin with
the ``self-contained`` build attribute. By picking the Maven Use plugin, the part
indicates that it's a requirement of the project's main part. If Bincraft can
detect them, it configures the sources for the parts with their original repository URL
and source control version.

For example, running ``bincraft init --profile=maven`` on a directory including the
source code for `joda-time`_ will generate a project file that includes these parts:

.. code-block:: yaml
    :caption: bincraft.yaml of joda-time

    parts:
      # (...)
      java-joda-convert:
        source: https://github.com/JodaOrg/joda-convert
        source-type: git
        source-tag: 1.9.2
        plugin: maven-use
        build-attributes:
          - self-contained
      java-junit:
        source: http://junit.cvs.sourceforge.net/junit/
        source-type: git
        source-tag: 3.8.2
        plugin: maven-use
        build-attributes:
          - self-contained

If Bincraft can't find the original repository URLs, check whether the dependencies
fall under the known :ref:`maven-profile-limitations`.

.. _maven-profile-main-part:

Main project part
-----------------

The main part is the last part, and uses the standard :ref:`craft_parts_maven_plugin`
so it can share the repository that's automatically created for the dependency parts.
Continuing with the joda-time example, the last part, ``java-joda-time``, looks like
this:

.. code-block:: yaml
    :caption: bincraft.yaml of joda-time

    java-joda-time:
        source: .
        plugin: maven
        build-packages:
          - default-jdk
          - maven
          - libmaven-resources-plugin-java
          - libmaven-compiler-plugin-java
          - libmaven-jar-plugin-java
          - libmaven-install-plugin-java
          - libmaven-deploy-plugin-java
          - libmaven-shade-plugin-java
          - libmaven-source-plugin-java
          - libmaven-javadoc-plugin-java
          - libsurefire-java
        build-attributes:
          - self-contained
        after:
          - java-joda-convert
          - java-junit

This main part does several things. First, it declares the ``self-contained`` build
attribute just like the dependency parts to use the local Maven repository mechanism.
Then, it includes several common needed packages that projects with Maven need for
building, plus the default JDK for the build base.

.. _maven-profile-limitations:

Limitations
-----------

The Maven init profile is designed to give a starting point for building a Maven
project. It views the result of the ``mvn dependency:tree`` command when assessing the
project's dependencies. Each generated part has the ``self-contained`` build attribute
set to true, which affects the behavior of the Maven Use plugin. With this attribute
set, it is not entirely guaranteed which version of a dependency gets used.

Since it is not possible to use version ranges when specifying a dependency in Maven,
an effort is instead made to use the best version actually available. This means that
dependencies may use a different version than the one you declared. If you see this
behavior, make sure that the desired version is available on disk.

Some other limitations include:

- There's no clear mapping between a Maven project version and the commit or tag in its
  source repository, so it's very likely that the versioning in the repository differs.
  Mismatches in versioning for the plugin commonly occur when:

  - A dependency with the ``X.Y.Z`` version format is tagged as ``vX.Y.Z`` in its
    repository.

  - Tags in the repository are detached from the project versioning.

  - The repository has no tags.

  - The dependency comes from a larger repository with submodule projects. In this
    case, the top-level project should be declared as a part and all submodules will
    be built and included as well.

- Dependencies marked as optional aren't filtered out, and are unconditionally
  pulled in as Bincraft is unable to compute if they are necessary.

- Since this profile uses Maven, only projects containing a :file:`pom.xml` file can be
  processed.

- The automatically-inserted list of build packages in the main part may not
  necessarily contain every necessary package. This is because the profile does not
  detect Maven plugins (such as `JaCoCo`_), only regular project dependencies (such as
  `joda-time`_). To fix this, either add it as a build package, or locate and add it as
  a :ref:`dependency part <maven-profile-deps-parts>`.

See also
--------

:ref:`how-to-onboard-maven` describes the process of leveraging the Maven init profile
to onboard a Maven project to the Source Store.

.. _JaCoCo: https://github.com/jacoco/jacoco
.. _joda-time: https://github.com/JodaOrg/joda-time/
