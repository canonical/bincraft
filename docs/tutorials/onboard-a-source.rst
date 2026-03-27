.. meta::
    :description: Learn how to onboard a software project to the Source Store.


.. _tutorial-onboard-a-source:

Onboard a source
================

In the previous tutorial, we created your user account in the Source Store, then
registered your personal copy of curl.

Your copy of curl isn't sourced yet because we added no code to the Source Store. In
this tutorial, we'll onboard the code of curl 8.14.0. By the end, it will be ready for
release.


Lesson plan
-----------

Excluding the project approval process, tutorial will take about 20 minutes to complete.
In that time, we'll:

#. Set up your host
#. Clone and fork the project
#. Configure the project as a source
#. Build and test the source
#. Onboard the source


Set up
------

Before you can begin, you need Sourcecraft and LXD on your host.


Install Sourcecraft and LXD
~~~~~~~~~~~~~~~~~~~~~~~~~~~

Let's begin by installing the Sourcecraft snap. In a bash terminal, run:

.. literalinclude:: code/onboard-a-source/task.yaml
    :language: bash
    :start-at: sudo snap install sourcecraft --classic --channel latest/beta
    :end-at: sudo snap install sourcecraft --classic --channel latest/beta
    :dedent: 2

Next, let's add LXD to your host:

.. literalinclude:: code/onboard-a-source/task.yaml
    :language: bash
    :start-at: sudo snap install --channel 5.21/stable lxd
    :end-at: sudo snap install --channel 5.21/stable lxd
    :dedent: 2

You also need to add your user account to the ``lxd`` group so you can access the tool's
resources:

.. literalinclude:: code/onboard-a-source/task.yaml
    :language: bash
    :start-at: sudo usermod -a -G lxd $USER
    :end-at: sudo usermod -a -G lxd $USER
    :dedent: 2

Log out and back in to your account for the new group to become active. Then, check that
you're a member of the group by running:

.. literalinclude:: code/onboard-a-source/task.yaml
    :language: bash
    :start-at: groups $USER
    :end-at: groups $USER
    :dedent: 2

``lxd`` should be present in the output.

Finally, initialise LXD with a lightweight, default configuration:

.. literalinclude:: code/onboard-a-source/task.yaml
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

.. literalinclude:: code/onboard-a-source/task.yaml
    :language: bash
    :start-at: . <(sourcecraft.prod-env)
    :end-at: . <(sourcecraft.prod-env)
    :dedent: 2

With your store credentials and host's environment sorted, you're ready to
authenticate with Sourcecraft:

.. literalinclude:: code/onboard-a-source/task.yaml
    :language: bash
    :start-at: sourcecraft login
    :end-at: sourcecraft login
    :dedent: 2


Clone the project
-----------------

The rest of the tutorial refers to your Source Store and Launchpad accounts, and we
can't assume its they're the same. For simplicity, let's assign them to variables.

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

Next, clone it onto your host:

.. literalinclude:: code/onboard-a-source/task.yaml
    :language: bash
    :start-at: git clone git@github.com:curl/curl.git
    :end-at: git clone git@github.com:curl/curl.git
    :dedent: 2

Since we're onboarding curl 8.14.0, we need the release's Git reference as a starting
point for the source's history. Check out the release's tag, then note its commit SHA
for the next section:

.. literalinclude:: code/onboard-a-source/task.yaml
    :language: bash
    :start-at: cd curl
    :end-at: git rev-parse HEAD
    :dedent: 2


Fork the project
----------------

When they added your project, the Store team created an empty Launchpad repository for
it. This fork is where curl will be stored as a source. The infrastructure will build
and distribute curl from there. Let's add curl's code to it:

.. literalinclude:: code/onboard-a-source/task.yaml
    :language: bash
    :start-at: git push --all git+ssh://$LP_ACCOUNT@git.launchpad.net/~$LP_ACCOUNT/+git/test-$STORE_ACCOUNT-curl
    :end-at:   git push --all git+ssh://$LP_ACCOUNT@git.launchpad.net/~$LP_ACCOUNT/+git/test-$STORE_ACCOUNT-curl
    :dedent: 2

