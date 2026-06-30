.. _explanation-bins:

Bins
====

A *bin* is a minimized package reorganized into a well-formed file system format that's cross-language compatible. They are meant for consumption in other artifacts like snaps, charms, and rocks.

Bins copy an existing software's source and add a ``bincraft.yaml`` file, which declares how to build the software and reorganize its files. Bins can be packed locally or, but they're ultimately destined for attestable remote builds on official infrastructure.

Bins are a package format for mature software vendoring. They were designed for stability, trust, and maintenance. They have a single build harness and lifecycle for local and remote builds, regardless of the software's underlying source code.

Bincraft provides built-in distribution and testing features. Remote builds trace bins on a single company's infrastructure, providing a visible chain of trust.

Bins lend themselves well to SBOM generation, as, in addition to closing the loop on their dependencies, their project files attest for their version, license, and other metadata.


Canonical's LTS commitments
---------------------------

Bins are integral to the future of LTS commitments at Canonical, as they grant higher visibility into dependency distribution and risk while keeping package maintenance and distribution in-house.

While bins can be created for private stores, creating a bin for the main Ubuntu archives is a commitment that the software receives first-class security maintenance.

The traceability of Superdistro's build infrastructure also allows software developers and maintainers to verify the bin by analyzing its origin and when it was built.
