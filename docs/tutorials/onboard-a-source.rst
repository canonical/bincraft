.. _tutorial-onboard-a-source:

Onboard a source
================

In this tutorial, we'll onboard a software project to the Source Store. We'll work
through the key tasks, which comprise installing Sourcecraft, signing up for the private
Source Store, preparing a software project for ingestion and registering it as a source.

You won't need to come prepared with intricate knowledge of software packaging, but
familiarity with the Linux command line, Git, and Launchpad is required.

Once you complete this tutorial, your source will be registered in the Source Store,
ready for release.


Lesson plan
-----------

This tutorial will take about 10 minutes to complete. In that time, we'll:

#. Configure your credentials
#. Fork the project's code
#. Configure the project as a source
#. Build and test the source
#. Register the source


.. _tutorial-onboard-a-source-work-with:

What we'll work with
--------------------

Our object is to onboard `curl <https://curl.se>`_ as a C binary source. It's light
enough to rapidly build and test, and doesn't require intricate dependency management.

We'll onboard a personal copy of curl on Launchpad. Your username will be prepended to
the source's name, with the format ``<username>-curl``.


Before we begin
---------------

To complete this tutorial, you need a few items prepared and at hand:

- A system running Ubuntu 24.04
- Connection to the US server of the `Canonical company VPN`_
- A local user with super user privileges
- Your `Launchpad <https://launchpad.net>`_ account `set up with your public SSH key
  <https://help.launchpad.net/YourAccount/CreatingAnSSHKeyPair>`_
- Your GitHub account


Install Sourcecraft and LXD
---------------------------

Sourcecraft is available as a snap. The version with features we need is on the
``latest/beta`` channel.

Let's begin by installing the snap. In a bash terminal, run:

.. literalinclude:: code/onboard-a-source/task.yaml
    :language: bash
    :start-at: sudo snap install sourcecraft --classic --channel latest/beta
    :end-at: sudo snap install sourcecraft --classic --channel latest/beta
    :dedent: 2

Next, let's add LXD to your system.

.. literalinclude:: code/onboard-a-source/task.yaml
    :language: bash
    :start-at: sudo snap install --channel 5.21/stable lxd
    :end-at: sudo snap install --channel 5.21/stable lxd
    :dedent: 2

You also need to add your user account to the ``lxd`` group so you can access the tool's
resources.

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

Finally, initialise LXD with a lightweight, default configuration.

.. literalinclude:: code/onboard-a-source/task.yaml
    :language: bash
    :start-at: lxd init --minimal
    :end-at: lxd init --minimal
    :dedent: 2


Sign up for the staging services
--------------------------------

Let's take a small trip to the web, and ready your profile on the staging servers for
the Source Store. While the Source Store remains in early stages of development,
everyone who experiments with Sourcecraft must connect to its staging servers.

Go to the `staging Snap Store <https://dashboard.staging.snapcraft.io>`_ and create an
entirely new account. The registration flow is the same as for a normal Ubuntu One
account. It's easiest to use the same email as your existing Ubuntu One account. Your
username must be unique across both staging and production, so you can't reuse your
existing username.

.. admonition:: If account registration fails
    :class: hint

    Retry the process by adding a subaddress to your email, as in
    ``<email>+staging@canonical.com``.

For your new account, `sign the Developer Programme Agreement
<https://staging-api.snapcraft.io/account/agreement>`_. The signed agreement from your
production account doesn't transfer.


Sign in to Sourcecraft
----------------------

Before we can start preparing curl as a source, we need to ensure your local system's
environment is primed to connect to the staging Source Store for testing, because by
default Sourcecraft reaches for the production store.

.. admonition:: Before continuing
    :class: warning

    Make sure you're connected to the US server of the Canonical VPN.

Let's point all the pertinent services to their staging servers. Run the following
command to modify your current terminal session to use the staging endpoints:

.. literalinclude:: code/onboard-a-source/task.yaml
    :language: bash
    :start-at: . <(sourcecraft.staging-env)
    :end-at: . <(sourcecraft.staging-env)
    :dedent: 2

With your store credentials and system's environment sorted, you're ready to
authenticate with Sourcecraft.

.. literalinclude:: code/onboard-a-source/task.yaml
    :language: bash
    :start-at: sourcecraft login
    :end-at: sourcecraft login
    :dedent: 2

Your system is now ready, and we can move on to the more exciting part -- registering
curl as a source.


Fork and clone the source
-------------------------

The next set of commands refers to your Launchpad account, and we can't assume its name
is equivalent to your system username. Let's assign it to a variable.