You can keep the unmodified clone of curl on your host for upstream development, but for
the rest of the tutorial we'll leave it as-is and work on the fork.

Next, pull the fork back down to your host:

.. literalinclude:: code/onboard-a-source/task.yaml
    :language: bash
    :start-at: cd ..
    :end-at: cd test-$STORE_ACCOUNT-curl
    :dedent: 2

Let's prepare our fork for syncing later. The optimal way is to add the clone as a
remote of the fork:

.. literalinclude:: code/onboard-a-source/task.yaml
    :language: bash
    :start-at: git remote add upstream git@github.com:curl/curl.git
    :end-at: git remote add upstream git@github.com:curl/curl.git
    :dedent: 2

In the future, here's how changes will flow between the original curl project and the
source:

.. code-block:: text

    curl on Github   curl fork on Launchpad
               │           ▲
               │           │
               │           │
               │           │
               ▼           │
            curl fork on host

Lastly, let's create a branch where we can add our modifications. Since we're onboarding
curl 8.14.0, our branch will start from tag ``curl-8_14_0``:

.. literalinclude:: code/onboard-a-source/task.yaml
    :language: bash
    :start-at: git switch -c curl-8_14_0 8.14-26.04
    :end-at: git switch -c curl-8_14_0 8.14-26.04
    :dedent: 2

The new branch name follows the Source Store naming convention. It signifies version
8.14 and all its patch versions on the Ubuntu 26.04 LTS platform.

To keep on top of all these version names, here's what we've so far encountered:

.. list-table::
    :widths: 1 1 1
    :header-rows: 1

    * - Meaning
      - Name
      - Comes from...
    * - curl version
      - 8.14.0
      - Upstream project
    * - Tag name
      - ``curl-8_14_0``
      - Upstream project
    * - Track name
      - ``8.14-26.04``
      - Source onboarding
    * - Branch name
      - ``8.14-26.04``
      - Source onboarding


Configure ``sourcecraft.yaml``
------------------------------

Now we can begin working on registering the source, starting with the
``sourcecraft.yaml`` file. This file is the source's manifest, and the Source Store
reads it to register, distribute, and build the source.

To start, run Sourcecraft with the ``init`` argument and the simple init profile:

.. literalinclude:: code/onboard-a-source/task.yaml
    :language: bash
    :start-at: sourcecraft init --profile simple
    :end-at: sourcecraft init --profile simple
    :dedent: 2

If you take a look inside the file, you'll find placeholder settings. We'll have to
define everything about curl and its components by hand. For sources in popular
languages, Sourcecraft provides special init profiles that automatically populate the
project's dependencies.


Add project information
~~~~~~~~~~~~~~~~~~~~~~~

The keys at the beginning of the file define information about the source that tell
developers about the package in the storefront.

The ``base`` key specifies which Ubuntu release this source targets. Since we're
onboarding a source for the as-yet unreleased Ubuntu 26.04 LTS, we also need to specify
the development ``build-base``:

.. literalinclude:: code/onboard-a-source/sourcecraft.yaml
    :caption: sourcecraft.yaml
    :language: yaml
    :start-at: base: ubuntu@26.04
    :end-at: build-base: devel

For ``version``, set:

.. literalinclude:: code/onboard-a-source/sourcecraft.yaml
    :caption: sourcecraft.yaml
    :language: yaml
    :start-at: version: 8.14.0
    :end-at: version: 8.14.0

For ``title``, we need a name that appears in human-friendly contexts. Capitalization
and punctuation matter here. Let's change it to the following, replacing ``<username>``
with your store username:

.. literalinclude:: code/onboard-a-source/sourcecraft.yaml
    :caption: sourcecraft.yaml
    :language: yaml
    :start-at: title: curl (<username>)
    :end-at: title: curl (<username>)

After that, let's set ``summary`` to a brief, one-line description that can accompany
the title. Its length limit is 79 characters. To save time, let's reuse the first
sentence from the curl README.

.. literalinclude:: code/onboard-a-source/sourcecraft.yaml
    :caption: sourcecraft.yaml
    :language: yaml
    :start-after: title: curl (<username>)
    :end-at: summary: Curl is a command-line tool for transferring data using URL syntax

