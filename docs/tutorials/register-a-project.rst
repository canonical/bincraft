.. meta::
    :description: Learn the first steps of using Sourcecraft by setting up your store account and registering your first project.


.. _tutorial-register-a-project:

Register a project
==================

In this first tutorial, we start the onboarding process by registering your project.
Registration is complete when the Store team approves the project. **Approval can take
up to 24 hours, so be prepared to complete the follow-up tutorials at a later date**.

Excluding project approval, this tutorial takes about **five minutes** to complete.


Create a Source Store account
-----------------------------

First, you need a Source Store account. Go to the `Snap Store
<https://dashboard.snapcraft.io>`__ and create an entirely new account. The registration
flow is the same as for a normal Ubuntu One account. It's easiest to use the same email
as your existing Ubuntu One account.

If account registration fails, retry the process by adding a subaddress to your email,
for example:

    ``<ubuntu-one-id>+sandbox@canonical.com``

Then, with your new account, review and sign the `Developer Program Agreement
<https://snapcraft.io/account/agreement>`__.


Find the release's commit
-------------------------

Software is onboarded to the Source Store as significant versions, with one track per
version. Therefore, your curl source will need a track for version 8.14.0, and the track
must be connected to the release's Git commit in the upstream project. Curl tags its
releases, so we can find the commit's SHA by searching for the 8.14.0 tag:

.. literalinclude:: code/register-a-project/task.yaml
    :language: bash
    :start-at: git ls-remote https://github.com/curl/curl *8_14_0^{}
    :end-at: git ls-remote https://github.com/curl/curl *8_14_0^{}
    :dedent: 2

Copy the SHA for the next step.


Submit your project
-------------------

All new sources must be reviewed and approved by the Store team. Submit your project on
the `Production Superdistro Onboarding
<https://docs.google.com/spreadsheets/d/1CpP9Epo_15gzw5sUhlHPYFKBNm83gujBqacH66CYMQY>`__
sheet:

.. list-table::
    :header-rows: 1
    :widths: 2 5

    * - Field
      - Value
    * - Package Type
      - **bin**
    * - Package Name
      - **test-<store-account>-curl**
    * - Upstream repo url
      - **https\://github.com/curl/curl**
    * - Upstream name
      - **curl**
    * - Upstream commit hash
      - The commit SHA of the curl 8.14.0 release
    * - Upstream version
      - **8.14.0**
    * - Track Name
      - **8.14-26.04**
    * - Publisher (SSO username)
      - The Canonical SSO you registered with the Source Store
    * - Plane
      - **sandbox**
    * - Setup origin
      - **Request creation**
    * - Requester
      - Your Google username
    * - Project
      - **Sandbox**


Next steps
----------

The Store team will process your request within 24 hours. When they notify you that your
project is approved, continue with the next tutorial, :ref:`tutorial-prepare-a-version`.
