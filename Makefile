PROJECT=bincraft
# Define when more than the main package tree requires coverage
# like is the case for snapcraft (snapcraft and snapcraft_legacy):
# COVERAGE_SOURCE="bincraft"
UV_TEST_GROUPS := "--group=dev"
UV_DOCS_GROUPS := "--group=docs"
UV_LINT_GROUPS := "--group=lint" "--group=types" $(UV_DOCS_GROUPS)
UV_TICS_GROUPS := "--group=tics"

# If you have dev dependencies that depend on your distro version, uncomment these:
ifneq ($(wildcard /etc/os-release),)
include /etc/os-release
endif
ifdef VERSION_CODENAME
UV_TEST_GROUPS += "--group=dev-$(VERSION_CODENAME)"
UV_DOCS_GROUPS += "--group=dev-$(VERSION_CODENAME)"
UV_LINT_GROUPS += "--group=dev-$(VERSION_CODENAME)"
UV_TICS_GROUPS += "--group=dev-$(VERSION_CODENAME)"
endif

include common.mk

# Override `clean` from common.mk: keep the git-tracked .pyc test fixtures under
# the lint artifacts directory (required by the no_bytecode and post_run tests)
# while pycleaning everything else like the upstream target does.
.PHONY: clean
clean:  ## Clean up the development environment
	uv tool run pyclean -i=tests/integration/lint/data/python/artifacts .
	rm -rf dist build docs/_build docs/_linkcheck docs/reference/gen *.snap .coverage* .venv

.PHONY: format
format: format-ruff format-codespell format-prettier format-tombi format-pre-commit  ## Run all automatic formatters

.PHONY: lint
lint: lint-code lint-docs lint-twine  ## Run all linters

.PHONY: lint-code
lint-code: lint-ruff lint-ty lint-codespell lint-prettier lint-shellcheck lint-tombi  ## Run code-specific linters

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

# Rust toolchain installed when cargo is missing, matching the cargo version in Ubuntu 26.04.
RUST_TOOLCHAIN := 1.93

# Find dependencies that need installing
APT_PACKAGES :=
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
ifeq ($(shell which ruby),)
APT_PACKAGES += ruby
endif
ifeq ($(shell which bundler),)
APT_PACKAGES += ruby-bundler
endif

# Java
ifeq ($(wildcard /usr/share/doc/default-jdk),)
APT_PACKAGES += default-jdk
endif
# Maven
ifeq ($(wildcard /usr/share/doc/maven/copyright),)
APT_PACKAGES += maven
endif
ifeq ($(wildcard /usr/share/doc/libmaven-resources-plugin-java/copyright),)
APT_PACKAGES += libmaven-resources-plugin-java
endif
ifeq ($(wildcard /usr/share/doc/libmaven-compiler-plugin-java/copyright),)
APT_PACKAGES += libmaven-compiler-plugin-java
endif
ifeq ($(wildcard /usr/share/doc/libmaven-jar-plugin-java/copyright),)
APT_PACKAGES += libmaven-jar-plugin-java
endif
ifeq ($(wildcard /usr/share/doc/libmaven-install-plugin-java/copyright),)
APT_PACKAGES += libmaven-install-plugin-java
endif
ifeq ($(wildcard /usr/share/doc/libmaven-deploy-plugin-java/copyright),)
APT_PACKAGES += libmaven-deploy-plugin-java
endif
ifeq ($(wildcard /usr/share/doc/libmaven-shade-plugin-java/copyright),)
APT_PACKAGES += libmaven-shade-plugin-java
endif
ifeq ($(wildcard /usr/share/doc/libsurefire-java/copyright),)
APT_PACKAGES += libsurefire-java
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
ifeq ($(shell which gradle),)
	sudo snap install gradle --classic
endif
ifeq ($(shell which cargo),)
ifeq ($(shell which rustup),)
	sudo snap install rustup --classic
endif
	rustup toolchain install $(RUST_TOOLCHAIN) --profile minimal
	rustup default $(RUST_TOOLCHAIN)
endif

# If additional build dependencies need installing in order to build the linting env.
.PHONY: install-lint-build-deps
install-lint-build-deps:
ifeq ($(shell snap list | grep craft-sd),)
	sudo snap install craft-sd --beta
endif

# These overrides are necessary to generate docs for the craft-sd commands
.PHONY: docs
docs:
	CRAFT_SD_ENV="PROD" $(MAKE) docs-install
	CRAFT_SD_ENV="PROD" $(MAKE) -C docs html --no-print-directory

.PHONY: docs-auto
docs-auto:
	CRAFT_SD_ENV="PROD" $(MAKE) docs-install
	CRAFT_SD_ENV="PROD" $(MAKE) -C docs run --no-print-directory

.PHONY: docs-lint
docs-lint:  ##- Lint the documentation
ifneq ($(CI),)
	@echo ::group::$@
endif
	CRAFT_SD_ENV="PROD" $(MAKE) docs-install
	uv run $(UV_DOCS_GROUPS) sphinx-lint docs \
	--ignore docs/_dev \
	--ignore docs/_build \
	--ignore docs/reference/commands \
	--enable all \
	-d line-too-long,missing-underscore-after-hyperlink,missing-space-in-hyperlink
	$(MAKE) -C docs spelling --no-print-directory
	$(MAKE) -C docs woke --no-print-directory
	CRAFT_SD_ENV="PROD" $(MAKE) -C docs linkcheck --no-print-directory
ifneq ($(CI),)
	@echo ::endgroup::
endif

.PHONY: docs-%
docs-%:
	CRAFT_SD_ENV="PROD" $(MAKE) docs-install
	CRAFT_SD_ENV="PROD" $(MAKE) -C docs $(@:docs-%=%) --no-print-directory