.. tabs::

    .. tab:: Same Launchpad name and username

        .. literalinclude:: code/onboard-a-source/task.yaml
            :language: bash
            :start-at: LP_ACCOUNT=<username>
            :end-at: LP_ACCOUNT=<username>
            :dedent: 2

    .. tab:: Different Launchpad name and username

        Replace ``<launchpad-account>`` with your actual Launchpad name.

        .. code:: bash

            LP_ACCOUNT=<launchpad-account>

The original curl project is hosted on GitHub, but all sources must be forked on
Launchpad.

Let's clone the official curl repository and push a fork of it to your Launchpad
account, and give it a new name in the process.

.. literalinclude:: code/onboard-a-source/task.yaml
    :language: bash
    :start-after: # [Start forking]
    :end-before: # [End forking]
    :dedent: 2

You can keep the clean copy of the repository for upstream development, but for the rest
of the tutorial we'll leave it as-is and work on the fork.

Let's now clone the fork.

.. literalinclude:: code/onboard-a-source/task.yaml
    :language: bash
    :start-at: cd ..
    :end-at: cd $LP_ACCOUNT-curl
    :dedent: 2

We won't cover fetching upstream changes in this tutorial, but we should prepare our
fork for later syncing. The optimal way is to add our local clone as a remote for the
fork.

.. literalinclude:: code/onboard-a-source/task.yaml
    :language: bash
    :start-at: git remote add upstream git@github.com:curl/curl.git
    :end-at: git remote add upstream git@github.com:curl/curl.git
    :dedent: 2

Here's how changes will flow between the repositories:

.. code-block:: text

    curl on Github   curl fork on Launchpad
               │           ▲
               │           │
               │           │
               │           │
               ▼           │
              Local curl fork


Create the source's project file
--------------------------------

Now we can begin working on defining the source through the project file,
``sourcecraft.yaml``. This file is the source's manifest, and the Source Store reads it
to register, distribute, and build the source.

To start, we need to create the file. Let's run Sourcecraft with the ``init`` argument
and the simple init profile.

.. literalinclude:: code/onboard-a-source/task.yaml
    :language: bash
    :start-at: sourcecraft init --profile simple
    :end-at: sourcecraft init --profile simple
    :dedent: 2

If you take a look inside the file, you'll find placeholder settings. We'll have to
define everything about curl and its components by hand. For sources in popular
languages, Sourcecraft provides special init profiles that automatically populate the
project's dependencies.

Let's fill the file with details about curl.


Configure the base project settings
-----------------------------------

The keys at the beginning of the file define the source's package information. Several
of them can be left as-is for this tutorial, but we must edit the ones that define the
source's profile in the store.

For ``version``, normally we would pin our source to a specific version of curl.
However, we're doing a simple onboarding, without actually releasing. It would make most
sense to indicate that this is an unversioned branch.

.. literalinclude:: code/onboard-a-source/sourcecraft.yaml
    :caption: sourcecraft.yaml
    :language: yaml
    :start-at: version: dev
    :end-at: version: dev

For ``title``, we need a name that appears in human-friendly contexts. Capitalization
and punctuation matter. Let's change it to the following, replacing ``<username>`` with
your store username:

.. literalinclude:: code/onboard-a-source/sourcecraft.yaml
    :caption: sourcecraft.yaml
    :language: yaml
    :start-at: title: curl (<username>)
    :end-at: title: curl (<username>)

After that, let's make ``summary`` a brief, one-line description that can accompany the
title. Its length limit is 79 characters. Let's reuse the first sentence from the curl
README.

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


Configure the platform and parts
--------------------------------

The default project file specifies multiple architectures. However, for this tutorial we
want to focus on a known target that runs on most local machines -- ``amd64``. Let's
therefore remove everything under ``platforms`` except ``amd64:``, taking care to keep
the colon (:).

.. literalinclude:: code/onboard-a-source/sourcecraft.yaml
    :caption: sourcecraft.yaml
    :language: yaml
    :start-at: platforms:
    :end-at: amd64:

The next step is the most complex in a project file -- declaring the source's parts. The
``parts`` key configures how the source's files actually build, using declarative syntax
shared with other Canonical packaging tools. If you're familiar with these tools --
Snapcraft, Rockcraft, and Charmcraft -- you'll recognize the syntax in the next section.
If not, don't fret. To onboard curl as a source you don't need a complete understanding
of parts.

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

You'll notice that ``build-packages`` and ``stage-packages`` list dependencies. They
originate from the official `Ubuntu package repository <https://packages.ubuntu.com>`_,
and as a consequence our source will depend on packages hosted externally. At a later
point, these packages could also be onboarded to the Source Store.

Lastly, we added the ``build-environment`` key, which defines a handful of library
linker settings for Autotools, the purpose of which is to ensure that the package is
cleanly built using curl's compiled libraries.


Review the project file
-----------------------

