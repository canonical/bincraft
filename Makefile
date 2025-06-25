PROJECT=sourcecraft
UV_TEST_GROUPS := "--group=dev"
UV_DOCS_GROUPS := "--group=docs"
UV_LINT_GROUPS := "--group=lint" "--group=types"

ifneq ($(wildcard /etc/os-release),)
include /etc/os-release
endif
ifdef VERSION_CODENAME
UV_TEST_GROUPS += "--group=dev-$(VERSION_CODENAME)"
UV_DOCS_GROUPS += "--group=dev-$(VERSION_CODENAME)"
UV_LINT_GROUPS += "--group=dev-$(VERSION_CODENAME)"
endif

include common.mk

.PHONY: format
format: format-ruff format-codespell format-prettier  ## Run all automatic formatters

.PHONY: lint
lint: lint-ruff lint-codespell lint-mypy lint-prettier lint-pyright lint-shellcheck lint-docs lint-twine  ## Run all linters

.PHONY: pack
pack: pack-pip  ## Build all packages

.PHONY: pack-snap
pack-snap: snap/snapcraft.yaml  ##- Build snap package
ifeq ($(shell which snapcraft),)
	sudo snap install --classic snapcraft
endif
	snapcraft pack

.PHONY: publish
publish: publish-pypi  ## Publish packages

.PHONY: publish-pypi
publish-pypi: clean package-pip lint-twine  ##- Publish Python packages to pypi
	uv tool run twine upload dist/*

# Find dependencies that need installing
APT_PACKAGES :=
ifeq ($(shell which cargo),)
APT_PACKAGES += cargo
endif
ifeq ($(wildcard /usr/include/libxml2/libxml/xpath.h),)
APT_PACKAGES += libxml2-dev
endif
ifeq ($(wildcard /usr/include/libxslt/xslt.h),)
APT_PACKAGES += libxslt1-dev
endif
ifeq ($(wildcard /usr/share/doc/python3-venv/copyright),)
APT_PACKAGES += python3-venv
endif
ifeq ($(wildcard /usr/share/doc/libgit2-dev/copyright),)
APT_PACKAGES += libgit2-dev
endif
ifeq ($(shell which mvn),)
APT_PACKAGES += maven
endif

# Used for installing build dependencies in CI.
.PHONY: install-build-deps
install-build-deps: install-lint-build-deps
ifeq ($(APT_PACKAGES),)
else ifeq ($(shell which apt-get),)
	$(warning Cannot install build dependencies without apt.)
	$(warning Please ensure the equivalents to these packages are installed: $(APT_PACKAGES))
else
	sudo $(APT) update
	sudo $(APT) install $(APT_PACKAGES)
endif
ifeq ($(shell snap list | grep craft-sd),)
	sudo snap install craft-sd --beta
endif

# If additional build dependencies need installing in order to build the linting env.
.PHONY: install-lint-build-deps
install-lint-build-deps:

# This override is necessary to enable craft-sd
.PHONY: docs
docs:
	STORE_PUBLISHER_GW=docs uv run $(UV_DOCS_GROUPS) sphinx-build -b dirhtml -W $(DOCS) $(DOCS_OUTPUT)

.PHONY: docs-auto
docs-auto:
	STORE_PUBLISHER_GW=docs uv run --group docs sphinx-autobuild -b dirhtml --open-browser --port=8080 --watch $(PROJECT) -W $(DOCS) $(DOCS_OUTPUT)

# Update the current uv lockfile and pip requirements based on pyproject.toml constraints
# This will not update dependencies unless necessary due to pyproject.toml declarations
.PHONY: deps-lock-python-packages
deps-lock-python-packages: _uv-lock _deps-pip-requirements

# Upgrade all Python packages to their latest version, as constrained by pyproject.toml
.PHONY: deps-upgrade-python-packages
deps-upgrade-python-packages: _uv-upgrade _deps-pip-requirements

# Name for the requirements file in _deps-pip-requirements
FREEZE_OUTPUT ?= frozen-requirements.txt
# Extra arguments to "uv export" in _deps-pip-requirements
FREEZE_EXTRA_ARGS ?=

# Generate a requirements file based on uv.lock
# Should only be used by other make targets and CI; use "deps-lock-python-packages" instead
.PHONY: _deps-pip-requirements
_deps-pip-requirements:
	uv export --quiet --no-hashes --no-dev --no-emit-workspace $(FREEZE_EXTRA_ARGS) > $(FREEZE_OUTPUT)

# Update the uv lockfile based on pyproject.toml
# Should only be used by other make targets and CI; use "deps-lock-python-packages" instead
.PHONY: _uv-lock
_uv-lock:
	UV_FROZEN=false uv lock

# Update all Python packages to their latest version, as constrained by pyproject.toml
# Should only be used by other make targets and CI; use "deps-upgrade-python-packages" instead
.PHONY: _uv-upgrade
_uv-upgrade:
	UV_FROZEN=false uv lock --upgrade
