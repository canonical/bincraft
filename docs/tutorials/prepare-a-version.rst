.. meta::
    :description: Learn how to onboard a software project to the Source Store.


.. _tutorial-prepare-a-version:

Prepare a version
=================

In the previous tutorial, we created your account in the Source Store and registered
your test copy of curl. Your copy doesn't have any code yet to publish.

In this tutorial, we'll prepare the code of curl 8.14.0. By the end, it will be ready
for publication as a version of your source.

This tutorial tales about **20 minutes** to complete.


Set up
------

Before you can begin, you need Sourcecraft and LXD on your host.


Install Sourcecraft and LXD
~~~~~~~~~~~~~~~~~~~~~~~~~~~

Let's begin by installing the Sourcecraft snap. In a bash terminal, run:

.. literalinclude:: code/prepare-a-version/task.yaml
    :language: bash
    :start-at: sudo snap install sourcecraft --classic --channel latest/beta
    :end-at: sudo snap install sourcecraft --classic --channel latest/beta
    :dedent: 2

Next, let's add LXD to your host:

.. literalinclude:: code/prepare-a-version/task.yaml
    :language: bash
    :start-at: sudo snap install lxd --channel 5.21/stable
    :end-at: sudo snap install lxd --channel 5.21/stable
    :dedent: 2

You also need to add your user account to the ``lxd`` group so you can access the tool's
resources:

.. literalinclude:: code/prepare-a-version/task.yaml
    :language: bash
    :start-at: sudo usermod -a -G lxd $USER
    :end-at: sudo usermod -a -G lxd $USER
    :dedent: 2

Log out and back in to your account for the new group to become active. Then, check that
you're a member of the group by running:

.. literalinclude:: code/prepare-a-version/task.yaml
    :language: bash
    :start-at: groups
    :end-at: groups
    :dedent: 2

``lxd`` should be present in the output.

Finally, initialize LXD with a lightweight, default configuration:

.. literalinclude:: code/prepare-a-version/task.yaml
    :language: bash
    :start-at: lxd init --minimal
    :end-at: lxd init --minimal
    :dedent: 2


Sign in
~~~~~~~

Before we can start preparing curl as a source, we need to ensure your host's
environment is primed to connect to the correct Source Store for testing.

First, connect to the US server of the `Canonical company VPN
<https://library.canonical.com/it/use-our-vpn>`__.

Let's point all the pertinent services to their correct servers. Modify your terminal
session to use the production endpoints:

.. literalinclude:: code/prepare-a-version/task.yaml
    :language: bash
    :start-at: . <(sourcecraft.prod-env)
    :end-at: . <(sourcecraft.prod-env)
    :dedent: 2

With your store credentials and host's environment sorted, you're ready to
authenticate with Sourcecraft:

.. literalinclude:: code/prepare-a-version/task.yaml
    :language: bash
    :start-at: sourcecraft login
    :end-at: sourcecraft login
    :dedent: 2


Clone the project
-----------------

The rest of the tutorial refers to your Source Store and Launchpad accounts, and we
can't assume that they're the same. For simplicity, let's assign them to variables.

.. tab-set::

    .. tab-item:: Same Launchpad name and username

        .. code:: bash

           LP_ACCOUNT=<username>
           STORE_ACCOUNT=<username>

    .. tab-item:: Different Launchpad name and username

        Replace ``<launchpad-account>`` with your Launchpad name, and
        ``<store-account>`` with your store name.

        .. code:: bash

            LP_ACCOUNT=<launchpad-account>
            STORE_ACCOUNT=<store-account>

Next, clone the original curl project to your host:

.. literalinclude:: code/prepare-a-version/task.yaml
    :language: bash
    :start-at: git clone git@github.com:curl/curl.git test-<store-account>-curl
    :end-at: cd test-<store-account>-curl
    :dedent: 2


Push to the fork
----------------

When they added your project, the Store team created an empty Launchpad repository for
it. This fork is where curl will be stored as a source. The infrastructure will build
and distribute your copy from there.

