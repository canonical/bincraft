.. _tutorial-onboard-a-source:

Onboard a source
================

In this tutorial we'll onboard a piece of software to the Source Store using
Sourcecraft. We'll work through the key tasks, which comprise installing
Sourcecraft, signing up for the private Source Store, preparing a software
project for ingestion, registering it as a source, publishing it, and updating
it.

It should take 10 minutes for you to complete.

You won't need to come prepared with intricate knowledge of software packaging,
but familiarity with Linux paradigms, terminal operations, and releases is
required.

Once you complete this tutorial, you'll become a source author and have your
own source to maintain. You'll gain familiarity with the fundamentals of
Sourcecraft, and have the experience to onboard new sources on your own.


Lesson plan
-----------

First, we run through onboarding a source. We show you how to:

#. Configure your credentials.
#. Obtain the project's code.
#. Add a Sourcecraft recipe to it.
#. Iteratively adjust the recipe so the project builds.
#. Push the mirrored code to a new repository.
#. Register the source.

We then release the source, which requires that we:

#. Sync the target branch intended for release with the upstream repository.
#. Rebuild the project.
#. Push the changes to the mirrored repository.
#. Release the source on a selected channel.


What we'll work with
--------------------

Our object is to onboard the `curl <https://curl.se>`_ project as a binary
source. It's light enough to rapidly build and test, and doesn't require
intricate dependency management.

We'll onboard a personal copy of curl, so your username will be prepended to
the source's name, with the format ``<user>-curl``.


Before we begin
---------------

To complete this tutorial, you'll need a few items ready and at hand:

- A machine running Ubuntu 22.04 or Ubuntu 24.04.
- Connection to the `Canonical company VPN
  <https://wiki.canonical.com/InformationInfrastructure/IS/HowTo/CompanyOpenVPN#Setting_up_VPN>`_.
- A local user with super user privileges.
- Your `Launchpad <https://launchpad.net>`_ account set up with your public SSH
  key.
- Your GitHub account.
- Your `Snap Store <https://snapcraft.io/store>`_ account and a `signed
  developer agreement <https://snapcraft.io/account/agreement>`_.


Install Sourcecraft and LXD
---------------------------

Sourcecraft is available as a snap. The most feature-complete version is on the
``latest/edge`` channel.

Let's begin by installing the Sourcecraft snap. In a bash terminal, run:

.. literalinclude:: code/onboard-a-source/task.yaml
  :language: bash
  :start-at: sudo snap install sourcecraft --classic --channel latest/beta
  :end-at: sudo snap install sourcecraft --classic --channel latest/beta
  :dedent: 2

Next, let's add LXD to your system:

.. literalinclude:: code/onboard-a-source/task.yaml
  :language: bash
  :start-at: sudo snap install --channel 5.21/stable lxd
  :end-at: sudo snap install --channel 5.21/stable lxd
  :dedent: 2

You also need to add your user account to the ``lxd`` group so you can access
the tool's resources:

.. literalinclude:: code/onboard-a-source/task.yaml
  :language: bash
  :start-at: sudo usermod -a -G lxd $USER
  :end-at: sudo usermod -a -G lxd $USER
  :dedent: 2

Next, log out and back in to your account for the new group to become active.
Then, check that you're a member of the group by running:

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


Sign up for the staging services
--------------------------------

Let's take a small trip to the web, and ready your profile on the staging
servers for the Source Store. While the Source Store remains in early stages of
development, everyone who experiments with Sourcecraft must connect to its
staging servers.

Go to the `staging Snap Store <https://dashboard.staging.snapcraft.io>`_ and
create an entirely new account. The registration flow is the same as for a
normal Ubuntu One account. We recommend you use the same email as your existing
Ubuntu One account. Your username must be unique across both staging and
production, so you can't reuse your existing username.

For your new account, make sure to also `sign the Developer Programme Agreement
<https://staging.snapcraft.io/account/agreement>`_. The signed agreement from
your production account doesn't transfer.

.. Once you sign up, you can freely register sources, view those authored by
.. others, and publish snaps and rocks built from sources.


Sign in to Sourcecraft
----------------------

Before we can start preparing curl as a source, we need to ensure your local
system's environment is primed to connect to the staging store server for
testing, because by default Sourcecraft reaches for the production store.

