.. _craft_parts_maven_plugin:

Maven plugin
============

.. admonition:: Sourcecraft mode only

    This page describes features that are only available when using Bincraft in
    :ref:`Sourcecraft mode <explanation-artifact-modes>`, and when working with a
    ``bincraft.yaml`` or ``sourcecraft.yaml`` project file. The plugin behaviour
    is different from the ```craft-parts`` maven plugin.

The Maven plugin builds and packages Java projects that use the Maven (``mvn``)
tooling. It is equivalent to running the following command:

.. code-block:: shell

    mvn deploy "-DaltDeploymentRepository=local::file://$CRAFT_PART_INSTALL/usr/share/maven-repo"

The plugin configures a local Maven settings file (``.parts/.m2/settings.xml``)
that points Maven at a mirror repository assembled from the system Maven
repository (``/usr/share/maven-repo``) and any artifacts published by dependent
parts.

The ``maven-parameters`` key passes additional arguments to the ``mvn`` command
line. All values are appended after the ``deploy`` command, delimited by spaces.

After a successful build, this plugin will:

#. Publish the built artifacts to a local deploy repository under
   ``$CRAFT_PART_INSTALL/usr/share/maven-repo``.
#. Create the ``$CRAFT_PART_INSTALL/usr/share/java`` directory.
#. Move the generated ``.jar`` files to ``$CRAFT_PART_INSTALL/usr/share/java``
   and replace them in the Maven repository with relative symlinks pointing back
   to the relocated jars.

Keys
----

This plugin provides the following unique keys.


maven-parameters
~~~~~~~~~~~~~~~~

**Type:** list of strings

Used to add additional parameters to the ``mvn`` command line. All values are
passed after the ``deploy`` command.


maven-skip-test-build
~~~~~~~~~~~~~~~~~~~~~

**Type:** boolean

**Default:** ``true``

When set to ``true``, the tests are not built at all by passing
``-Dmaven.test.skip=true`` to Maven. When set to ``false``, the tests are still
built but are not executed, by passing ``-DskipTests`` instead.


maven-compatible-versions
~~~~~~~~~~~~~~~~~~~~~~~~~~

**Type:** list of strings

A list of additional versions to publish for every artifact installed into the
deploy repository. For each installed POM, the plugin generates a stub POM for
every compatible version that uses Maven's ``distributionManagement`` relocation
mechanism to redirect to the original version. This allows Maven projects that
expect specific versions to resolve against the packaged artifacts.


maven-modules
~~~~~~~~~~~~~

**Type:** list of strings

Restricts the build to a subset of the project's modules. The values as passed
as a comma-separated list to to the ``-pl`` / ``--projects`` option of ``mvn``.


maven-lax-checksums
~~~~~~~~~~~~~~~~~~~

**Type:** boolean

**Default:** ``true``

When set to ``true``, Maven is run with ``--lax-checksums`` so that artifacts
with non-matching checksums (for example those provided by Debian packages) can
still be resolved.


maven-source-date-epoch
~~~~~~~~~~~~~~~~~~~~~~~

**Type:** string (ISO 8601 date)

**Default:** ``2026-01-01T00:00:00Z``

Sets the ``project.build.outputTimestamp`` Maven property to produce reproducible
builds. The value must be an ISO 8601 date string.


maven-required-poms
~~~~~~~~~~~~~~~~~~~~

**Type:** list of objects

Defines Maven artifacts for which compatible POM files must be written into the
mirror repository before the build runs. This is used to expose additional
versions of artifacts that are only shipped as a single Debian version. Each entry
has the following keys:

``group``
    The group ID of the artifact (e.g. ``org.apache.maven.plugins``).

``artifact``
    The artifact ID of the artifact (e.g. ``maven-compiler-plugin``).

``version``
    The original version of the artifact as provided by Debian (e.g. ``debian``).

``compat-versions``
    A list of compatible versions to generate stub POMs for (e.g. ``3.10.0``).

Example:

.. code-block:: yaml

    maven-required-poms:
      - group: org.apache.maven.plugins
        artifact: maven-compiler-plugin
        version: debian
        compat-versions:
          - 3.10.0
          - 3.9.0


Environment variables
---------------------

Environment variables can be specified to modify the behavior of the build. Three
proxy-related, case-insensitive environment variables are treated specially:

* ``http_proxy``
* ``https_proxy``
* ``no_proxy``

For a list of environment variables used to configure Maven, please refer to
`Configuring Apache Maven <https://maven.apache.org/configure.html>`_.


http_proxy
~~~~~~~~~~

URL to proxy HTTP request to. The value is mapped to the settings file
(``.parts/.m2/settings.xml``) under the proxy element.


https_proxy
~~~~~~~~~~~

URL to proxy HTTPS request to. The value is mapped to the settings file
(``.parts/.m2/settings.xml``) under the proxy element.


no_proxy
~~~~~~~~

A comma-separated list of hosts that should not be accessed via proxy.


.. _bincraft-maven-details-begin:

Dependencies
------------

The plugin expects Maven to be available on the system as the ``mvn`` executable,
unless a part named ``maven-deps`` is defined. In this case, the plugin will
assume that this part will stage the ``mvn`` executable to be used in the build
step.

Note that the Maven plugin does not make a Java runtime available in the target
environment. This must be handled by the developer when defining the part,
according to each application's runtime requirements.

.. _bincraft-maven-details-end:
