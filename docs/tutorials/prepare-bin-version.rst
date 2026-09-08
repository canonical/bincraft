.. meta::
    :description: Learn how to prepare a software project as a bin for later publication.


.. _tutorial-prepare-bin-version:

Prepare a bin version
=====================

In this second tutorial, we'll prepare curl 8.14.0 as a bin. By the end, it will be ready for publication.

This tutorial takes about **20 minutes** to complete.


Set up
------

To run Bincraft, you need Bincraft and LXD on your host.


.. _tutorial-prepare-install:

Install Bincraft and LXD
~~~~~~~~~~~~~~~~~~~~~~~~

Let's begin by installing the Bincraft snap. In a terminal, run:

.. literalinclude:: code/prepare-bin-version/task.yaml
    :language: bash
    :start-at: sudo snap install bincraft --classic --channel latest/beta
    :end-at: sudo snap install bincraft --classic --channel latest/beta
    :dedent: 2

Next, add LXD to your host:

.. literalinclude:: code/prepare-bin-version/task.yaml
    :language: bash
    :start-at: sudo snap install lxd --channel 5.21/stable
    :end-at: sudo snap install lxd --channel 5.21/stable
    :dedent: 2

You also need to add your user account to the ``lxd`` group so you can access the tool's resources:

.. literalinclude:: code/prepare-bin-version/task.yaml
    :language: bash
    :start-at: sudo usermod -a -G lxd $USER
    :end-at: sudo usermod -a -G lxd $USER
    :dedent: 2

Log out and back in to your account for the new group to become active. Then, check that you're a member of the group by running:

.. literalinclude:: code/prepare-bin-version/task.yaml
    :language: bash
    :start-at: groups
    :end-at: groups
    :dedent: 2

``lxd`` should be in the output.

Finally, initialize LXD with a plain configuration:

.. literalinclude:: code/prepare-bin-version/task.yaml
    :language: bash
    :start-at: lxd init --minimal
    :end-at: lxd init --minimal
    :dedent: 2


Sign in
~~~~~~~

Before we can start preparing curl as a bin, we need to ensure your host's environment is primed to connect to the testing infrastructure.

First, connect to the US server of the `Canonical company VPN <https://library.canonical.com/it/use-our-vpn>`__.

Let's point all the pertinent services to their correct servers. Modify your environment to use the production endpoints:

.. literalinclude:: code/prepare-bin-version/task.yaml
    :language: bash
    :start-at: . <(bincraft.prod-env)
    :end-at: . <(bincraft.prod-env)
    :dedent: 2

You're ready to authenticate your store account:

.. literalinclude:: code/prepare-bin-version/task.yaml
    :language: bash
    :start-at: bincraft login
    :end-at: bincraft login
    :dedent: 2


Clone the project
-----------------

Next, clone the original curl project to your host:

.. literalinclude:: code/prepare-bin-version/task.yaml
    :language: bash
    :start-at: git clone git@github.com:curl/curl.git test-<store-account>-curl
    :end-at: cd test-<store-account>-curl
    :dedent: 2


Push to the fork
----------------

This fork is where your bin will be stored, and the infrastructure will build from its code.

Let's edit the Git remotes so your Launchpad fork is the origin, and the original curl project is the upstream:

.. literalinclude:: code/prepare-bin-version/task.yaml
    :language: bash
    :start-at: git remote rename origin upstream
    :end-at: git remote add origin git+ssh://<launchpad-account>@git.launchpad.net/~sd-packages/+git/test-<store-account>-curl
    :dedent: 2

Then, let's push everything to your fork:

.. literalinclude:: code/prepare-bin-version/task.yaml
    :language: bash
    :start-at: git push --all origin
    :end-at: git push --all origin
    :dedent: 2

With this arrangement, here's how changes will flow between the original curl project and the bin:

.. code-block:: text

    curl on GitHub   bin fork on Launchpad
               │           ▲
               │           │
               │           │
               │           │
               ▼           │
            bin fork on host


Find the version's commit
-------------------------

Bins are onboarded as significant versions, with one track per version. Therefore, your curl bin will need a track for version 8.14.0, and the track must be connected to the release's Git commit in the upstream project. Curl tags its releases, so we can find the commit's SHA by searching for the 8.14.0 tag:

.. literalinclude:: code/register-bin/task.yaml
    :language: bash
    :start-at: git ls-remote https://github.com/curl/curl *8_14_0^{}
    :end-at: git ls-remote https://github.com/curl/curl *8_14_0^{}
    :dedent: 2

Copy the SHA for the next section.


Create the version's branch
---------------------------

Let's create a branch for version 8.14.0. As the first branch, it will account for our target version *and* the bin project file.

The branch will start from tag ``curl-8_14_0`` in the upstream history:

.. literalinclude:: code/prepare-bin-version/task.yaml
    :language: bash
    :start-at: git switch -c 8.14-26.04 curl-8_14_0
    :end-at: git switch -c 8.14-26.04 curl-8_14_0
    :dedent: 2

