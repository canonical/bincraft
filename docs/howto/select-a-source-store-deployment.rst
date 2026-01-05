.. _how-to-select-a-source-store-deployment:

.. meta::
    :description: Switch between the staging and production deployments of the Source Store in Sourcecraft.

Select a Source Store deployment
================================

Sourcecraft and the store infrastructure are still in development, so the Source Store has a staging and a production deployment. Many Sourcecraft commands interact with the Source Store endpoints and resources, but there is no default available for all. This page describes how to reconfigure Sourcecraft locally to select between the deployments.

A machine's environment variables determine which deployment is active, so we call them the staging and production *environments*.

Activate the production environment
-----------------------------------

The production environment is where the final, production-grade versions of projects exist. To activate the production environment, run:

.. literalinclude:: code/select-a-source-store-deployment/task.yaml
    :language: bash
    :start-after: [docs:prod-env]
    :end-before: [docs:end:prod-env]
    :dedent: 2

Activate the staging environment
--------------------------------

The staging environment is for experimentation, both on the projects and for Sourcecraft and Source Store infrastructure. To activate the staging environment, run:

.. literalinclude:: code/select-a-source-store-deployment/task.yaml
    :language: bash
    :start-after: [docs:staging-env]
    :end-before: [docs:end:staging-env]
    :dedent: 2

Check the environment
---------------------

To check which environment is active on a machine, run:

.. literalinclude:: code/select-a-source-store-deployment/task.yaml
    :language: bash
    :start-after: [docs:check-env]
    :end-before: [docs:end:check-env]
    :dedent: 2

The terminal returns ``PROD`` for the production environment and ``STAGING`` for staging.

If you're uncertain which commands are store-aware, run:

.. literalinclude:: code/select-a-source-store-deployment/task.yaml
    :language: bash
    :start-after: [docs:help]
    :end-before: [docs:end:help]
    :dedent: 2

Deactivate the environment
--------------------------

To stop using either Source Store environment, run:

.. literalinclude:: code/select-a-source-store-deployment/task.yaml
    :language: bash
    :start-after: [docs:deactivate]
    :end-before: [docs:end:deactivate]
    :dedent: 2
