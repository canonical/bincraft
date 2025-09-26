.. _tutorial-release-a-source:

Release a source
================

In the previous tutorial, :ref:`tutorial-onboard-a-source`, we created credentials for a
Source Store account and registered our first source. In this tutorial, we'll build on
the work from the previous tutorial, and release a version of the source.

Once you complete this tutorial, you'll have a version of your source published and
ready for use by other packages.


Lesson plan
-----------

This tutorial is split into two segments.

In the first segment, we must request a track for the release, which takes about a day.
We recommend you perform this :ref:`first step
<tutorial-release-a-source-request-track>` now, then resume the tutorial after it's
complete.

In the second segment, we'll release the source itself, which takes about 10 minutes. In
that time, we'll:

#. Switch to the version's code
#. Add the source configuration to the release
#. Build and test the version locally
#. Push the version to Launchpad
#. Commit the version to the Source Store
#. View the status of the release


What we'll work with
--------------------

Our object is to release `curl 8.14.0
<https://github.com/curl/curl/releases/tag/curl-8_14_0>`_ to the Source Store. Initial
building and testing will take place locally.


Before we begin
---------------

We'll continue where we left off in the previous tutorial, with the following ready:

- Your personal copy of curl as a fork in your Launchpad account.
- Your personal copy of curl as a source, registered in the Source Store.


.. _tutorial-release-a-source-request-track:

Request a track
---------------

A source's maintainer is responsible for its releases on the Source Store. You are
tasked with overseeing versions and channels as reflections of the versions in the
original project.

Each version of a source must be atomic and fully attestable, with no rolling releases.
Therefore, tracks you might come to expect from other Canonical packaging tools, like
``latest``, aren't available. For every *significant* version of the source, we need a
separate track.

Tracks in the Source Store are manually vetted and created. As our first step, request a
track in the `Superdistro Ops spreadsheet
<https://docs.google.com/spreadsheets/d/1BWmWXSOUW3nei5UVExBvTqeU_g-F3f0wrfSUW33FBBs>`_.
Our source uses Ubuntu 24.04 LTS as its base, so let's name it ``8.14-24.04``. By
appending the base, we're signalling to people and machines that we're committed to
supporting the track for the duration of 24.04 LTS security maintenance period.

It will take a day for the Ops team to process our request, so let's resume the tutorial
after they approve and create the track. Once the track is available, we can continue.


Connect to the staging services
-------------------------------

Like in the previous tutorial, we must enter the staging environment before we can work
with Sourcecraft and the Source Store.

Connect to the US server of the `Canonical company VPN`_.

Activate the staging environment, log back in if needed, and go to the local copy of our
curl fork.

.. literalinclude:: code/release-a-source/task.yaml
    :language: bash
    :start-at: . <(sourcecraft.staging-env)
    :end-at: cd curl
    :dedent: 2


Branch off the version tag
--------------------------

The curl project has trunk-based development, with versions marked by Git tags. When we
initially cloned the repository, we obtained all the tags of the previous versions.

If we query the repository's tags with ``git tag`` or look at the tags on GitHub, we'll
see that the tag for the 8.14.0 version is called ``curl-8_14_0``. Let's create our
release branch from it.

.. literalinclude:: code/release-a-source/task.yaml
    :language: bash
    :start-at: git branch 8.14-24.04 curl-8_14_0
    :end-at: git switch 8.14-24.04
    :dedent: 2

We named the branch ``8.14-24.04``, not after the original tag name, but instead after
the track name. For source releases, it's a good practice to match branch names and
track names.

To keep on top of all these version names, here are the ones we've so far encountered
for our curl release:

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
      - ``8.14-24.04``
      - Source release process
    * - Branch name
      - ``8.14-24.04``
      - Source release process


Recreate the source's project file
----------------------------------

Next, we need to redo the commit that brought in the ``sourcecraft.yaml`` project file.
Whenever we publish a significant version of curl, such as 8.13 and 8.14, we'll need to
insert the file into the release's branch.

The log of the original branch contains our original commit.

.. literalinclude:: code/release-a-source/task.yaml
    :language: bash
    :start-at: git log master --oneline
    :end-at: git log master --oneline
    :dedent: 2

Copy the SHA of the commit. It's titled ``feat: onboard with sourcecraft``.