The branch is named after the track we registered with the project, ``8.14``, followed by the Ubuntu base it targets, ``26.04``. The store track itself carries no base suffix: the base is a separate dimension of the store, so the same track can hold builds for several bases. All versions are tied to branches, and every branch *must* be tied to a track.

There are many names and histories at play here, so it would be understandable if you're feeling confused. Here's what we've encountered so far:

.. list-table::
    :widths: 1 1 1
    :header-rows: 1

    * - Meaning
      - Name
      - Comes from...
    * - curl version
      - 8.14.0
      - Upstream curl
    * - Tag name
      - ``curl-8_14_0``
      - Upstream curl
    * - Track name
      - ``8.14``
      - Bin rules
    * - Branch name
      - ``8.14-26.04``
      - Bin rules


Configure ``bincraft.yaml``
------------------------------

Now we can prepare the code itself, starting with the ``bincraft.yaml`` file. This file defines curl as a bin.

To start, initialize Bincraft as a simple project:

.. literalinclude:: code/prepare-bin-version/task.yaml
    :language: bash
    :start-at: bincraft init --profile simple
    :end-at: bincraft init --profile simple
    :dedent: 2

If you take a look inside the file, you'll find placeholder settings. We'll have to define everything about curl and its components manually. For bins in languages other than C, Bincraft provides special profiles that automatically populate the project's dependencies.


Define the project
~~~~~~~~~~~~~~~~~~

The keys at the beginning of the file define the essential settings and information about the bin. The information is propagated as package information for external services and platforms.

Let's set our ``version``:

.. literalinclude:: code/prepare-bin-version/bincraft.yaml
    :caption: bincraft.yaml
    :language: yaml
    :start-at: version: 8.14.0
    :end-at: version: 8.14.0

For ``base``, we must set ``ubuntu@26.04``:

.. literalinclude:: code/prepare-bin-version/bincraft.yaml
    :caption: bincraft.yaml
    :language: yaml
    :start-at: base: ubuntu@26.04
    :end-at: base: ubuntu@26.04

For ``title``, we need a name that appears in human-friendly contexts. Capitalization and punctuation matter here. Make sure it contains your account name:

.. literalinclude:: code/prepare-bin-version/bincraft.yaml
    :caption: bincraft.yaml
    :language: yaml
    :start-at: title: curl (<store-account>)
    :end-at: title: curl (<store-account>)

For ``summary``, let's set a brief, one-line synopsis to accompany the title. Its length limit is 79 characters. To save time, let's reuse the first sentence from the curl README.

.. literalinclude:: code/prepare-bin-version/bincraft.yaml
    :caption: bincraft.yaml
    :language: yaml
    :start-after: title: curl (<store-account>)
    :end-at: summary: Curl is a command-line tool for transferring data using URL syntax

Since a bin's code is in effect a copy of a project's source code, we don't want to stray from what the original authors intended. For ``description``, let's reuse the first chunk of the curl README, but explain that this is a test package:

.. literalinclude:: code/prepare-bin-version/bincraft.yaml
    :caption: bincraft.yaml
    :language: yaml
    :start-at: description: |
    :end-before: license: curl

It's essential to know the provenance of the original code. Let's declare the ``license`` and ``source-code`` keys:

.. literalinclude:: code/prepare-bin-version/bincraft.yaml
    :caption: bincraft.yaml
    :language: yaml
    :start-at: license: curl
    :end-at: source-code: https://github.com/curl/curl


Add platforms and parts
~~~~~~~~~~~~~~~~~~~~~~~

The default project file specifies multiple architectures. However, for this tutorial we want to focus on the largest platform -- AMD64. Let's therefore remove everything under ``platforms`` except ``amd64:``, taking care to keep the final colon (:).

.. literalinclude:: code/prepare-bin-version/bincraft.yaml
    :caption: bincraft.yaml
    :language: yaml
    :start-at: platforms:
    :end-at: amd64:

The next step is the most complex in a project file -- declaring the bin's parts. The ``parts`` key configures how the bin's files actually build, using declarative syntax shared with other Canonical packaging tools. If you're familiar with these tools -- Snapcraft, Rockcraft, and Charmcraft -- you'll recognize the syntax in the next section. If not, don't fret. You don't need a complete understanding for this tutorial.

Curl builds with Autotools, so we need to declare a part with it and its necessary upstream libraries:

.. literalinclude:: code/prepare-bin-version/bincraft.yaml
    :caption: bincraft.yaml
    :language: yaml
    :start-at: parts:
    :end-at: - libpsl5t64

The ``source`` key *must* be set to ``.`` to build the local code. We can't bring in externally-hosted code for the part, otherwise it defeats the purpose of onboarding.

You'll notice that ``build-packages`` and ``stage-packages`` are lists of dependencies. They originate from the official `Ubuntu package repository <https://packages.ubuntu.com>`__, and as a consequence your bin will depend on packages hosted externally.

Lastly, we added the ``build-environment`` key, which defines a handful of library linker settings for Autotools, the purpose of which is to ensure that the package is cleanly built using curl's compiled libraries.


Review
~~~~~~

