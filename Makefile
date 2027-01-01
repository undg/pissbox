.DEFAULT_GOAL := help

PYTHON ?= python3
PREFIX ?= $(HOME)/.local
export PYTHONDONTWRITEBYTECODE := 1
# Export values rather than interpolating user paths into shell commands.
export QUALITY_FILES = $(FILES)
export QUALITY_BASE = $(BASE)
export QUALITY_DRY_RUN = $(DRY_RUN)
export ARTIFACT_ARCHIVE = $(ARCHIVE)
export RELEASE_VERSION = $(VERSION)
export RELEASE_OS = $(OS)
export RELEASE_ARCH = $(ARCH)
export RELEASE_PI_NPM_DIR = $(PI_NPM_DIR)

.PHONY: release help install install-local bump-patch bump-minor bump-major build build-image build-image-all build-bridge build-bridge-all build-launcher build-launcher-all export-artifacts import-artifacts setup-quality-tools test test-go test-js test-python vet syntax check validate-kit coverage coverage-go coverage-js crap crap-go crap-js metrics mutation mutation-go mutation-js mutation-all fmt tidy

## help: Show available commands (default)
help:
	@awk '/^## / { line = substr($$0, 4); pos = index(line, ":"); printf "  %-22s %s\n", substr(line, 1, pos - 1), substr(line, pos + 2) }' $(MAKEFILE_LIST)
	@printf '\nMutation scope: BASE=origin/main or FILES="path ..." (required except mutation-all).\nUse DRY_RUN=1 to discover mutants and verify baseline tests without testing mutants.\nQuote paths with spaces inside FILES, e.g. FILES="\047host/bridge/my file.go\047".\nCRAP scope is optional; omitted means all supported source files.\n'

## install: Check dependencies, build this host's environment and link $PREFIX/bin/pissbox
install:
	PREFIX="$(PREFIX)" bin/install

## install-local: Shortcut for make install with PREFIX=$HOME/.local
install-local:
	PREFIX="$(HOME)/.local" bin/install

## bump-patch: Tag the next patch release
bump-patch:
	bin/bump patch

## bump-minor: Tag the next minor release
bump-minor:
	bin/bump minor

## bump-major: Tag the next major release
bump-major:
	bin/bump major

## build: Build the host launcher/bridge and build, save and import the host sandbox image
build: build-launcher build-bridge build-image

## build-image: Build, save and import the sandbox image for this host
build-image:
	bin/build-image

## build-image-all: Build and save amd64/arm64 images without importing (uses emulation)
build-image-all:
	bin/build-image --amd64 --arm64

## build-bridge: Build the Go bridge for this host
build-bridge:
	bin/build-bridge

## build-bridge-all: Cross-compile the bridge for macOS/Linux on amd64/arm64
build-bridge-all:
	bin/build-bridge --all

## build-launcher: Build the Go launcher for this host
build-launcher:
	bin/build-launcher

## build-launcher-all: Cross-compile the launcher for macOS/Linux on amd64/arm64
build-launcher-all:
	bin/build-launcher --all

## release: Build and package a portable release (VERSION, OS, ARCH, ARCHIVE required; PI_NPM_DIR optional; Python 3)
release:
	@test -n "$$RELEASE_VERSION" -a -n "$$RELEASE_OS" -a -n "$$RELEASE_ARCH" -a -n "$$ARTIFACT_ARCHIVE" || { echo 'Set VERSION, OS, ARCH and ARCHIVE' >&2; exit 1; }
	@case "$$RELEASE_OS/$$RELEASE_ARCH" in linux/amd64|linux/arm64|darwin/amd64|darwin/arm64) ;; *) echo 'OS must be linux or darwin; ARCH must be amd64 or arm64' >&2; exit 1 ;; esac
	PISSBOX_VERSION="$$RELEASE_VERSION" bin/build-launcher --all
	bin/build-bridge --all
	bin/build-image --release "$$RELEASE_VERSION" --"$$RELEASE_ARCH"
	@npm_dir="$$RELEASE_PI_NPM_DIR"; \
	if test -z "$$npm_dir"; then \
		npm_dir=$$(bin/build-release-npm --release "$$RELEASE_VERSION" --arch "$$RELEASE_ARCH") || exit $$?; \
	fi; \
	$(PYTHON) bin/release --version "$$RELEASE_VERSION" --os "$$RELEASE_OS" --arch "$$RELEASE_ARCH" --pi-npm-dir "$$npm_dir" --output "$$ARTIFACT_ARCHIVE"