Let's edit the Git remotes so your Launchpad fork is the origin, and the original curl
project is the upstream:

.. literalinclude:: code/prepare-a-version/task.yaml
    :language: bash
    :start-at: git remote rename origin upstream
    :end-at: git remote add origin git+ssh://$LP_ACCOUNT@git.launchpad.net/~$LP_ACCOUNT/+git/test-$STORE_ACCOUNT-curl
    :dedent: 2

Then, let's push everything to your fork:

.. literalinclude:: code/prepare-a-version/task.yaml
    :language: bash
    :start-at: git push --all origin
    :end-at: git push --all origin
    :dedent: 2

With this arrangement, here's how changes will flow between the original curl project
and the source:

.. code-block:: text

    curl on Github   curl fork on Launchpad
               │           ▲
               │           │
               │           │
               │           │
               ▼           │
            curl fork on host


Create the version's branch
---------------------------

Let's create a branch for version 8.14.0. As the first branch, it will account for our
target version *and* configuring curl as a source.

The branch will start from tag ``curl-8_14_0`` in the upstream history:

.. literalinclude:: code/prepare-a-version/task.yaml
    :language: bash
    :start-at: git switch -c curl-8_14_0 8.14-26.04
    :end-at: git switch -c curl-8_14_0 8.14-26.04
    :dedent: 2

Crucially, the branch name is *identical* to the track name we registered with the
project. All versions are tied to branches, and those branches *must* be tied to a
track.

There are many names and histories at play here, so it would be understandable if you're
feeling confused. Here's what we've encountered so far:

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
      - ``8.14-26.04``
      - Source onboarding
    * - Branch name
      - ``8.14-26.04``
      - Source onboarding


Configure ``sourcecraft.yaml``
------------------------------

Now we can prepare the code itself, starting with the ``sourcecraft.yaml`` file. This
file defines everything about curl as a source. The Source Store reads it to register,
distribute, and build your project.

To start, initialize Sourcecraft as a simple project:

.. literalinclude:: code/prepare-a-version/task.yaml
    :language: bash
    :start-at: sourcecraft init --profile simple
    :end-at: sourcecraft init --profile simple
    :dedent: 2

If you take a look inside the file, you'll find placeholder settings. We'll have to
define everything about curl and its components by hand. For sources in languages other
than C, Sourcecraft provides special profiles that automatically populate the project's
dependencies.


Add project information
~~~~~~~~~~~~~~~~~~~~~~~

The keys at the beginning of the file define information about the source that tell
developers about the package in the storefront.

Change the ``base`` key to ``ubuntu@26.04``. Since Ubuntu 26.04 LTS hasn't been released
yet, we must also specify the development ``build-base``:

.. literalinclude:: code/prepare-a-version/sourcecraft.yaml
    :caption: sourcecraft.yaml
    :language: yaml
    :start-at: base: ubuntu@26.04
    :end-at: build-base: devel

For ``version``, set:

.. literalinclude:: code/prepare-a-version/sourcecraft.yaml
    :caption: sourcecraft.yaml
    :language: yaml
    :start-at: version: 8.14.0
    :end-at: version: 8.14.0

For ``title``, we need a name that appears in human-friendly contexts. Capitalization
and punctuation matter here. Let's make sure it also contains your account name:

.. literalinclude:: code/prepare-a-version/sourcecraft.yaml
    :caption: sourcecraft.yaml
    :language: yaml
    :start-at: title: curl (<store-account>)
    :end-at: title: curl (<store-account>)

After that, let's set ``summary`` to a brief, one-line description to accompany the
title. Its length limit is 79 characters. To save time, let's reuse the first sentence
from the curl README.

.. literalinclude:: code/prepare-a-version/sourcecraft.yaml
    :caption: sourcecraft.yaml
    :language: yaml
    :start-after: title: curl (<store-account>)
    :end-at: summary: Curl is a command-line tool for transferring data using URL syntax

