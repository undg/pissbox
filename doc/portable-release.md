# Portable releases

A portable release is a complete runtime, not a source checkout or an
[artifact transfer](../README.md#transfer-built-artifacts). Choose the archive
matching the host OS (Linux or macOS) and CPU (`amd64` or `arm64`). Pi and its
bundled dependencies run inside Linux on both host operating systems; their CPU
architecture must still match the image.

## Host requirements

Use a running Docker installation, SBX **v0.54.0+** with Docker sign-in, Bash
and standard shell utilities, including `tar` for extraction. Sandbox
listing/deletion needs `jq`. Running a
prebuilt release does not require Go, Make, Buildx, Python, a source checkout,
or running the installer. Optional host tools retain their own requirements:
[GitHub](github.md), [clipboard](clipboard.md), [MCP](mcp.md), and
[secret commands](secrets.md).

## Unpack and run

Only extract trusted releases. Create a new empty directory and unpack there;
archives contain `bin/`, `pi-agent/`, and other runtime paths directly, without
an enclosing directory. Keep their relative layout intact.

```bash
mkdir -p "$HOME/portable"
mkdir "$HOME/portable/pissbox-v1.2.3"
tar -xzf /path/to/pissbox-v1.2.3-linux-amd64.tar.gz -C "$HOME/portable/pissbox-v1.2.3"
"$HOME/portable/pissbox-v1.2.3/bin/pissbox" --name portable-v1-2-3 /path/to/project
```

Run the extracted `bin/pissbox` directly; do not run the installer or replace
your existing launcher symlink just to test a release. Use a new sandbox name.
Moving the directory later does not change mounts of existing sandboxes.

After configuration validation, an ordinary launch checks the exact release
image tag with `sbx template ls --quiet` and imports the bundled image using
`sbx template load FILE` when absent. This is a prebuilt-image import, not a
build. Query or import failure stops launch; fix the reported problem and run
again to retry. Help and management-only paths do not import images. Existing
sandbox attaches do not recreate sandboxes or change their mounts.

A release contains `release.json` with its version, host target, image tag, and
image archive path. Its tag is `pissbox:release-<version>-<arch>` and its bundled
image is `.cache/images/pissbox-release-<arch>.tar`. Keep the metadata, kit, and
image together. Checkouts without release metadata retain their ordinary flow.

## Build a release

Build from a Git checkout with Git and Python 3 available, plus the existing
source-build prerequisites. Package-only `bin/release` also needs Git and
Python 3: it selects tracked runtime files with `git ls-files`. Neither is
required on the destination. Build a Linux amd64 release with:

```bash
mkdir -p build

make release \
  VERSION=v1.2.3 \
  OS=linux \
  ARCH=amd64 \
  ARCHIVE="$PWD/build/pissbox-v1.2.3-linux-amd64.tar.gz"
```

The distributable archive goes into the gitignored `build/` directory;
intermediate binaries and images remain in `.cache/`.
`VERSION`, `OS`, `ARCH`, and `ARCHIVE` are required. This builds host binaries
and the versioned Linux image, then runs `npm ci --include=optional` inside that
image using the tracked manifests in `tools/release/npm/`. The prepared tree is
written to a fresh `.cache/release-npm/linux-<arch>.*` directory and bundled
automatically. Existing `pi-agent/npm` dependencies and npm credentials are
not copied or changed. No image is imported into SBX on the build machine.

To build a macOS Apple Silicon release **on Linux**, use:

```bash
mkdir -p build

make release \
  VERSION=v1.2.3 \
  OS=darwin \
  ARCH=arm64 \
  ARCHIVE="$PWD/build/pissbox-v1.2.3-darwin-arm64.tar.gz"
```

No Mac is needed for the build. Cross-CPU builds use the existing Docker binfmt
emulation setup, which requires privileged container support and may be slow.
Image build/emulation or npm installation failures stop the release. Dependency
installation needs network access; npm credentials are not forwarded.

`PI_NPM_DIR=/path/to/prepared/npm` is an optional override to skip automatic
dependency installation. Use it only for a tree prepared for the selected Linux
CPU. Updating release dependencies means updating the tracked npm manifests
and lockfile, not your generated `pi-agent/npm` directory. The default manifests
cover the npm packages configured in the bundled settings profiles, not arbitrary
extra packages installed in a local Pi directory.

Use a new immutable lowercase `VERSION` for every changed image/runtime. IDs
start with a lowercase letter or digit and otherwise contain lowercase letters,
digits, dots, underscores, or hyphens. Reusing an ID can select an already-imported
older image.

To package already-built artifacts without building them:

```bash
mkdir -p build

bin/release \
  --version v1.2.3 \
  --os linux \
  --arch amd64 \
  --pi-npm-dir /path/to/linux-amd64/npm \
  --output "$PWD/build/pissbox-v1.2.3-linux-amd64.tar.gz"
```

Use `darwin` for macOS host binaries; the image and Pi dependencies remain
Linux. The package-only command requires npm dependencies already prepared for
the selected image CPU, including native packages; unlike `make release`, it
does not install dependencies. Validation checks declared OS/CPU restrictions,
required package presence, and selected GNU optional native packages; it does not prove native ABI
compatibility or runtime behavior. Test the prepared tree on each target CPU.
Archives contain only the selected host OS/CPU binaries and
matching image, and packaging fails when required artifacts are missing.
Review dependency contents before distribution; private dependencies can remain
private even when credentials are excluded. Optional extension references absent
from the release are omitted from staged settings with a warning; source
settings are not rewritten.

## What is shared

Relocation is not isolation. Each extracted release normally has its own Pi
directory. Archives exclude credentials, sessions, generated settings links,
and runtime state; authenticate with Pi's `/login` inside a new sandbox.
Intended settings profiles and runtime dependencies are included.

Default tool caches/state, global host configuration, machine-local skills,
Docker/SBX resources, and the per-user host bridge remain shared. Optional tool
authentication and secret-command helpers remain machine-local. Selected project
directories are live host mounts, not copies.

The bridge coordinates host tools and agent messages; it does not transfer Pi
conversation history. Sharing sessions and Pi credentials requires explicitly
selecting the same Pi directory with `--pissbox-pi-dir PATH`; sharing caches or
the bridge alone does not share them. Do not expect two release versions to
replace an incompatible running bridge automatically: compatibility errors
require an explicit operator decision.

## Manual cleanup

Nothing automatically deletes old releases, images, or sandboxes. Inventory
first:

```bash
sbx ls
sbx template ls
docker image ls
```

These are separate storage locations:

| Location | Contents | Cleanup boundary |
| --- | --- | --- |
| Release `.tar.gz` | Distribution archive | Remove only after retaining any needed rollback copy. |
| Extracted release | Runtime, bundled image archive, and subsequently created Pi state | Back up sessions/settings/authentication first; existing sandboxes may still mount this directory. |
| SBX template store | Imported image used for new sandboxes | Remove only an obsolete release's exact image tag after checking sandbox use. |
| Docker image store | Images loaded or built through Docker | Independent of SBX templates; may not contain an image imported directly into SBX. |
| Shared state and host configuration | Tool caches, global configuration, skills, bridge state | Not release debris; leave untouched when removing one release. |

For an image tag you have identified as obsolete, the targeted commands are:

```bash
sbx template rm IMAGE_TAG
docker image rm IMAGE_TAG
```

Replace `IMAGE_TAG` with the exact release tag, not `pissbox:local` or a wildcard.
Do not add force flags or use broad prune/reset commands to bypass references.
Removing a Docker image does not remove the SBX copy, and removing a template
does not remove an extracted archive. Retain the bundled image archive while
you may need the release again.

Existing sandboxes retain their original kit/mounts; launching another release
does not update them. Before deleting an extracted directory or retiring its
image, finish with sandboxes using it. Explicit sandbox deletion loses
sandbox-local data; mounted host files survive, but that does not protect
sessions stored in a Pi directory you later delete. Back up anything needed
before deleting a sandbox or release directory.

The basic template list/load/remove commands are documented in the official
[SBX CLI reference](https://docs.docker.com/reference/cli/sbx/template/).
Cleanup commands were checked against that reference and Docker CLI help, not
executed against real host resources. Consult the installed SBX help before
cleanup if its command surface differs.