Let's point all the pertinent services to their staging servers. Run the
following command to modify your current terminal session to use the staging
endpoints:

.. literalinclude:: code/onboard-a-source/task.yaml
  :language: bash
  :start-at: . <(sourcecraft.staging-env)
  :end-at: . <(sourcecraft.staging-env)
  :dedent: 2

With our store credentials and system's environment sorted, we can authenticate
with Sourcecraft:

.. literalinclude:: code/onboard-a-source/task.yaml
  :language: bash
  :start-at: sourcecraft login
  :end-at: sourcecraft login
  :dedent: 2

Our local systems are now ready and we can move on to the exciting part –
registering and pushing source packages.


Clone the source's repository
-----------------------------

For this tutorial, we'll onboard on behalf of the curl authors, which means
we'll upload a mirror of the project's repository to Launchpad.

For other projects, including your own software, the better practice would be
for the authors to onboard directly from the origin repository, without any
intermediate.

First, locally clone the source's repository, giving it a new name based on
your username:

.. literalinclude:: code/onboard-a-source/task.yaml
  :language: bash
  :start-at: git clone --branch curl-8_7_1 git@github.com:curl/curl.git $USER-curl
  :end-at: git clone --branch curl-8_7_1 git@github.com:curl/curl.git $USER-curl
  :dedent: 2

The next set of commands refers to your Launchpad account, and we can't assume
its name is equivalent to your system username. We must first declare a
variable for it.

.. tabs::

  .. tab:: Same Launchpad name and username

    .. literalinclude:: code/onboard-a-source/task.yaml
      :language: bash
      :start-at: LP_ACCOUNT=$USER
      :end-at: LP_ACCOUNT=$USER
      :dedent: 2

  .. tab:: Different Launchpad name and username

    Replace ``<launchpad-account>`` with your actual Launchpad name.

    .. code:: bash

      LP_ACCOUNT=<launchpad-account>

Now we need to reconfigure the repository's ``origin`` to your Launchpad
account, which the Source Store will obtain the code from.

.. literalinclude:: code/onboard-a-source/task.yaml
  :language: bash
  :start-at: cd $USER-curl
  :end-at: git remote add origin git+ssh://$LP_ACCOUNT@git.launchpad.net/~$LP_ACCOUNT/+git/$USER-curl
  :dedent: 2

To wrap up our repository setup, let's split from the default branch so we can
precisely control our source's history:

.. literalinclude:: code/onboard-a-source/task.yaml
  :language: bash
  :start-at: git branch curl-8_7_1-old
  :end-at: git commit -m "feat: initial commit"
  :dedent: 2

If you're wondering about ``--orphan`` and the initial commit, the curl project
has an extensive commit history, where the history of the default branch takes
up more than 100MB. The staging Source Store has a temporary limitation where
the build can time out for large Git repositories, so we needed to scrub the
history and lower the payload size.


Create the source recipe
------------------------

Now we can begin configuring the source's recipe for building.

To start, we need to create the config – the ``sourcecraft.yaml`` file. Let's
run Sourcecraft with the ``init`` argument, which creates a template recipe and
places it at the root of the source's repository:

.. literalinclude:: code/onboard-a-source/task.yaml
  :language: bash
  :start-at: sourcecraft init
  :end-at: sourcecraft init
  :dedent: 2

If you take a look at ``sourcecraft.yaml``, you'll notice all the recipe keys
except the project name are placeholders. On its own, an initialised recipe
can't do much for us, so we must fill them with details about our source.


Configure the base project settings
-----------------------------------

Let's begin editing ``sourcecraft.yaml`` so it can build curl.

The keys at the beginning of the file define the source's metadata. Several of
them are pre-populated and can be left as-is, but we must edit the ones that
define the source's public profile in the store.

For ``title``, we need a name that appears in human-friendly contexts.
Capitalisation and punctuation matter here. Let's change it to the following,
replacing ``<user>`` with your username:

.. literalinclude:: code/onboard-a-source/sourcecraft.yaml
  :language: yaml
  :start-at: title: curl (<user>)
  :end-at: title: curl (<user>)

After that, let's make ``summary`` a brief, one-line description that can fit
under the title in the store page. Its length limit is 79 characters. Let's
replicate the first sentence from the curl README:

.. literalinclude:: code/onboard-a-source/sourcecraft.yaml
  :language: yaml
  :start-at: summary: Curl is a command-line tool for transferring data specified with URL syntax.
  :end-at: summary: Curl is a command-line tool for transferring data specified with URL syntax.

The ``description``, ``license``, and ``source-code`` keys provide a fuller
account of the software, and offer details about who made it, what it's for,
how it works, how it's maintained, and its license. The ``description`` key
accepts a subset of Markdown syntax, including lists and links.

Since a source is in effect a copy of a project's source code, we don't want to
stray too far from what the original authors intended, so let's reuse the first
chunk of the curl README, but explain that this is a test package:

.. literalinclude:: code/onboard-a-source/sourcecraft.yaml
  :language: yaml
  :start-at: description: |
  :end-at: source-code: https://github.com/curl/curl


Configure the platform and parts
--------------------------------

The default recipe specifies multiple architectures. However, for this tutorial
we want to focus on a known target that runs on our local machines – amd64.
Let's therefore remove everything under ``platforms`` except ``amd64:``, taking
care to keep the colon (:).

The next step is the most complex in a recipe – declaring its parts. The
``parts`` key in ``sourcecraft.yaml`` configures how the source files actually
build, using declarative syntax shared with other Canonical packaging tools. If
you're familiar with these tools – Snapcraft, Rockcraft, and Charmcraft –
you'll be familiar with the next section. If not, don't fret. To onboard a
source you don't need a complete understanding of craft parts, and we'll
provide you the precise code needed for curl.

Let's fill the ``parts`` key. Curl builds with Autotools, so we need to declare
a well-formed part with ``plugin: autotools`` and the necessary upstream
libraries:

.. literalinclude:: code/onboard-a-source/sourcecraft.yaml
  :language: yaml
  :start-at: parts:
  :end-at: - libpsl5t64

Crucially, unlike parts in other craft tools, Sourcecraft expects the source of
the main part to be:

.. literalinclude:: code/onboard-a-source/sourcecraft.yaml
  :language: yaml
  :start-at: source: .
  :end-at: source: .

We shouldn't use an outside source for the main part, otherwise it defeats the
purpose of onboarding sources directly.

You'll notice that ``build-packages`` and ``stage-packages`` list dependencies.
They originate from the official `Ubuntu package repository
<https://packages.ubuntu.com>`_, and as a consequence our source will depend
on packages hosted externally. At a later point, these packages could also be
hosted on the Source Store.

.. and we could include them in parts with a special syntax. We'll demonstrate how to include sources in the next tutorial, when we build a packaged app with curl.


Review the recipe
-----------------

Here's the complete code for our recipe, with the comments removed:

.. collapse:: sourcecraft.yaml

  .. literalinclude:: code/onboard-a-source/sourcecraft.yaml
    :language: yaml
    :start-at: name: <user>-curl
    :end-at: - libpsl5t64

We're done with the recipe, so let's save it and begin testing.


Test the source locally
-----------------------

For a first test, we should ensure that the binary of our source builds
correctly. That's what the ``pack`` operation is for. Let's try it now:

.. literalinclude:: code/onboard-a-source/task.yaml
  :language: bash
  :start-at: sourcecraft pack
  :end-at: sourcecraft pack
  :dedent: 2

Next is where LXD comes in. You'll see the ``pack`` operation spinning up a
container for the selected architecture and inside curl is built and compressed
into an archive. If successful, the terminal will write:

.. code:: console

  Packed <user>-curl_<commit-short-sha>_amd64.tar.xz

That confirms that the source built successfully for amd64.

To be safe, we should test our new binary. We won't try all its capabilities
with rigour, but let's at least ensure it has basic functionality.

All we need to do is extract the archive and ping an endpoint with high
availability:

.. literalinclude:: code/onboard-a-source/task.yaml
  :language: bash
  :start-at: mkdir temp
  :end-at: ./temp/bin/curl -I https://canonical.com
  :dedent: 2

If the first line of the result is ``HTTP/2 200``, then we know our newly-built
curl binary is happily working.


Push the recipe
---------------

Next, let's commit the recipe and push our work to our forks on Launchpad. We
should ensure that we don't accidentally commit our test archive, so let's also
add it to a ``.gitignore`` file in our project:

