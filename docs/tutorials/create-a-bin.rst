.. meta::
    :description: Learn how to prepare a software project as a bin.


.. _tutorial-create-a-bin:

Create a bin
============

In this tutorial, we'll prepare curl 8.14.0 as a bin.

This tutorial takes about **20 minutes** to complete.


Requirements
------------

- An AMD64 host running Ubuntu 24.04 LTS
- Super user privileges


Set up
------

To run Bincraft, you need Bincraft and LXD on your host.


.. _tutorial-prepare-install:

Install Bincraft and LXD
~~~~~~~~~~~~~~~~~~~~~~~~

Let's begin by installing the Bincraft snap. In a terminal, run:

.. literalinclude:: code/create-a-bin/task.yaml
    :language: bash
    :start-at: sudo snap install bincraft --classic --channel latest/beta
    :end-at: sudo snap install bincraft --classic --channel latest/beta
    :dedent: 2

Next, add LXD to your host:

.. literalinclude:: code/create-a-bin/task.yaml
    :language: bash
    :start-at: sudo snap install lxd --channel 5.21/stable
    :end-at: sudo snap install lxd --channel 5.21/stable
    :dedent: 2

You also need to add your user account to the ``lxd`` group so you can access the tool's resources:

.. literalinclude:: code/create-a-bin/task.yaml
    :language: bash
    :start-at: sudo usermod -a -G lxd $USER
    :end-at: sudo usermod -a -G lxd $USER
    :dedent: 2

Log out and back in to your account for the new group to become active. Then, check that you're a member of the group by running:

.. literalinclude:: code/create-a-bin/task.yaml
    :language: bash
    :start-at: groups
    :end-at: groups
    :dedent: 2

``lxd`` should be in the output.

Finally, initialize LXD with a plain configuration:

.. literalinclude:: code/create-a-bin/task.yaml
    :language: bash
    :start-at: lxd init --minimal
    :end-at: lxd init --minimal
    :dedent: 2


Clone the project
-----------------

Next, clone the original curl project to your host:

.. literalinclude:: code/create-a-bin/task.yaml
    :language: bash
    :start-at: git clone https://github.com/curl/curl.git
    :end-at: cd curl
    :dedent: 2


Create the version's branch
---------------------------

Let's create a branch for version 8.14.0. As the first branch, it will account for our target version *and* the bin project file.

The branch will start from tag ``curl-8_14_0`` in the upstream history:

.. literalinclude:: code/create-a-bin/task.yaml
    :language: bash
    :start-at: git switch -c 8.14-26.04 curl-8_14_0
    :end-at: git switch -c 8.14-26.04 curl-8_14_0
    :dedent: 2


Configure ``bincraft.yaml``
---------------------------

Now we can prepare the code itself, starting with the ``bincraft.yaml`` file. This file defines curl as a bin.

To start, initialize Bincraft as a simple project:

.. literalinclude:: code/create-a-bin/task.yaml
    :language: bash
    :start-at: bincraft init --profile simple
    :end-at: bincraft init --profile simple
    :dedent: 2

If you take a look inside the file, you'll find placeholder settings. We'll have to define everything about curl and its components manually. For bins in languages other than C, Bincraft provides special profiles that automatically populate the project's dependencies.


Define the project
~~~~~~~~~~~~~~~~~~

The keys at the beginning of the file define the essential settings and information about the bin. The information is propagated as package information for external services and platforms.

Let's set our ``version``:

.. literalinclude:: code/create-a-bin/bincraft.yaml
    :caption: bincraft.yaml
    :language: yaml
    :start-at: version: 8.14.0
    :end-at: version: 8.14.0

For ``base``, we must set ``ubuntu@26.04``:

.. literalinclude:: code/create-a-bin/bincraft.yaml
    :caption: bincraft.yaml
    :language: yaml
    :start-at: base: ubuntu@26.04
    :end-at: base: ubuntu@26.04

For ``title``, we need a name that appears in human-friendly contexts. Capitalization and punctuation matter here:

.. literalinclude:: code/create-a-bin/bincraft.yaml
    :caption: bincraft.yaml
    :language: yaml
    :start-at: title: curl
    :end-at: title: curl

For ``summary``, let's set a brief, one-line synopsis to accompany the title. Its length limit is 79 characters. To save time, let's reuse the first sentence from the curl README.

.. literalinclude:: code/create-a-bin/bincraft.yaml
    :caption: bincraft.yaml
    :language: yaml
    :start-after: title: curl
    :end-at: summary: Curl is a command-line tool for transferring data using URL syntax

Since a bin's code is in effect a copy of a project's source code, we don't want to stray from what the original authors intended. For ``description``, let's reuse the first chunk of the curl README, but explain that this is a test package:

.. literalinclude:: code/create-a-bin/bincraft.yaml
    :caption: bincraft.yaml
    :language: yaml
    :start-at: description: |
    :end-before: license: curl

It's essential to know the provenance of the original code. Let's declare the ``license`` and ``source-code`` keys:

.. literalinclude:: code/create-a-bin/bincraft.yaml
    :caption: bincraft.yaml
    :language: yaml
    :start-at: license: curl
    :end-at: source-code: https://github.com/curl/curl


Add platforms and parts
~~~~~~~~~~~~~~~~~~~~~~~

The default project file specifies multiple architectures. However, for this tutorial we want to focus on the largest platform -- AMD64. Let's therefore remove everything under ``platforms`` except ``amd64:``, taking care to keep the final colon (:).

.. literalinclude:: code/create-a-bin/bincraft.yaml
    :caption: bincraft.yaml
    :language: yaml
    :start-at: platforms:
    :end-at: amd64:

