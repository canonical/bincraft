.. meta::
    :description: Switch between the staging and production infrastructure when working with bins.


.. _how-to-work-different-infrastructures:

Work with different infrastructures
===================================

Bincraft and the store infrastructure are still in development, so the store has a staging and a production deployment. Many Bincraft commands interact with the store endpoints and resources, but there is no default available for all. This page describes how to reconfigure Bincraft locally to select between infrastructures.

A host's environment variables determine which deployment is active, so we call them the staging and production *environments*.


Activate the production environment
-----------------------------------

The production environment is where the final, production-grade versions of bins are sourced, built, and stored. To activate the production environment, run:

.. literalinclude:: code/work-different-infrastructures/task.yaml
    :language: bash
    :start-after: [docs:prod-env]
    :end-before: [docs:end:prod-env]
    :dedent: 2


Activate the staging environment
--------------------------------

The staging environment is for experimentation, both for test bins and internal developer testing. To activate the staging environment, run:

.. literalinclude:: code/work-different-infrastructures/task.yaml
    :language: bash
    :start-after: [docs:staging-env]
    :end-before: [docs:end:staging-env]
    :dedent: 2


Check the environment
---------------------

To check which environment is active on a host, run:

.. literalinclude:: code/work-different-infrastructures/task.yaml
    :language: bash
    :start-after: [docs:check-env]
    :end-before: [docs:end:check-env]
    :dedent: 2

The terminal returns ``PROD`` for the production environment and ``STAGING`` for staging.

If you're uncertain which commands are infrasturcture-aware, run:

.. literalinclude:: code/work-different-infrastructures/task.yaml
    :language: bash
    :start-after: [docs:help]
    :end-before: [docs:end:help]
    :dedent: 2


Deactivate the environment
--------------------------

To stop using either environment, run:

.. literalinclude:: code/work-different-infrastructures/task.yaml
    :language: bash
    :start-after: [docs:deactivate]
    :end-before: [docs:end:deactivate]
    :dedent: 2
