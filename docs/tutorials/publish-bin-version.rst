.. meta::
    :description: Learn how to publish a version of a bin to the store.


.. _tutorial-publish-bin-version:

Publish the bin version
=======================

In the previous tutorial, we prepared curl 8.14.0 and verified that it worked on your host. In this tutorial, we'll publish the version on the store, where it will build and become available for distribution.

This tutorial takes about **ten minutes** to complete.


Install Bin
-----------

The consumer counterpart of Bincraft is Bin, which finds, inspects, and downloads built bins. We'll use it later in this tutorial to monitor the status of your bin.

Bin is available as a snap:

.. literalinclude:: code/publish-bin-version/task.yaml
    :language: bash
    :start-at: sudo snap install bin --channel latest/edge
    :end-at: sudo snap install bin --channel latest/edge
    :dedent: 2


Connect to the store
--------------------

Like in the previous tutorial, we must enter the production environment before we can work with Bincraft and the store.

If needed, reconnect to the US server of the Canonical company VPN.

Activate the Bincraft production environment, log back in if needed, and go to the local curl fork on your host.


Publish the version
-------------------

We want the store to take the ``8.14`` track we registered, build the ``8.14-26.04`` branch we made, and host the result. In your curl fork, commit the branch to the track's edge channel on the plane we requested in the first tutorial:

.. literalinclude:: code/publish-bin-version/task.yaml
    :language: bash
    :start-at: bincraft commit 8.14-26.04 --channel 8.14/edge --plane ubuntu/sandbox
    :end-at: bincraft commit 8.14-26.04 --channel 8.14/edge --plane ubuntu/sandbox
    :dedent: 2

Committing being assembling the artifacts in the store, one for each platform we defined in ``bincraft.yaml``. The bundle of artifacts is called a *buildset*. This version only has one platform, so the buildset will only contain an AMD64 artifact. When all the artifacts are built, the version is published.

When we committed, Bincraft returned the unique ID of the buildset. Copy it for the next step.


Monitor the build
-----------------

After we commit the version, we ought to verify that the store was able to build it correctly and that it's available.

We'll use Bincraft to query the status of each artifact in the buildset. Let's query the status of the buildset with the buildset ID we saved:

.. literalinclude:: code/publish-bin-version/task.yaml
    :language: bash
    :start-at: bincraft buildsets --buildset-id <buildset>
    :end-at: bincraft buildsets --buildset-id <buildset>
    :dedent: 2

The output shows whether the build is queued, running, completed, or failed.

When the single AMD64 build finishes, it's ready for download.


Find your bin
-------------

Aside from the build status, we should query the bin, to check whether its publication information is correct.

Bin comes with commands to find bins. The first is ``find``, which is a name search:

.. terminal::
    :user:
    :host:
    :dir:

    bin find test-<store-account>-curl

    Name                  Version    Publisher                       Summary test-<store-account>-curl  8.14.0     <Your name>  Curl is a command-line tool for transferring data using URL syntax

The result provides us with the full name of the bin, which we can then use to inspect it in more detail.

Query info about the bin:

.. terminal::
    :user:
    :host:
    :dir:

    bin info test-<store-account>-curl

    name:        test-<store-account>-curl
    summary:     Curl is a command-line tool for transferring data using URL syntax
    publisher:   <Your name>
    contact:     -
    license:     curl
    upstream:    https://github.com/curl/curl
    description: |
      A test bin by <username>, using a clone of the [curl project](https://github.com/curl/curl).

      Learn how to use curl by reading [the manpage](https://curl.se/docs/manpage.html) or [everything curl](https://everything.curl.dev).

      libcurl is the library curl is using to do its job. It is readily available to be used by your software. Read [the libcurl manpage](https://curl.se/libcurl/c/libcurl.html) to learn how.
    channels:
      8.14/edge:  8.14.0  <build-date>  (1)  4MB

When other developers query your bin's name, this is the manifest they'll be provided.


Download the artifact
---------------------

The channels we found earlier are the versions of your bin available for download. Let's download the artifact that was built to a temporary location for inspection:

.. literalinclude:: code/publish-bin-version/task.yaml
    :language: bash
    :start-at: pushd $(mktemp -d)
    :end-at: bin download test-<store-account>-curl --channel 8.14/edge --plane ubuntu/sandbox
    :dedent: 2

The result is an archive just like the one we built on your host earlier. Read the MD5 hashes of each file with:

.. literalinclude:: code/publish-bin-version/task.yaml
    :language: bash
    :start-at: md5sum test-<store-account>-curl_8.14.0_amd64.tar.xz
    :end-at: md5sum test-<store-account>-curl_8.14.0_amd64.tar.xz
    :dedent: 2

Both files should have the same hash.


Wrap up
-------

For housekeeping, it's a good idea to restore your host environment:

.. literalinclude:: code/publish-bin-version/task.yaml
    :language: bash
    :start-at: popd
    :end-at: deactivate
    :dedent: 2


Conclusion
----------

You now have a verified bin that builds, tests, and is available for download in the sandbox plane.

Being a bin maintainer is a notable accomplishment that comes with the responsibility asked of you. If you were maintaining the official curl bin, it would be up to you to keep the 8.14 track working and up-to-date. Other developers would make use of your bin, and if they did, their software would depend on its security and functionality.

If you're ready to onboard a bin for real use, `review the production onboarding process <https://docs.google.com/document/d/1PbuJnFxIx2VP_BL9aeJjdEGKDjT0ud34YhfdvvyyRgY>`__, which is largely the same. The differences are the plane you select, and promoting a version from beta to stable.
