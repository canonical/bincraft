.. _explanation-bin-lifecycle-commands:

Bin lifecycle commands
======================

This page describes the commands maintainers call at each stage of the bin lifecycle, and what effect they have on a bin.


``bincraft register``
---------------------

Claims a bin name for the maintainer's developer account. Bin names are globally unique. Once a name is registered, it can't be transferred, revoked, or changed.

.. 2026-06-29: Remove this link when the policy is in the docs

Production bins must follow the `Bincraft naming scheme <https://docs.google.com/document/d/1YPnmfA_q3Qg0kgW2orgXPs1Cj3K14jGblmALtSElkP0/edit?tab=t.0#heading=h.9bqjtgcwkse2>`__.

Test bins must be registered on the sandbox plane, and their names must follow this format:

    test-<store-account>-<language-prefix>-<project>

C and C++ bins have no language prefix.


``bincraft setup-origin``
-------------------------

Points the store to the bin's repository that the maintainer forked, which holds the bin's source code. The store will fetch files from this repository when establishing and maintaining its golden copy of the bin.

Setting the origin also registers the store as a remote in the local repository. The maintainer can query this.

.. terminal::
    :user:
    :host:
    :dir: dev/project

    git remote -v

    origin    <Launchpad fork> (fetch)
    origin    <Launchpad fork> (push)
    store     <golden copy> (fetch)
    store     no_push (push)
    upstream  <original project> (fetch)
    upstream  <original project> (push)


``bincraft commit``
-------------------

Records a revision in the store. The *commit* in this sense is a message detailing a Git commit and a channel name for the bin. If the Git commit is found and the channel exists, the store creates the revision on the channel and triggers a build based on the state of the project at that Git commit.

Commits have three rules to ensure release integrity and avoid unexpected changes in release history. If a commit is submitted and violates a rule, Bincraft returns an error.

- **Fast-forwards only**. Every new revision released to a channel builds on the previous revision history. In other words, a new revision in a channel must be a direct descendant of the latest revision. The rule is skipped if there are no previous releases in the channel or if the release is explicitly forced and the target channel has a risk level of ``edge``.

- **Promotions only**. A revision can only be promoted to a more stable channel or their branches if it's already released to the same or a less stable channel. Right now, the rule is skipped if the target channel is ``beta`` or ``edge``.

- **No risk mismatch**. The dependencies of a bin must be at least as stable as the target channel to which the bin is being released. The rule blocks releases where a supposedly stable bin would rely on components from less stable channels, which would bubble up risk. The rule is skipped if the bin has no dependencies.

Once a revision is committed, the maintainer can query the status of the bin, its revisions, and builds, as well as trigger builds.


``bincraft status``
-------------------

Queries the overall status of the bin, mainly comprising its channel map.

Maintainers can use this command to check if their local bin registered successfully.

.. terminal::
    :user:
    :host:
    :dir: dev/project

    bincraft status

    Inferring name from project file.
    Track      Arch    Channel    Version    Revision    Commit    Progress    Expires at
    1.5        amd64   stable     -          -           -         -           -
                       candidate  -          -           -         -           -
                       beta       1.5.2      2           755c001   -           -
                       edge       1.5.3      3           6a226a4   -           -


``bincraft revisions``
----------------------

Queries the store for all revisions of a bin. Only the bin maintainer can view a bin's revision.

The command reports revisions in sequential order across all channels using a cumulative identifier. Each revision is tied to the commit SHA they were committed with.

.. terminal::
    :user:
    :host:
    :dir: dev/project

    bincraft revisions

    Inferring name from project file.
    Rev.    Created               Arches    Version    Commit    Channels
    3       2025-02-13T20:06:36Z  amd64     1.5.3      6a226a4   -
    2       2025-02-13T19:59:30Z  amd64     1.5.2      755c001   -
    1       2025-02-13T19:28:21Z  amd64     1.5.2      384fcd1   -


``bincraft create-buildset``
----------------------------

Initiates a buildset for a revision.

A *buildset* is a bundle of artifacts, one for each architecture that the bin is configured for.

Each buildset is attestable by its globally-unique identifier and log in the store.


``bincraft buildsets``
----------------------

Queries all the buildsets of the given channel.

.. terminal::
    :user:
    :host:
    :dir: dev/project

    bincraft buildsets --channel 1.5/edge

    Buildset    Commit    When                  Base          Arch    Version    Revision  Channel         Status     Completed at
    a5bad1a     6a226a4   2025-08-29T20:54:20Z  ubuntu@24.04  amd64   -          3         1.5/edge        succeeded  2025-02-13T20:06:36Z
    a8967e7     384fcd1   2025-08-29T20:54:20Z  ubuntu@24.04  amd64   -          1         1.5/edge        succeeded  2025-02-13T19:28:21Z
