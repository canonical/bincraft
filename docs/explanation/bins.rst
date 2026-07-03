.. _explanation-bins:

Bins
====

A *bin* is a software package with a well-formed internal file system. A bin is meant for consumption in other artifacts like snaps, charms, and rocks.


Consistency and reliability
---------------------------

Bins are a package format for mature software vendoring. They were designed for stability, trust, and maintenance. They have a single build harness and lifecycle for builds, for any software in any language.

Bincraft provides built-in distribution and testing features. Bins can be packed locally, but they're ultimately destined for a package distribution platform, where they're built and attested for remotely. Remote builds trace bins on a single company's infrastructure, providing a visible chain of trust.

Bins lend themselves well to SBOM generation, as, in addition to closing the loop on their dependencies, their project files attest for their version, license, and other information.


Crafting and recrafting packages
--------------------------------

Bins are built from new and existing software projects. For existing projects, bins are an opportunity to make the package cleaner and more predictable.

Bincraft orchestrates a package's build systems with language-specific plugins. These plugins offer a higher degree of control over the build process, the dependencies, and file management. The resulting files in the bin, regardless of the programming language, are internally reorganized to be more consistent for modern Linux conventions.


Bins and slices
---------------

When Bincraft produces a bin, it's matched by one or more accompanying `Chisel slices <https://ubuntu.com/chisel/docs/latest/explanation/slices/>`__ for the bin. Each slice is a grouping of the files in the bin that have a shared purpose. Some common examples of purposes are library files, configuration files, runtime binaries, and license files. The groupings depend on the bin, and what's inside it.

There's a good reason for these slices -- saving space. When complex software is formed from a hierarchy of bins, the total contents of all the files from their slices are collected and filtered. The redundant and unused files are kept out, leaving only what's needed to build and run the software.


Canonical's LTS commitments
---------------------------

Bins are integral to the future of LTS commitments at Canonical, as they grant higher visibility into dependency distribution and risk while keeping package maintenance and distribution in-house.

While bins can be created for private stores, creating a bin for the main Ubuntu archives is a commitment that the software receives first-class security maintenance.

The traceability of Superdistro's build infrastructure also allows software developers and maintainers to verify the bin by analyzing its origin and when it was built.
