.. meta::
    :description: Learn how to release a new version of a source to the Source Store.


.. _tutorial-release-a-source:

Release a source
================

In the previous tutorial, :ref:`tutorial-onboard-a-source`, we onboarded curl 8.14.0 and
verified that it worked on your host. In this tutorial, we'll release this version,
making it available on the Source Store.


Lesson plan
-----------

We'll release the source itself, which takes about ten minutes. In that time, we'll:

#. Release the source
#. Monitor the build
#. Review the source manifest
#. Download and verify the artifact


Install Bld
-----------

The consumer counterpart of Sourcecraft is Bld, which finds, inspects and downloads
built sources. We'll use it later in this tutorial to monitor the status of your source.

Bld is available as a snap:

.. literalinclude:: code/release-a-source/task.yaml
    :language: bash
    :start-at: sudo snap install bld --channel latest/beta
    :end-at: sudo snap install bld --channel latest/beta
    :dedent: 2


Connect to the Source Store
---------------------------

Like in the previous tutorial, we must enter the production environment before we can
work with Sourcecraft and the Source Store.

If you're not connected to the US server of the Canonical company VPN, reconnect

Activate the production environment, log back in if needed, and go to the curl fork on
your host.


Release the source
------------------

We want the Source Store to take the ``8.14-26.04`` track we made, build it, then
release it. In your curl fork, run ``sourcecraft commit`` to kick off the release:

.. literalinclude:: code/release-a-source/task.yaml
    :language: bash
    :start-at: sourcecraft commit --channel 8.14-26.04/edge --plane ubuntu/sandbox
    :end-at: sourcecraft commit --channel 8.14-26.04/edge --plane ubuntu/sandbox
    :dedent: 2

The sandbox plane is for testing, and ensures that your source doesn't affect the
official, public sources. The commit command also begins building a bundle of artifacts
in the store, one for each of the platforms we defined in ``sourcecraft.yaml``. This
bundle is called a *buildset*. Your source only has one platform, so its buildsets will
only contain an AMD64 artifact.

When we committed, Sourcecraft returned the unique ID of the buildset. Copy it for the
next step.


Monitor the build
-----------------

After we publish a release, we ought to verify that the Source Store was able to build
it correctly and that it's available for use.

We'll use Bld to query the status of each artifact in the buildset. Run ``buildsets``
with the ID of the buildset you copied:

.. literalinclude:: code/release-a-source/task.yaml
    :language: bash
    :start-at: sourcecraft buildsets --buildset-id <buildset-id> --channel 8.14-26.04/edge --plane ubuntu/sandbox
    :end-at: sourcecraft buildsets --buildset-id <buildset-id> --channel 8.14-26.04/edge --plane ubuntu/sandbox
    :dedent: 2

The output shows whether the build is queued, running, completed or failed.

When the AMD64 build finishes, it's ready for consumption by other sources.


Look up your source
-------------------

Aside from the build status, we should query the source, to check whether its
publication information is correct.

Bld comes with commands to help in source discovery. The first is the find command, to
search for sources:

.. literalinclude:: code/release-a-source/task.yaml
    :language: bash
    :start-at: bld find <account>-curl
    :end-at: bld find <account>-curl
    :dedent: 2

.. terminal::

    Name                  Version    Publisher                       Summary
    test-<account>-curl  8.14.0     <Your name>  Curl is a command-line tool for transferring data using URL syntax

The result provides us with the full name of the source, which we can then use to
inspect it in more detail.

Enter the following ``info`` command:

.. literalinclude:: code/release-a-source/task.yaml
    :language: bash
    :start-at: bld info test-<account>-curl
    :end-at: bld info test-<account>-curl
    :dedent: 2

.. terminal::

    name:        test-<account>-curl
    summary:     Curl is a command-line tool for transferring data using URL syntax
    publisher:   <Your name>
    contact:     -
    license:     curl
    upstream:    https://github.com/curl/curl
    description: |
      A test source by <account>, using a clone of the [curl
      project](https://github.com/curl/curl).

      Learn how to use curl by reading [the
      manpage](https://curl.se/docs/manpage.html) or [everything
      curl](https://everything.curl.dev).

      libcurl is the library curl is using to do its job. It is readily available
      to be used by your software. Read [the libcurl
      manpage](https://curl.se/libcurl/c/libcurl.html) to learn how.
    channels:
      8.14-26.04/edge:  8.14.0  <build-date>  (1)  4MB

When other developers query your source, this is the manifest they'll be provided.


Download the artifact
---------------------

The channels in the output of the find command are the versions of your source available
for download.

Let's download the artifact that was built:

.. literalinclude:: code/release-a-source/task.yaml
    :language: bash
    :start-at: cd ~/Downloads
    :end-at: bld download test-<account>-curl --channel 8.14-26.04/edge --plane ubuntu/sandbox
    :dedent: 2

The result is an archive just like the one we built on your host earlier. Read the MD5
hashes of each file with:

.. literalinclude:: code/release-a-source/task.yaml
    :language: bash
    :start-at: md5sum test-<account>-curl_8.14.0_amd64.tar.xz
    :end-at: md5sum test-<account>-curl_8.14.0_amd64.tar.xz
    :dedent: 2

Both files should have the same hash.


Wrap up
-------

For housekeeping, it's a good idea to restore your host environment:

.. literalinclude:: code/release-a-source/task.yaml
    :language: bash
    :start-at: deactivate
    :end-at: deactivate
    :dedent: 2


Conclusion
----------

You now have a verified test source that other software packages can ingest. If you were
maintaining the official curl source, it would be up to you to keep the 8.14 track
working and up-to-date.

Being a source maintainer is a notable accomplishment. You should take pride in it, and
also reflect on the responsibility asked of you. Other developers can make use of your
source, and if they do, their software will depend on its security and functionality.

.. Proceed to the tutorial where we `Build a package with a source <>`_.

Now would be a good time to become familiar with :external+snap:ref:`channels,
tracks, and risks <explanation-how-snaps-work-channels-and-tracks>` in the snap
documentation.
