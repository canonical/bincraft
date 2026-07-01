.. _how-to-validate-dependency-origins:

Validate dependency origins
===========================

This guide takes you through building your bin or source locally with the
:external+launchpad:doc:`fetch service <developer/reference/services/fetch-service>`, a
network mediator that tracks network requests and the dependencies downloaded during the
build process. Building with the fetch service makes for a quick, efficient way to check
if your project's dependencies are represented in the store.

After you validate the origin of every dependency in your bin or source, it's ready for
onboarding.


Install the fetch service
-------------------------

The fetch service must first be installed by running:

.. code-block:: bash

    sudo snap install --channel=candidate fetch-service


Perform test builds
-------------------

To manually test the origins of your software's dependencies, build it
using the fetch service's permissive mode. This mode doesn't block downloads from
unverified sources, but will flag and log any dependencies that violate policies.

.. code-block:: bash

    bincraft pack --enable-fetch-service permissive

If the fetch service produces warnings, you likely still need to onboard some of your software's dependencies.

If no violations are logged, repack with the fetch service in strict mode.
While not strictly necessary, this is a useful final test, as any outside dependencies
will cause the build to error out.

.. code-block:: bash

    bincraft pack --enable-fetch-service strict

If your bin or source builds successfully, then it's ready for the store.