Next, copy only the file changes from that commit into the 8.14 branch.

.. literalinclude:: code/release-a-source/task.yaml
    :language: bash
    :start-at: git cherry-pick <commit-SHA> --no-commit
    :end-at: git cherry-pick <commit-SHA> --no-commit
    :dedent: 2

.. admonition:: Faster history management
    :class: tip

    If you're quite confident that the software's authors are consistent and disciplined
    in their version management, you could instead merge the Git history of the old tag
    into the new tag. The difference, ideally, should only be the addition of
    ``sourcecraft.yaml`` and changes to ``.gitignore``, making releasing simpler.

    That said, it can be difficult to determine whether this is feasible within a
    project's history. You would need to closely study the authors' versioning
    practices, and manually verify that the merge is successful without feature
    regression. The cherry-picking method, by contrast, will always work.

In the previous tutorial, we set the ``version`` key to ``dev`` because we onboarded the
main branch. We're creating a release now, so we need to specify its version. Before we
commit, let's open ``sourcecraft.yaml`` and edit ``version`` to match our target.

.. literalinclude:: code/release-a-source/sourcecraft.yaml
    :language: yaml
    :start-at: version: "8.14.0"
    :end-at: version: "8.14.0"


Test the version
----------------

It's crucial to ensure that the version works as expected before we release it.
Remember, we're picking up after the original authors' work, and they could have made
mistakes. It's our responsibility to ensure that the source version is usable.

Use Sourcecraft to build curl with the updated ``sourcecraft.yaml`` file.

Once it builds successfully, extract the file like in the previous tutorial, then see if
the binary can still succeed at its most basic operation. If the first line of the
result is ``HTTP/2 200``, then we know curl 8.14.0 works according to our own tests.


Commit the release
------------------

Now that we know the version works, we can release it.

Let's push our release branch to Launchpad and store its history. For simplicity, let's
reuse the same commit message as before.

.. literalinclude:: code/release-a-source/task.yaml
    :language: bash
    :start-at: git add sourcecraft.yaml
    :end-at: git push -u origin 8.14-24.04
    :dedent: 2

At last, let's release the version to the Source Store.

.. literalinclude:: code/release-a-source/task.yaml
    :language: bash
    :start-at: sourcecraft commit --channel 8.14-24.04/edge
    :end-at: sourcecraft commit --channel 8.14-24.04/edge
    :dedent: 2

The ``sourcecraft commit`` command is the key to releasing. We'll run it every time we
want to push a new version of a source. By specifying a target channel, we publish the
*current commit* of our repository to it.

Committing triggers a remote build in the Source Store infrastructure. The build will
likely take a few minutes, so now is a good time to take a quick break.


Check the status of the release
-------------------------------

After we publish a release, we ought to verify that the Source Store was able to build
it correctly and that it's available for use. If we run the following command from the
root of our repository, the store will reply with its status:

.. literalinclude:: code/release-a-source/task.yaml
    :language: bash
    :start-at: sourcecraft buildsets --channel 8.14-24.04/edge
    :end-at: sourcecraft buildsets --channel 8.14-24.04/edge
    :dedent: 2

While it's building and processing, our 8.14.0 release will report that it's ``waiting``
. When the AMD64 artifact is finished and available, its status will switch to
``succeeded``.


Conclusion and wrap-up
----------------------

You now have a source that other software packages can ingest. If you were maintaining
the official curl source, it would be up to you to keep the 8.14 track working and
up-to-date.

Being a source maintainer is a notable accomplishment. You should take pride in it, and
also reflect on the responsibility asked of you. Other developers could make use of your
source, and if they do, their software will depend on its security and functionality.

For housekeeping, it's a good idea to restore your environment to its default state.

.. literalinclude:: code/release-a-source/task.yaml
    :language: bash
    :start-at: deactivate
    :end-at: deactivate
    :dedent: 2


Next steps
----------

.. Proceed to the tutorial where we `Build a package with a source <>`_.

Become familiar with `channels, tracks, and risks <https://snapcraft.io/docs/channels>`_
in the Snap documentation.

.. _Canonical Company VPN: https://wiki.canonical.com/InformationInfrastructure/IS/HowTo/CompanyOpenVPN#Setting_up_VPN
