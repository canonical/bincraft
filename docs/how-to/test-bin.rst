:relatedlinks: [Spread&#32;documentation](https://github.com/canonical/spread/blob/master/README.md)

.. _how-to-test-bin:

Test a bin
==========

This is a guide for making a test suite for your bin, which will help you determine
whether it behaves as expected. Bin tests are arranged and executed with Spread inside a
container.

The guide will work through tests for the bin of curl as an example you can follow.

Testing your bin is important because in the process of packing a bin, the data and
software inside it are transformed, and the transformation could have impacted their
behavior. It's also important because a bin is built for a specific OS distribution. You
need a guarantee that the bin *functions at runtime*, not just packs, on the destination
distribution.

.. admonition:: Testing slices

    Bincraft can't test the package slice format of your bin, so any resulting slices of
    your bin are subject to regression. The testing in this guide only covers the
    archive (tarball) of the packed bin.


Prerequisites
-------------

-  A bin project that packs successfully


Choose the tests
----------------

Before you touch any code in your bin project, determine exactly what in the bin needs
testing. Since you're testing the *bin as a whole* in a real distribution, you're
providing a *whole system* test, not individual unit or integration tests.

Your selection should be apt and economical, and cover the main features of the
software. For curl, the important functions to test would be its ability to query the
HTTP response of a URL, and save a resource to disk. So, the equivalent of:

.. code-block:: bash

    curl -I https://example.com
    curl -LO https://example.com/file.ext

Those two commands would cover essential operations of querying the response of a
resource over SSL, and downloading a resource to a local file.

It wouldn't be useful, however, to exhaustively test all flags of curl (98 as of version
8.18.0). Coverage that wide would be costly for you to maintain as curl evolves, with
little benefit. Full system testing is better left to the curl project itself.


Add the test definition
-----------------------

Add the minimum test files required to your bin project:

.. code-block:: bash

    bincraft init --profile test

The resulting ``bincraft-test.yaml`` file contains only the essential settings for a
primitive test backend, and the new ``spread/`` directory is where the tests will go.

In ``bincraft-test.yaml``, edit the ``systems`` key to be the target distribution of
your bin. If your bin isn't intended for Ubuntu 24.04 LTS, remove that default key.

It's best practice for each test to have a singular purpose and test one thing. Copy the
default ``task.yaml`` for each test, and place each in its own directory in ``spread/``.

You can add more layers of organization in ``spread/``, split by purpose or theme. The
default is ``spread/general/``, which is a placeholder. Spread has no opinion on your
directory structure. In the end, what matters is that the ``suites`` key in the project
file points to every test's directory.

For the curl example, only two simple tests are needed:

.. code-block:: text

    spread
    └── general
        ├── download
        │   └── task.yaml
        └── http
            └── task.yaml


Write a test
------------

Place the test body in the ``execute`` block of the ``task.yaml`` file. The tests
themselves are a sequence of Bash commands. The `Spread documentation
<https://github.com/canonical/spread/blob/master/README.md>`__ provides complete details
about what's possible with the tool, but for your purposes, the most helpful functions
are the ``MATCH`` and ``NOMATCH`` functions, which assert expected successful and failed
shell values.

When building a test, it's faster to iterate on your local host, outside of the Bincraft
VM and Spread runs. There are two helpful methods at your disposal.

First, after packing the bin locally, you can extract it to your local storage, and
operate its contents like normal files. It's important to remember that you're
experimenting with the bin in your *host distribution's* environment, which likely won't
match the destination distribution.

Second, in your terminal you can simulate ``MATCH`` and ``NOMATCH`` from Spread:

- Try ``MATCH`` statements with ``<command> | grep -e "<output-to-find>"``
- Try ``NOMATCH`` statements with ``<command> | grep -ev "<output-not-to-find>"``

So, for the curl HTTP test, the following commands were run locally, outside of Spread
and Bincraft, before being added to the corresponding task file:

.. code-block:: bash

    bincraft pack
    tar -xf curl_8.18.0_amd64.tar.xz --one-top-level
    cd curl_8.18.0_amd64
    ./usr/bin/curl -I https://ubuntu.com | grep -e "HTTP/2 200"

For the curl example, here's the final definition for the HTTP header test:

.. literalinclude:: code/test-bin/http-task.yaml
    :language: yaml
    :caption: spread/general/http/task.yaml

And the download test:

.. literalinclude:: code/test-bin/download-task.yaml
    :language: yaml
    :caption: spread/general/download/task.yaml

In both, the final two lines in the ``execute`` block are the only real additions to the
files. More sophisticated tests will require much more complex arrangements, with mock
files and data.


Run the tests
-------------

Once you're ready to try the test locally, run:

.. code-block:: bash

    bincraft test

The Bincraft VM spins up and runs the test inside the bin's filesystem. This takes
seconds to minutes on most systems, which is why iterating on your local host is more
efficient.

If Spread runs without any errors, Bincraft reports the test suite as a success.


Debug the tests
---------------

It's inevitable that a test doesn't behave as expected in the environment. The only
reliable way to debug a test is to climb into the test container:

.. code-block:: bash

    bincraft test --shell

Inside, you can run the built binaries as the container sees them, verify which files
really exist in the bin, and check and modify the environment.


Curl bin
--------

If you'd like to run the tests that are discussed in this guide, here's the project file
for the curl bin, which you can pack locally.

.. dropdown:: bincraft.yaml of curl

    .. literalinclude:: code/test-bin/bincraft.yaml
        :language: yaml
