.. _explanation-source-lifecycle-commands:

Source lifecycle commands
=========================

This page describes the commands source maintainers call at each stage of the source
lifecycle, and what effect they have on a source and in the Source Store.


``sourcecraft register``
------------------------

Claims a source name for the maintainer's developer account. Source names are globally
unique. Once a name is registered, it can't be transferred, revoked, or changed.

Sources should follow the naming conventions in the `Packaging Policy`_.

Personal sources and sources created for practice should be prefixed with the developer
account name, with the format:

    <username>-<project>


``sourcecraft setup-origin``
----------------------------

Points the Source Store to the source's repository that the maintainer forked, which
stores the source-aware history. The store will fetch files from this repository when
establishing and maintaining its golden copy of the source.

Setting the origin also registers the store as a remote in the local repository. The
maintainer can query this.

.. terminal::
    :user:
    :host:
    :scroll:
    :dir: dev/project
    :input: git remote -v

    origin    <Launchpad fork> (fetch)
    origin    <Launchpad fork> (push)
    store     <golden copy> (fetch)
    store     no_push (push)
    upstream  <original project> (fetch)
    upstream  <original project> (push)


``sourcecraft commit``
----------------------

Records a revision in the Source Store. The *commit* in this sense is a message
detailing a Git commit and a channel name for the source. If the Git commit is found and
the channel exists, the store creates the revision on the channel and triggers a
build based on the state of the project at that Git commit.

Commits have three rules to ensure release integrity and avoid unexpected changes in
release history. If a commit is submitted and violates a rule, Sourcecraft returns an
error.

- **Fast-forwards only**. Every new revision released to a channel builds on the
  previous revision history. In other words, a new revision in a channel must be a
  direct descendant of the latest revision. The rule is skipped if there are no
  previous releases in the channel or if the release is explicitly forced and the target
  channel has a risk level of ``edge``.

- **Promotions only**. A revision can only be promoted to a more stable channel or their
  branches if it's already released to the same or a less stable channel. Right now, the
  rule is skipped if the target channel is ``beta`` or ``edge``.

- **No risk mismatch**. The dependencies of a source must be at least as stable as the
  target channel to which the source is being released. The rule blocks releases where
  a supposedly stable source would rely on components from less stable channels, which
  would bubble up risk. The rule is skipped if the source has no dependencies.

Once a revision is committed, the maintainer can query the status of the source, its
revisions, and builds, as well as trigger builds.


``sourcecraft status``
----------------------

Queries the overall status of the source, mainly comprising its channel map.

Maintainers can use this command to check if their local source registered successfully.

.. terminal::
    :user:
    :host:
    :dir: dev/project
    :scroll:
    :input: sourcecraft status

    Inferring name from project file.
    Track      Arch    Channel    Version    Revision    Commit    Progress    Expires at
    1.5-24.04  amd64   stable     -          -           -         -           -
                       candidate  -          -           -         -           -
                       beta       1.5.2      2           755c001   -           -
                       edge       1.5.3      3           6a226a4   -           -


``sourcecraft revisions``
-------------------------

Queries the Source Store for all revisions of a source. Only the source maintainer can
view a source's revision.

The command reports revisions in sequential order across all channels using a cumulative
identifier. Each revision is tied to the commit SHA they were committed with.

.. terminal::
    :user:
    :host:
    :dir: dev/project
    :scroll:
    :input: sourcecraft revisions

    Inferring name from project file.
    Rev.    Created               Arches    Version    Commit    Channels
    3       2025-02-13T20:06:36Z  amd64     1.5.3      6a226a4   -
    2       2025-02-13T19:59:30Z  amd64     1.5.2      755c001   -
    1       2025-02-13T19:28:21Z  amd64     1.5.2      384fcd1   -


``sourcecraft create-buildset``
-------------------------------

Initiates a buildset for a revision.

A *buildset* is a bundle of artifacts, one for each architecture that the source is
configured for.

Each buildset is attestable by its globally-unique identifier and log in the Source
Store.


``sourcecraft buildsets``
-------------------------

Queries all the buildsets of the given channel.

.. terminal::
    :user:
    :host:
    :dir: dev/project
    :scroll:
    :input: sourcecraft buildsets --channel 1.5/edge

    Buildset    Commit    When                  Base          Arch    Version    Revision  Channel         Status     Completed at
    a5bad1a     6a226a4   2025-08-29T20:54:20Z  ubuntu@24.04  amd64   -          3         1.5-24.04/edge  succeeded  2025-02-13T20:06:36Z
    a8967e7     384fcd1   2025-08-29T20:54:20Z  ubuntu@24.04  amd64   -          1         1.5-24.04/edge  succeeded  2025-02-13T19:28:21Z

.. _Packaging Policy: https://docs.google.com/document/d/1YPnmfA_q3Qg0kgW2orgXPs1Cj3K14jGblmALtSElkP0/edit?tab=t.0#heading=h.9bqjtgcwkse2