The ``description``, ``license``, and ``source-code`` keys provide a fuller account of
the software, and offer details about who made it, what it's for, how it works, how it's
maintained, and its license. The ``description`` key accepts a subset of Markdown
syntax, including lists and links.

Since a source is in effect a copy of a project's source code, we don't want to stray
from what the original authors intended, so let's reuse the first chunk of the curl
README, but explain that this is a test package.

.. literalinclude:: code/onboard-a-source/sourcecraft.yaml
    :caption: sourcecraft.yaml
    :language: yaml
    :start-at: description: |
    :end-at: source-code: https://github.com/curl/curl


Add platforms and parts
~~~~~~~~~~~~~~~~~~~~~~~

The default project file specifies multiple architectures. However, for this tutorial we
want to focus on a known target that runs on most machines -- ``amd64``. Let's therefore
remove everything under ``platforms`` except ``amd64:``, taking care to keep the colon
(:).

.. literalinclude:: code/onboard-a-source/sourcecraft.yaml
    :caption: sourcecraft.yaml
    :language: yaml
    :start-at: platforms:
    :end-at: amd64:

The next step is the most complex in a project file -- declaring the source's parts. The
``parts`` key configures how the source's files actually build, using declarative syntax
shared with other Canonical packaging tools. If you're familiar with these tools --
Snapcraft, Rockcraft, and Charmcraft -- you'll recognize the syntax in the next section.
If not, don't fret. You don't need a complete understanding for this tutorial.

Let's fill the ``parts`` key. Curl builds with Autotools, so we need to declare a part
with it and its necessary upstream libraries.

.. literalinclude:: code/onboard-a-source/sourcecraft.yaml
    :caption: sourcecraft.yaml
    :language: yaml
    :start-at: parts:
    :end-at: - libpsl5t64

Crucially, unlike parts in other packaging tools, Sourcecraft expects the source of the
main part to be:

.. literalinclude:: code/onboard-a-source/sourcecraft.yaml
    :caption: sourcecraft.yaml
    :language: yaml
    :start-at: source: .
    :end-at: source: .
    :dedent: 4

We shouldn't use an outside source for the main part, otherwise it defeats the purpose
of onboarding this sources directly.

You'll notice that ``build-packages`` and ``stage-packages`` are lists of dependencies.
They originate from the official `Ubuntu package repository
<https://packages.ubuntu.com>`__, and as a consequence our source will depend on
packages hosted externally. At a later point, these packages could also be onboarded to
the Source Store.

Lastly, we added the ``build-environment`` key, which defines a handful of library
linker settings for Autotools, the purpose of which is to ensure that the package is
cleanly built using curl's compiled libraries.


Review
~~~~~~

Here's the complete code for our project file with the comments removed:

.. dropdown:: Project file

    .. literalinclude:: code/onboard-a-source/sourcecraft.yaml
        :caption: sourcecraft.yaml
        :language: yaml
        :start-at: name: <username>-curl
        :end-at: - libpsl5t64

We're done with the project file, so let's save it and move on.


Build the source manually
-------------------------

For a first test, we should ensure that the binary of our source builds correctly.
That's what the pack command is for. Let's try it now:

.. literalinclude:: code/onboard-a-source/task.yaml
    :language: bash
    :start-at: sourcecraft pack
    :end-at: sourcecraft pack
    :dedent: 2

Next is where LXD comes in. You'll see the pack command spinning up a container
for the selected architecture, and inside curl is built and compressed into an archive.
If successful, the terminal will print:

.. code-block:: console

    Packed <username>-curl_8.14.0_amd64.tar.xz

That confirms that the source built successfully for AMD64.


Test the source
---------------

Tests make sources reliable. While many software projects come with their own test
suites, there is a higher layer of integration testing that you should subject your
sources to, for compatibility and security.


Manual test
~~~~~~~~~~~

Before we start building an integration test, let's make sure our new binary works.
Since we built our source for 26.04, we need to test inside a compatible LXD container.
Let's spin one up:

.. literalinclude:: code/onboard-a-source/task.yaml
    :language: bash
    :start-at: lxc launch ubuntu-daily:26.04 curl-test
    :end-at: lxc launch ubuntu-daily:26.04 curl-test
    :dedent: 2

Next, let's extract the curl binary, add it to the container, and run it:

.. literalinclude:: code/onboard-a-source/task.yaml
    :language: bash
    :start-at: mkdir temp
    :end-at: lxc exec curl-test -- ./curl -V
    :dedent: 2

If the first line of the result describes curl 8, then the binary is working happily.


Integration test
~~~~~~~~~~~~~~~~

With the manual test done, it's time to start thinking about automatic testing. We want
our source publishing and building correctly on cloud infrastructure, so it will need at
least one test that runs automatically.

By default, Sourcecraft runs any Spread test it can find in the source. Let's write a
simple Spread test. First, initialize the project again using the test init profile:

.. literalinclude:: code/onboard-a-source/task.yaml
    :language: bash
    :start-at: sourcecraft init --profile test
    :end-at: sourcecraft init --profile test
    :dedent: 2

Sourcecraft added ``spread.yaml`` and a ``spread/`` directory to the project. You don't
need to know the inner workings of Spread to put together a basic test with the provided
files.

In ``spread.yaml``, edit Ubuntu 26.04 LTS into the test backend:

.. literalinclude:: code/onboard-a-source/curl-spread.yaml
    :caption: spread.yaml
    :emphasize-lines: 5

In ``spread/.extension``, edit the ``allocate_lxdvm()`` function to point to the daily
LXD remote so we can build with 26.04:

.. literalinclude:: code/onboard-a-source/curl-extension.txt
    :caption: spread/.extension
    :emphasize-lines: 2

In ``spread/general/test/task.yaml``, add the test:

.. literalinclude:: code/onboard-a-source/curl-task.yaml
    :caption: spread/general/test/task.yaml
    :language: yaml
    :emphasize-lines: 1, 8

This one-liner passes the result of our curl version check to ``MATCH``, which is a
value assertion function in Spread. If the result is different or undefined, Spread
exits with an error.

Let's run the test:

.. literalinclude:: code/onboard-a-source/task.yaml
    :language: bash
    :start-at: sourcecraft test
    :end-at: sourcecraft test
    :dedent: 2

During testing, Sourcecraft first rebuilds the source to ensure that it never tests a
modified artifact. After it finishes, you should see a simple success message:

.. code-block:: text

    Testing successful.

With a Spread test in the source, the Source Store will automatically test the source
with every publication.


Push the project file
---------------------

Next, let's commit all our changes and push them to Launchpad. We should ensure that we
don't accidentally commit our test archive, so let's also add it to the project's
``.gitignore`` file:

.. literalinclude:: code/onboard-a-source/task.yaml
    :language: bash
    :start-at: echo "*.tar.xz" >> .gitignore
    :end-at: git push
    :dedent: 2

Now it's time to register the source with the Source Store.


Register the source
-------------------

As a last action, let's register our source, making it available on the store. You can
only register once, so double-check the project name:

.. literalinclude:: code/onboard-a-source/task.yaml
    :language: bash
    :start-at: sourcecraft register test-$STORE_ACCOUNT-curl
    :end-at: sourcecraft setup-origin --external
    :dedent: 2


Wrap up
-------

And presto! Your copy curl source is onboarded to the Source Store. It won't build
automatically yet, but for now the source is in a workable state for releasing.

For housekeeping, it's a good idea to restore your environment to its default state. We
should also remove the LXD container, as we won't be using it again:

.. literalinclude:: code/onboard-a-source/task.yaml
    :language: bash
    :start-at: deactivate
    :end-at: lxc delete --force curl-test
    :dedent: 2


Next steps
----------

A registered source on its own can't be consumed by anyone, since it has no releases.
When you're ready to ship a version of your source, proceed to the next tutorial,
:ref:`tutorial-release-a-source`.

You can learn more about how parts works by completing
:external+craft-parts:doc:`tutorials/hello-craft-parts` in the Craft Parts
documentation.
