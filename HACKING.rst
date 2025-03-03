***********
Sourcecraft
***********

Welcome to Sourcecraft! We hope this document helps you get started. Before contributing any code, please sign the `Canonical contributor licence agreement`_.

Setting up a development environment
------------------------------------
We use a forking, feature-based workflow, so you should start by forking the repository. Once you've done that, clone the project to your computer using git clone's ``--recurse-submodules`` parameter. (See more on the `git submodules`_ documentation.)

Tooling
=======
We use a large number of tools for our project. Most of these are installed for
you with ``make setup``, but you'll need to install Python 3.12 separately.

Initial Setup
#############

After cloning the repository but before making any changes, it's worth ensuring that the tests, linting and tools all run on your machine.

On Linux, you will need to be able to build ``python-apt``, which requires the
``libapt-pkg-dev`` package to be installed. (Non-Debian-like distros may work but
are untested. You can use `lxd`_ or `multipass`_ to build a container or VM.)

First, use ``make`` to create the necessary virtual environments for linting and testing::

    make setup

Next, you can run lints and tests with::

    make lint
    make test

If you'd like to run the tests with a specific version of Python, you can pass
an environment variable. The makefile uses `uv`_, so all you need to do is re-run
setup with the appropriate variable:

    UV_PYTHON="3.12" make setup

Makefile targets
################

The provided makefile has a ``help`` target that can help you in a pinch, but
the most common (and useful) targets are as follows:

* ``format``: Runs all code formatters
* ``lint``: Runs all linters and type checkers
* ``test``: Runs all tests
* ``test-fast``: Runs a subset of just the fastest tests
* ``docs``: Builds the docs and outputs to ``docs/_build``.

.. _Canonical contributor licence agreement: http://www.ubuntu.com/legal/contributors/
.. _git submodules: https://git-scm.com/book/en/v2/Git-Tools-Submodules#_cloning_submodules
.. _lxd: https://ubuntu.com/lxd
.. _multipass: https://multipass.run
.. _uv: https://docs.astral.sh/uv/