The ``description``, ``license``, and ``source-code`` keys provide a fuller account of
the software, and offer details about who made it, what it's for, how it works, how it's
maintained, and its license. The ``description`` key accepts a subset of Markdown
syntax, including lists and links.

Since a source is in effect a copy of a project's source code, we don't want to stray
from what the original authors intended, so let's reuse the first chunk of the curl
README, but explain that this is a test package.

.. literalinclude:: code/prepare-a-version/sourcecraft.yaml
    :caption: sourcecraft.yaml
    :language: yaml
    :start-at: description: |
    :end-at: source-code: https://github.com/curl/curl


Add platforms and parts
~~~~~~~~~~~~~~~~~~~~~~~

The default project file specifies multiple architectures. However, for this tutorial we
want to focus on the largest platform -- AMD64. Let's therefore remove everything under
``platforms`` except ``amd64:``, taking care to keep the final colon (:).

.. literalinclude:: code/prepare-a-version/sourcecraft.yaml
    :caption: sourcecraft.yaml
    :language: yaml
    :start-at: platforms:
    :end-at: amd64:

The next step is the most complex in a project file -- declaring the source's parts. The
``parts`` key configures how the source's files actually build, using declarative syntax
shared with other Canonical packaging tools. If you're familiar with these tools --
Snapcraft, Rockcraft, and Charmcraft -- you'll recognize the syntax in the next section.
If not, don't fret. You don't need a complete understanding for this tutorial.

Curl builds with Autotools, so we need to declare a part with it and its necessary
upstream libraries:

.. literalinclude:: code/prepare-a-version/sourcecraft.yaml
    :caption: sourcecraft.yaml
    :language: yaml
    :start-at: parts:
    :end-at: - libpsl5t64

The ``source`` key *must* be set to ``.`` to build the local code. We can't bring in
externally-hosted code for the part, otherwise it defeats the purpose of onboarding.

You'll notice that ``build-packages`` and ``stage-packages`` are lists of dependencies.
They originate from the official `Ubuntu package repository
<https://packages.ubuntu.com>`__, and as a consequence your source will depend on
packages hosted externally. At a later point, these packages could also be onboarded to
the Source Store.

Lastly, we added the ``build-environment`` key, which defines a handful of library
linker settings for Autotools, the purpose of which is to ensure that the package is
cleanly built using curl's compiled libraries.


Review
~~~~~~

Here's the complete code for our project file with the comments removed:

.. dropdown:: Project file

    .. literalinclude:: code/prepare-a-version/sourcecraft.yaml
        :caption: sourcecraft.yaml
        :language: yaml
        :start-at: name: test-<store-account>-curl
        :end-at: - libpsl5t64

We're done with the project file, so let's save it and move on.


Build the source manually
-------------------------

For a first test, we should ensure that the binary of your source builds correctly.
That's what the pack command is for. Let's try it now:

.. literalinclude:: code/prepare-a-version/task.yaml
    :language: bash
    :start-at: sourcecraft pack
    :end-at: sourcecraft pack
    :dedent: 2

Next is where LXD comes in. You'll see the pack command spinning up a container for the
build. Inside that container, Sourcecraft builds curl compresses into an archive. If
successful, the terminal will print:

.. terminal::
    :output-only:

    Packed <username>-curl_8.14.0_amd64.tar.xz

That confirms that the source built successfully for AMD64.


Test the source
---------------

Tests make sources reliable. While many software projects come with their own test
suites, there is a higher layer of integration testing that you should subject your
sources to, for compatibility and security.

First, initialize the project again using the test init profile:

.. literalinclude:: code/prepare-a-version/task.yaml
    :language: bash
    :start-at: sourcecraft init --profile test
    :end-at: sourcecraft init --profile test
    :dedent: 2

Sourcecraft added ``spread.yaml`` and a ``spread/`` directory to the project.


Manual test
~~~~~~~~~~~

Before we start building an integration test, we should do a quick check to make sure
the new binary works. Since we built your source for 26.04, we need to test inside a
compatible container. If we use the debugging features, we can reuse the build
container:

.. literalinclude:: code/prepare-a-version/task.yaml
    :language: bash
    :start-at: sourcecraft test --shell
    :end-at: sourcecraft test --shell
    :dedent: 2

We're now inside the build container. The ``--shell`` argument builds the source up to
the point before testing, halts, and then enters the build container.

Inside the container, we can experiment with the source. Let's extract the binary and
run it:

.. literalinclude:: code/prepare-a-version/task.yaml
    :language: bash
    :start-at: mkdir temp
    :end-at: ./temp/usr/bin/curl -v
    :dedent: 2

If the first line of the result describes curl 8.14.0, then the binary is working
happily.

With that done, let's clean up and exit the container:

.. literalinclude:: code/prepare-a-version/task.yaml
    :language: bash
    :start-at: rm -r temp
    :end-at: exit
    :dedent: 2


Integration test
~~~~~~~~~~~~~~~~

We want the source publishing and building correctly on cloud infrastructure, so it will
need at least one test that runs automatically.

Let's write a simple Spread test. By default, Sourcecraft runs any test it finds in the
``spread/`` directory, but for simplicity, we'll reuse the default test.

In the Spread settings, add Ubuntu 26.04 LTS as a backend:

.. literalinclude:: code/prepare-a-version/curl-spread.yaml
    :caption: spread.yaml
    :emphasize-lines: 5

In the extension file, edit the ``allocate_lxdvm()`` function to test with a 26.04
container:

.. literalinclude:: code/prepare-a-version/curl-extension.txt
    :caption: spread/.extension
    :emphasize-lines: 2

And then add our curl test to the default test:

.. literalinclude:: code/prepare-a-version/curl-task.yaml
    :caption: spread/general/test/task.yaml
    :language: yaml
    :emphasize-lines: 1, 8

This is a very simple test. It passes the result of our earlier query to ``MATCH``,
which is a value assertion function in Spread. If the result isn't correct, Sourcecraft
exits with an error.

Let's now call Sourcecraft to run the test:

.. literalinclude:: code/prepare-a-version/task.yaml
    :language: bash
    :start-at: sourcecraft test
    :end-at: sourcecraft test
    :dedent: 2

During testing, Sourcecraft first rebuilds the source to ensure that it never tests a
modified artifact. After it finishes, you should see a simple success message:

.. terminal::
    :output-only:

    Testing successful.

With a Spread test in the source, the Source Store will automatically test the source
with every publication.


Push the project file
---------------------

Next, let's commit all our changes and push them to Launchpad. We should ensure that we
don't accidentally commit our test archive, so let's also add it to the project's
``.gitignore`` file:

.. literalinclude:: code/prepare-a-version/task.yaml
    :language: bash
    :start-at: echo "*.tar.xz" >> .gitignore
    :end-at: git push
    :dedent: 2

Now it's time to register the source with the Source Store.


Register the version
--------------------

As a last action, let's register the branch as a version on the store. You can only
register once, so double-check the project name:

.. literalinclude:: code/prepare-a-version/task.yaml
    :language: bash
    :start-at: sourcecraft register test-$STORE_ACCOUNT-curl
    :end-at: sourcecraft setup-origin --external
    :dedent: 2


Wrap up
-------

And presto! Your copy curl source is onboarded to the Source Store. It's not available
for consumption yet, but it's discoverable.

For housekeeping, it's a good idea to restore your environment to its default state. We
should also remove the LXD container, as we won't be using it again:

.. literalinclude:: code/prepare-a-version/task.yaml
    :language: bash
    :start-at: deactivate
    :end-at: lxc delete --force curl-test
    :dedent: 2


Next steps
----------

A registered source on its own can't be consumed by anyone, since it has no releases.
When you're ready to ship a version of your source, proceed to the next tutorial,
:ref:`tutorial-publish-the-version`.

You can learn more about how parts work through
:external+craft-parts:doc:`tutorials/hello-craft-parts` in the Craft Parts
documentation.
