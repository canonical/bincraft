# noqa: INP001
from setuptools import Extension, setup

setup(
    ext_modules=[
        Extension("python_add._add", ["src/python_add/_add.c"]),
    ],
)
