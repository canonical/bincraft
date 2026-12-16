# Bincraft

**Bincraft** is the command-line tool for adapting software sources and their dependencies to be buildable from scratch.

The output of Bincraft is a _bin_, a tastefully-organized archive ready for consumption through [Chisel](https://github.com/canonical/chisel).

## Basic usage

A bin's build configuration is stored in simple language as a project file called
`bincraft.yaml`. From the root of the code base of any software project, Bincraft
creates a minimal `bincraft.yaml` with:

```bash
bincraft init
```

After you add all your project's build details to the project file, bundle your
project into a bin with:

```bash
bincraft pack
```

## Installation

Bincraft is distributed as a [snap](https://snapcraft.io/bincraft). On snap-ready systems, you can install it on the command line with:

```bash
snap install bincraft --classic --edge
```

For complete installation, you need an additional Linux container tool, such as [LXD](https://canonical.com/lxd).

## Documentation

The [Bincraft documentation](https://documentation.ubuntu.com/bincraft/latest/) contains guidance and reference information for building and publishing bins, `bincraft.yaml`, the CLI, and the plugins.

## Community and support

You can report any issues or bugs on the project's [GitHub
repository](https://github.com/canonical/bincraft/issues).

Bincraft is covered by the [Ubuntu Code of
Conduct](https://ubuntu.com/community/docs/ethos/code-of-conduct).

## Contribute to Bincraft

Bincraft is open source and part of the Canonical family. We would love your help.

If you're interested, start with the [contribution guide](CONTRIBUTING.md).

We welcome any suggestions and help with the docs. The [Canonical Open Documentation
Academy](https://github.com/canonical/open-documentation-academy) is the hub for doc
development, including Bincraft docs. No prior coding experience is required.

## License and copyright

Bincraft is released under the [GPL-3.0 license](LICENSE).

© 2026 Canonical Ltd.
