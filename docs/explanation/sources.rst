.. _explanation-sources:

Sources
=======

A *source* is a version-controlled software project that can be built automatically and
incorporated into other software projects, including those that are themselves sources.
The ability to automate, nest, and trace sources on a single company's infrastructure is
what makes `Superdistro <https://canonical-superdistro.readthedocs-hosted.com/>`_
possible.

Packaged alongside the source is its project file, ``sourcecraft.yaml``, which declares
how the software is built. This artifact can be packed locally or, when the source is
released to a store, built remotely.

Sources lend themselves well to SBOM generation, as, in addition to closing the loop on
their dependencies, their project files attest for their version, license, and other
metadata.


Canonical's LTS commitments
---------------------------

Sources are integral to the future of LTS commitments at Canonical, as they grant higher
visibility into dependency distribution and risk while keeping package maintenance and
distribution in-house.

While sources can be deployed to public stores and even utilized locally, onboarding a
source to Superdistro ensures that the software receives first-class security
maintenance.

The traceability of Superdistro's build infrastructure also allows software developers
and maintainers to verify the source by analyzing its origin and when it was built.