Here's the complete code for our project file, with the comments removed.

.. dropdown:: Project file

    .. literalinclude:: code/onboard-a-source/sourcecraft.yaml
        :caption: sourcecraft.yaml
        :language: yaml
        :start-at: name: <username>-curl
        :end-at: - libpsl5t64

We're done with the project file, so let's save it and begin building.


Build the source locally
------------------------

For a first test, we should ensure that the binary of our source builds correctly.
That's what the ``pack`` operation is for. Let's try it now.

.. literalinclude:: code/onboard-a-source/task.yaml
    :language: bash
    :start-at: sourcecraft pack
    :end-at: sourcecraft pack
    :dedent: 2

Next is where LXD comes in. You'll see the ``pack`` operation spinning up a container
for the selected architecture and inside curl is built and compressed into an archive.
If successful, the terminal will print:

.. code-block:: console

    Packed <username>-curl_dev_amd64.tar.xz

That confirms that the source built successfully for AMD64.


Test the source manually
------------------------

To be safe, we should test our new binary. We won't try all its capabilities with
rigour, but let's at least ensure it has basic functionality.

All we need to do is extract the archive and ping an endpoint with high availability.

.. literalinclude:: code/onboard-a-source/task.yaml
    :language: bash
    :start-at: mkdir temp
    :end-at: ./temp/usr/bin/curl -V
    :dedent: 2

If the first line of the result describes curl 8, then we know our newly-built curl
binary is happily working.


Add an integration test
-----------------------

With the manual test done, it's time to start thinking about automated testing. We want
our source publishing and building correctly on cloud infrastructure, so it will need
at least one test that runs automatically.

Within the lifecycle of a source, the final step is testing. Sourcecraft runs Spread on
the built source. Let's write a simple test.

First, initialize the project again using the test init profile.

.. literalinclude:: code/onboard-a-source/task.yaml
    :language: bash
    :start-at: sourcecraft init --profile test
    :end-at: sourcecraft init --profile test
    :dedent: 2

Sourcecraft added ``spread.yaml`` and a ``spread`` directory to the project. We don't
need to know the inner workings of Spread, but we can put together a simple test quickly
using the provided test file.

Open ``spread/general/test/task.yaml``, and edit in the highlighted lines.

.. literalinclude:: code/onboard-a-source/source-test.yaml
    :language: yaml
    :emphasize-lines: 1, 8

This test command is the same as our manual test, but we pass its result to ``MATCH``, a
special function in Spread that asserts values. If the result is different or undefined,
the test exits with an error.

Let's try testing the source. This operation should take about two minutes.

.. literalinclude:: code/onboard-a-source/task.yaml
    :language: bash
    :start-at: sourcecraft test
    :end-at: sourcecraft test
    :dedent: 2

The test command rebuilds the source first, to ensure that Sourcecraft never tests a
modified artifact. After it finishes, you should see a simple success message:

.. code-block:: text

    Testing successful.

With a Spread test in place, the Source Store will automatically test our source with
every publication.


Push the project file
---------------------

Next, let's commit the project file and push our work to the fork on Launchpad. We
should ensure that we don't accidentally commit our test archive, so let's also add it
to the project's ``.gitignore`` file.

.. literalinclude:: code/onboard-a-source/task.yaml
    :language: bash
    :start-at: echo "*.tar.xz" >> .gitignore
    :end-at: git push
    :dedent: 2

Now it's time to register the source with the Source Store.


Register the source
-------------------

It's time for the most crucial step, where we register our source with the store, making
it available to developers. You can only register a source name once, so make sure
to double-check the spelling.

.. literalinclude:: code/onboard-a-source/task.yaml
    :language: bash
    :start-at: sourcecraft register $LP_ACCOUNT-curl
    :end-at: sourcecraft setup-origin --external
    :dedent: 2


Conclusion and wrap-up
----------------------

And we're done! Your personal copy of the curl source is registered in the Source Store.

For housekeeping, it's a good idea to restore your environment to its default state. We
should also remove the initial curl clone, as we won't be using it in the future.

.. literalinclude:: code/onboard-a-source/task.yaml
    :language: bash
    :start-at: deactivate
    :end-at: rm -rf curl
    :dedent: 2


Next steps
----------

A registered source on its own can't be consumed by anyone, since it has no releases.
When you're ready to ship a version of your source, proceed to the next tutorial,
:ref:`tutorial-release-a-source`.

You can learn more about how parts works by completing
:external+craft-parts:doc:`tutorials/hello-craft-parts` in the Craft Parts
documentation.

.. _Canonical Company VPN: https://wiki.canonical.com/InformationInfrastructure/IS/HowTo/CompanyOpenVPN#Setting_up_VPN