## export-artifacts: Package runtime artifacts as .tar.gz (ARCHIVE=path required; needs Python 3)
export-artifacts:
	@test -n "$$ARTIFACT_ARCHIVE" || { echo 'Set ARCHIVE=path/to/artifacts.tar.gz' >&2; exit 1; }
	bin/artifacts --export "$$ARTIFACT_ARCHIVE"

## import-artifacts: Restore runtime artifacts without overwriting (ARCHIVE=path required; needs Python 3)
import-artifacts:
	@test -n "$$ARTIFACT_ARCHIVE" || { echo 'Set ARCHIVE=path/to/artifacts.tar.gz' >&2; exit 1; }
	bin/artifacts --import "$$ARTIFACT_ARCHIVE"

## setup-quality-tools: Cross-build Go tools and install npm quality tools (network required)
setup-quality-tools:
	bin/build-quality-tools --all
	$(PYTHON) tools/quality/run.py install-js

## test: Run Go, JavaScript and Python tests
test: test-go test-js test-python

## test-go: Run Go tests with race detection and no result cache
test-go:
	cd host && go test -race -count=1 ./...

## test-js: Run extension lifecycle suites (requires installed Pi)
test-js:
	node --test 'pi-agent/extensions/**/*.test.mjs' 'tests/**/*.test.mjs'

## test-python: Run launcher, setup and quality-wrapper regression tests
test-python:
	$(PYTHON) -m unittest discover -s tests -v

## vet: Run Go vet
vet:
	cd host && go vet ./...

## syntax: Check Bash syntax
syntax:
	for script in bin/pissbox bin/install bin/bump bin/build-image bin/build-release-npm bin/build-bridge bin/build-launcher bin/build-quality-tools sbx-kit/files/home/.pissbox/scripts/*.sh; do \
		bash -n "$$script" || exit; \
	done

## check: Run tests, vet, syntax and whitespace checks without modifying source
check: test vet syntax
	git diff --check

## validate-kit: Validate the kit with SBX (requires Docker sign-in)
validate-kit:
	sbx kit validate ./sbx-kit

## coverage: Generate fresh Go and JavaScript coverage reports
coverage: coverage-go coverage-js

## coverage-go: Generate Go coverage and HTML under .cache/coverage/go
coverage-go:
	$(PYTHON) tools/quality/run.py coverage-go

## coverage-js: Generate JS coverage, LCOV and HTML under .cache/coverage/js
coverage-js:
	$(PYTHON) tools/quality/run.py coverage-js

## crap: Report complexity, coverage and CRAP risk for both languages
crap: crap-go crap-js

## crap-go: Report Go CRAP risk (optional BASE or FILES)
crap-go:
	$(PYTHON) tools/quality/run.py crap-go

## crap-js: Report extension CRAP risk (optional BASE or FILES)
crap-js:
	$(PYTHON) tools/quality/run.py crap-js

## metrics: Generate fresh coverage and CRAP reports (no mutation testing)
metrics: crap

## mutation: Mutate selected Go and JS files (BASE or FILES required)
mutation: mutation-go mutation-js

## mutation-go: Mutate selected Go files; run the complete Go suite
mutation-go:
	$(PYTHON) tools/quality/run.py mutation-go

## mutation-js: Mutate selected extensions; run all extension suites
mutation-js:
	$(PYTHON) tools/quality/run.py mutation-js

## mutation-all: Deliberately mutate all supported Go and extension source files
mutation-all:
	$(PYTHON) tools/quality/run.py mutation-go --all
	$(PYTHON) tools/quality/run.py mutation-js --all

## fmt: Format Go source (modifies files)
fmt:
	cd host && go fmt ./...

## tidy: Tidy the Go module (modifies files)
tidy:
	cd host && go mod tidy -v
