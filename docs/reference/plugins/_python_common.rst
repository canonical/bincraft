Dependencies
------------

Since none of the bases that are available for sources contain a default Python
installation, including a Python interpreter in Sourcecraft projects is mandatory.
Both the ``python`` and the ``poetry`` plugins also require the ``venv`` module
to create the virtual environment where Python packages are installed at build
time.

The easiest way to do this is to include the ``python3-venv`` package in the
``stage-packages`` of the part that uses the Python-based plugin. This will pull
in the default Python interpreter for the ``build-base``, like Python 3.12 for
Ubuntu 24.04.
