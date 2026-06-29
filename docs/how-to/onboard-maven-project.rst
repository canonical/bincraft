.. _how-to-onboard-maven:

Onboard a Maven Project
=======================

.. admonition:: Sourcecraft mode only

    This page describes features that are only available when using Bincraft in
    :ref:`Sourcecraft mode <explanation-artifact-modes>`, and when working with a
    ``sourcecraft.yaml`` project file.

This page describes the steps needed to onboard a Maven project to the Source Store
with the help of the :ref:`maven-profile`.


Initialize the project
----------------------

Start by cloning the Maven sources and running ``bincraft init --profile=maven``.
The Maven profile will process the existing :file:`pom.xml` file and create parts for
each dependency, plus a part for the Maven source itself.

Then, set up the skeleton of your project. For example, the following commands will set
up a project for `maven-hello`_:

.. code-block:: bash

    git clone -b src/java/maven-hello --single-branch git@github.com:canonical/craft-examples.git
    cd craft-examples
    bincraft init --profile=maven

This generates a project file that includes these parts:

.. code-block:: yaml
    :caption: bincraft.yaml of maven-hello

    parts:
      java-hello-world:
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
          - java-hello-maven-central
      java-hello-maven-central:
        source: https://github.com/backpaper0/hello-maven-central
        source-type: git
        source-tag: 1.2.0
        plugin: maven-use
        build-attributes:
          - self-contained


Add parts for missing dependencies
----------------------------------

Because of the profile's :ref:`limitations <maven-profile-limitations>`, the ``init``
command will sometimes fail to discover all dependencies. For each of these missed
dependencies, add a new part that uses the maven plugin, in the style of the
:ref:`dependency parts <maven-profile-deps-parts>`. Then, include this new part's name
in the main part's ``after`` key. Repeat this process until all dependencies are
accounted for.

In addition, dependencies on `Maven plugins`_ can not be detected dependably, and thus
may also need to have dependency parts added. Alternatively, there are often Ubuntu
packages available for common plugins (such as `libmaven-jar-plugin-java`_) which can
be added as a build package instead.


Build the Bincraft project
-----------------------------

After all Maven dependencies have a corresponding part in the project file, run
``bincraft build`` to verify that the project is able to build the Maven sources
with the declared parts. If this step fails, examine the error and update the
corresponding part.

With the example above, the project file will initially fail to build. This is due to
the profile's :ref:`limitations <maven-profile-limitations>` -- the
``hello-maven-central`` repository does not use tags, and thus the tag suggested by the
init profile is nonsensical. A commit hash can be used as an alternative with the
``source-commit`` key. In this case, the desired hash is
``76de65e166c05de043b1244f4cc7f65fb6919a47``.

.. code-block:: yaml
    :caption: Corrected java-hello-maven-central part
    :emphasize-lines: 4

    java-hello-maven-central:
      source: https://github.com/backpaper0/hello-maven-central
      source-type: git
      source-commit: 76de65e166c05de043b1244f4cc7f65fb6919a47
      plugin: maven-use
      build-attributes:
        - self-contained


Onboard the dependencies
------------------------

Once the Bincraft project has been successfully built, it's time to update each
part that maps to a dependency so that its source comes from the Source Store
instead of its original remote source control repository.

For each dependency, determine whether it has previously been onboarded. Use Bld to
check for existing binaries on the Source Store:

.. code-block:: bash

    bld find <package>

If the dependency already exists on the Source Store, update the corresponding part so
that the ``source`` and ``source-channel`` keys point to it. For our ``maven-hello``
example, let's say that ``java-hello-maven-central`` part has already been onboarded
under the same name. In that case, you would update the corresponding part to read:

.. code-block:: yaml
    :caption: bincraft.yaml of maven-hello
    :emphasize-lines: 2,3

    java-hello-maven-central:
      source: sourcecraft:java-hello-maven-central
      source-channel: latest/edge
      plugin: maven-use
      build-attributes:
        - self-contained

The source's binary can also be pulled directly, assuming it exists on the Source Store.
This allows the binary's contents to be staged without having to build it from source.
To pull the binary of ``java-hello-maven-central`` from the previous example, you would
instead prefix the source name with ``bld:`` as follows:

.. code-block:: yaml
    :caption: bincraft.yaml of maven-hello
    :emphasize-lines: 2

    java-hello-maven-central:
      source: bld:java-hello-maven-central
      source-channel: latest/edge
      plugin: maven-use
      build-attributes:
        - self-contained

.. admonition:: Experimental feature
    :class: important

    The consumption of binary artifacts with Bld is experimental and may not be
    compatible with certain projects or packages.

To see which approach is more appropriate for your project, refer to
:ref:`how-to-pull-dependencies-store`.

If the dependency does not exist on the Source Store, it needs to be onboarded,
following the process described on this page.


Onboard the sources
-------------------

Finally, after all the parts for the dependencies are pulling their sources from the
Source Store, we can onboard the Maven sources themselves. Refer to the :ref:`tutorial
<tutorial-onboard-a-source>` for detailed instructions on how to do this.

.. _maven-hello: https://github.com/canonical/craft-examples/tree/src/java/maven-hello
.. _Maven plugins: https://maven.apache.org/plugins/
.. _libmaven-jar-plugin-java: https://packages.ubuntu.com/search?keywords=libmaven-jar-plugin-java&searchon=names&suite=all&section=all