.. literalinclude:: code/onboard-a-source/task.yaml
  :language: bash
  :start-at: echo "$USER-curl_*_amd64.tar.xz" >> .gitignore
  :end-at: git push -u origin master
  :dedent: 2

Now it's time to register the source with the Source Store.


Register the source
-------------------

We want a public source that others can access. We can only register a source
name once, so let's double-check the spellings of ours before we run the
following:

.. literalinclude:: code/onboard-a-source/task.yaml
  :language: bash
  :start-at: sourcecraft register $USER-curl
  :end-at: sourcecraft setup-origin --plane "ubuntu/public" --external
  :dedent: 2


Create a cutting-edge release
-----------------------------

In Sourcecraft, each release is associated with a different Git branch. Since
curl uses trunk-based development, the default branch is best suited for the
``latest/edge`` release.

Let's release it right now:

.. literalinclude:: code/onboard-a-source/task.yaml
  :language: bash
  :start-at: sourcecraft commit --channel latest/edge
  :end-at: sourcecraft commit --channel latest/edge
  :dedent: 2

The ``sourcecraft commit`` command is the key to source management. We run it
every time we want to create or update a release. By specifying a target
channel, we're publishing the current commit of our local repository to it.

Committing triggers the remote build as well. The staging server has received
our source and begun building it. This will likely take a few minutes, so now
is a good time for us to take a quick break.


Check the status of the release
-------------------------------

After we release our source on a channel, we ought to verify that the Source
Store was able to build it correctly and that it's available for use. If we run
the following command from the root of our repository, the store will reply
with its status:

.. literalinclude:: code/onboard-a-source/task.yaml
  :language: bash
  :start-at: sourcecraft buildsets --channel latest/edge
  :end-at: sourcecraft buildsets --channel latest/edge
  :dedent: 2

Our release on the ``latest/edge`` channel will indicate its source is
``waiting`` while it's still processing. When the amd64 artefact is finished
and available, it will show ``succeeded``.

.. TODO: Operation to download the artefact


Create a beta release
---------------------

From this point onward, the continued maintenance of the source is our concern.
If we want to keep up with a more stable release of the software, such as a
beta, we need to go through the same cycle of pull-test-push-release as before.

Let's run through these steps again and create a beta release.

We need to create a branch based on a tag, and then copy the commit at the tip
of ``master`` that added the Sourcecraft recipe. Let's remove our test files
and do just that:

.. literalinclude:: code/onboard-a-source/task.yaml
  :language: bash
  :start-at: git clean -fd
  :end-at: git rev-parse master | xargs git cherry-pick
  :dedent: 2

With the recipe added on top of the release branch, we should test the package
again to make sure curl still builds. Like when we tested it before, let's:

#. Run ``sourcecraft pack``.
#. Extract the archive into a temp folder.
#. Run the built binary against ``https://canonical.com``.

In this case, nothing should have broken between edge and 8.9.1. With 8.9.1
tested, we can release it with the ``beta`` risk level.

.. literalinclude:: code/onboard-a-source/task.yaml
  :language: bash
  :start-at: git push -u origin curl-8_9_1-release
  :end-at: sourcecraft commit --channel latest/beta
  :dedent: 2

And with that, we've created a beta release that the staging server will
publish. Let's verify it succeeded by running ``sourcecraft buildsets``
like we did for our ``edge`` release.


Wrap up
-------

As a housekeeping step, it's a good idea to exit the staging environment so you
have a clean terminal:

.. literalinclude:: code/onboard-a-source/task.yaml
  :language: bash
  :start-at: deactivate
  :end-at: deactivate
  :dedent: 2

You now have a software source with two parallel releases that other software
packages can ingest. If you were the author of the official curl source, it
would be up to you to keep them working and up-to-date.

Being an author of a source is a notable accomplishment. You should take pride
in it, and also reflect on the responsibility asked of you. Other package
developers could make use of your source, and if they do, their software will
depend on its continued security and functionality.


Next steps
----------

.. - Proceed to the tutorial where we `Build a package with a source <>`_.

- Learn more about the ``parts`` key by completing
  :external+craft-parts:doc:`tutorials/hello-craft-parts` in the Craft Parts
  documentation.
- Become familiar with `channels and tracks
  <https://snapcraft.io/docs/channels>`_ from the Snap documentation.