The next step is the most complex in a project file -- declaring the bin's parts. The ``parts`` key configures how the bin's files actually build, using declarative syntax shared with other Canonical packaging tools. If you're familiar with these tools -- Snapcraft, Rockcraft, and Charmcraft -- you'll recognize the syntax in the next section. If not, don't fret. You don't need a complete understanding for this tutorial.

Curl builds with Autotools, so we need to declare a part with it and its necessary upstream libraries:

.. literalinclude:: code/create-a-bin/bincraft.yaml
    :caption: bincraft.yaml
    :language: yaml
    :start-at: parts:
    :end-at: - libpsl5t64

The ``source`` key *must* be set to ``.`` to build the local code.

You'll notice that ``build-packages`` and ``stage-packages`` are lists of dependencies. They originate from the official `Ubuntu package repository <https://packages.ubuntu.com>`__, and as a consequence your bin will depend on packages hosted externally.

Lastly, we added the ``build-environment`` key, which defines a handful of library linker settings for Autotools, the purpose of which is to ensure that the package is cleanly built using curl's compiled libraries.


Review
~~~~~~

Here's the complete code for our project file with the comments removed:

.. dropdown:: Project file

    .. literalinclude:: code/create-a-bin/bincraft.yaml
        :caption: bincraft.yaml
        :language: yaml
        :start-at: name: curl
        :end-at: - libpsl5t64

We're done with the project file, so let's save it and move on.


Build the bin manually
----------------------

For a first test, we should ensure that bin builds correctly. That's what the pack command is for. Let's try it now:

.. literalinclude:: code/create-a-bin/task.yaml
    :language: bash
    :start-at: bincraft pack
    :end-at: bincraft pack
    :dedent: 2

Next is where LXD comes in. You'll see the pack command spinning up a container for the build. Inside that container, Bincraft builds curl and compresses it into an archive. If successful, the terminal will print:

.. terminal::
    :output-only:

    Packed curl_8.14.0_amd64.tar.xz

That confirms that the bin built successfully for AMD64.


Test the bin
------------

Tests make bins reliable. While many software projects come with their own test suites, there is a higher layer of integration testing that you should subject your bins to, for compatibility and security.

First, initialize the project again using the test init profile:

.. literalinclude:: code/create-a-bin/task.yaml
    :language: bash
    :start-at: bincraft init --profile test
    :end-at: bincraft init --profile test
    :dedent: 2

Bincraft added ``bincraft-test.yaml`` and a ``spread/`` directory to the project.


Manual test
~~~~~~~~~~~

Before we start building an integration test, we should do a quick check to make sure the new binary works. Since we built your bin for 26.04, we need to test inside a compatible container. If we use the debugging features, we can reuse the build container:

.. literalinclude:: code/create-a-bin/task.yaml
    :language: bash
    :start-at: bincraft test --shell
    :end-at: bincraft test --shell
    :dedent: 2

We're now inside the build container. The ``--shell`` argument builds the bin up to the point before testing, halts, and then enters the build container.

Inside the container, we can experiment with the bin. Let's extract the binary and run it:

.. literalinclude:: code/create-a-bin/task.yaml
    :language: bash
    :start-at: mkdir temp
    :end-at: ./temp/usr/bin/curl -v
    :dedent: 2

If the first line of the result describes curl 8.14.0, then the binary is working happily.

With that done, let's clean up and exit the container:

.. literalinclude:: code/create-a-bin/task.yaml
    :language: bash
    :start-at: rm -r temp
    :end-at: exit
    :dedent: 2


Integration test
~~~~~~~~~~~~~~~~

We want the bin to build and run correctly, so it will need at least one test that runs automatically.

Let's write a simple Spread test. By default, Bincraft runs any test it finds in the ``spread/`` directory, but for simplicity, we'll reuse the default test.

In the main Spread settings in ``bincraft-test.yaml``, add Ubuntu 26.04 LTS as a backend:

.. literalinclude:: code/create-a-bin/curl-bincraft-test.yaml
    :caption: bincraft-test.yaml
    :emphasize-lines: 5

In the Spread ``.extension`` file, edit the ``allocate_lxdvm()`` function to test with a 26.04 container:

.. literalinclude:: code/create-a-bin/curl-extension.txt
    :caption: spread/.extension
    :emphasize-lines: 2

Then, add our curl test to the default test in ``task.yaml``:

.. literalinclude:: code/create-a-bin/curl-task.yaml
    :caption: spread/general/test/task.yaml
    :language: yaml
    :emphasize-lines: 1, 8

This is a very simple test. It passes the result of our earlier query to ``MATCH``, which is a value assertion function in Spread. If the result isn't correct, Bincraft exits with an error.

Let's now call Bincraft to run the test:

.. literalinclude:: code/create-a-bin/task.yaml
    :language: bash
    :start-after: exit
    :end-at: bincraft test
    :dedent: 2

During testing, Bincraft first rebuilds the bin to ensure that it never tests a modified artifact. After it finishes, you should see a simple success message:

.. terminal::
    :output-only:

    Testing successful.


Wrap up
-------

Presto! Your test copy of curl is now a bin.

For housekeeping, let's remove the build environment, as we won't be using it again:

.. literalinclude:: code/create-a-bin/task.yaml
    :language: bash
    :start-at: bincraft clean
    :end-at: bincraft clean
    :dedent: 2


Next steps
----------

To subject your bin to a more thorough test suite, see :ref:`how-to-test-bin`.

You can learn more about how parts work through :external+craft-parts:doc:`tutorials/hello-craft-parts` in the Craft Parts documentation.