Here's the complete code for our project file with the comments removed:

.. dropdown:: Project file

    .. literalinclude:: code/prepare-bin-version/bincraft.yaml
        :caption: bincraft.yaml
        :language: yaml
        :start-at: name: test-<store-account>-curl
        :end-at: - libpsl5t64

We're done with the project file, so let's save it and move on.


Build the bin manually
----------------------

For a first test, we should ensure that bin builds correctly. That's what the pack command is for. Let's try it now:

.. literalinclude:: code/prepare-bin-version/task.yaml
    :language: bash
    :start-at: bincraft pack
    :end-at: bincraft pack
    :dedent: 2

Next is where LXD comes in. You'll see the pack command spinning up a container for the build. Inside that container, Bincraft builds curl and compresses it into an archive. If successful, the terminal will print:

.. terminal::
    :output-only:

    Packed test-<username>-curl_8.14.0_amd64.tar.xz

That confirms that the bin built successfully for AMD64.


Test the bin
------------

Tests make bins reliable. While many software projects come with their own test suites, there is a higher layer of integration testing that you should subject your bins to, for compatibility and security.

First, initialize the project again using the test init profile:

.. literalinclude:: code/prepare-bin-version/task.yaml
    :language: bash
    :start-at: bincraft init --profile test
    :end-at: bincraft init --profile test
    :dedent: 2

Bincraft added ``spread.yaml`` and a ``spread/`` directory to the project.


Manual test
~~~~~~~~~~~

Before we start building an integration test, we should do a quick check to make sure the new binary works. Since we built your bin for 26.04, we need to test inside a compatible container. If we use the debugging features, we can reuse the build container:

.. literalinclude:: code/prepare-bin-version/task.yaml
    :language: bash
    :start-at: bincraft test --shell
    :end-at: bincraft test --shell
    :dedent: 2

We're now inside the build container. The ``--shell`` argument builds the bin up to the point before testing, halts, and then enters the build container.

Inside the container, we can experiment with the bin. Let's extract the binary and run it:

.. literalinclude:: code/prepare-bin-version/task.yaml
    :language: bash
    :start-at: mkdir temp
    :end-at: ./temp/usr/bin/curl -v
    :dedent: 2

If the first line of the result describes curl 8.14.0, then the binary is working happily.

With that done, let's clean up and exit the container:

.. literalinclude:: code/prepare-bin-version/task.yaml
    :language: bash
    :start-at: rm -r temp
    :end-at: exit
    :dedent: 2


Integration test
~~~~~~~~~~~~~~~~

We want the bin publishing and building correctly on remote infrastructure, so it will need at least one test that runs automatically.

Let's write a simple Spread test. By default, Bincraft runs any test it finds in the ``spread/`` directory, but for simplicity, we'll reuse the default test.

In the main Spread settings in ``spread.yaml``, add Ubuntu 26.04 LTS as a backend:

.. literalinclude:: code/prepare-bin-version/curl-spread.yaml
    :caption: spread.yaml
    :emphasize-lines: 5

In the Spread ``.extension`` file, edit the ``allocate_lxdvm()`` function to test with a 26.04 container:

.. literalinclude:: code/prepare-bin-version/curl-extension.txt
    :caption: spread/.extension
    :emphasize-lines: 2

Then, add our curl test to the default test in ``task.yaml``:

.. literalinclude:: code/prepare-bin-version/curl-task.yaml
    :caption: spread/general/test/task.yaml
    :language: yaml
    :emphasize-lines: 1, 8

This is a very simple test. It passes the result of our earlier query to ``MATCH``, which is a value assertion function in Spread. If the result isn't correct, Bincraft exits with an error.

Let's now call Bincraft to run the test:

.. literalinclude:: code/prepare-bin-version/task.yaml
    :language: bash
    :start-after: exit
    :end-at: bincraft test
    :dedent: 2

During testing, Bincraft first rebuilds the bin to ensure that it never tests a modified artifact. After it finishes, you should see a simple success message:

.. terminal::
    :output-only:

    Testing successful.


Push the branch
---------------

Next, let's commit all our changes and push them to Launchpad. We should ensure that we don't accidentally commit our test archive, so let's also add it to the project's ``.gitignore`` file:

.. literalinclude:: code/prepare-bin-version/task.yaml
    :language: bash
    :start-at: echo "*.tar.xz" >> .gitignore
    :end-at: git push -u origin 8.14-26.04
    :dedent: 2


Wrap up
-------

Presto! Your test copy of curl is now a bin. It's not available for consumption yet, but it's discoverable.

For housekeeping, it's a good idea to restore your environment to its default state. We should also remove the LXD container, as we won't be using it again:

.. literalinclude:: code/prepare-bin-version/task.yaml
    :language: bash
    :start-at: deactivate
    :end-at: deactivate
    :dedent: 2


Next steps
----------

When you're ready to ship your test bin version, proceed to the next tutorial, :ref:`tutorial-publish-bin-version`.

You can learn more about how parts work through :external+craft-parts:doc:`tutorials/hello-craft-parts` in the Craft Parts documentation.
