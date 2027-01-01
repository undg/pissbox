# pissbox

<img width="512" height="279" alt="image" src="https://github.com/user-attachments/assets/2153ea65-a15d-49c3-970e-e1a6b3bb937e" />

Personal [Pi coding-agent](https://www.npmjs.com/package/@earendil-works/pi-coding-agent)
environment for Docker Sandboxes (`sbx`): a local Linux image, disposable
sandboxes, and shared host-owned Pi configuration and tool state.

## Start

For a prebuilt Linux/macOS release, see [portable releases](doc/portable-release.md)
for unpack/run instructions, shared-state boundaries, and manual cleanup. A
matching archive needs no Go, Make, Buildx, Python, or installer on its destination;
Docker, SBX **v0.54.0+** with Docker sign-in, Bash/standard utilities, and `tar`
remain required (`jq` for listing/deletion). The first ordinary launch imports
the bundled image into SBX automatically, without rebuilding it.

### Build from source

Host prerequisites: Make, Go **1.25+**, running Docker with buildx, SBX
**v0.54.0+** with Docker sign-in, and `jq`. Put Go's binary directory (`GOBIN`,
normally `~/go/bin`) on PATH, then from this checkout:

```bash
make install
```

`make install` checks prerequisites, validates the kit, builds the Go launcher
and host bridge, and builds/imports the image. It then links
`$PREFIX/bin/pissbox` to this checkout's `bin/pissbox` wrapper; `PREFIX`
defaults to `$HOME/.local`, and `make install-local` is the explicit shortcut
for that user-local installation. Set `PREFIX=/another/prefix` to link
elsewhere. It updates existing symlinks but refuses regular files/directories;
failed checks/builds preserve the old link. Keep the checkout in place. Missing
dependencies, login, and PATH changes remain manual (`bin/install --help`).
Optional [GitHub reads and draft-review tools](doc/github.md) require host `gh` with existing
GitHub.com authentication; the installer does not check or install it.
Optional [host clipboard copying](doc/clipboard.md) uses `pbcopy` (macOS),
`wl-copy` (Wayland), or `xclip`/`xsel` (X11). Its shell-command capture mode also
uses Bash/zsh and `tee`; these optional capabilities are not checked or installed.

Run `pissbox` from your project directory; use Pi's `/login` inside the sandbox
on first use. Use `pissbox -c` / `pissbox --continue`, or press `c` in the
existing-sandbox menu, to resume the previous Pi session for that workspace.
Menu letters act without Enter. `pissbox -s` / `pissbox --shell` skips the menu
and opens Bash instead of Pi, like pressing `s`. If no sandbox matches, it creates
one and finishes project setup before opening Bash.
Use `pissbox -r` / `pissbox --recreate` to replace the matching sandbox and
apply current configuration, mounts, and kit/image changes. It confirms deletion
of sandbox-local data; mounted host files and shared Pi sessions remain. Add `-c`
to resume Pi, or `-y` to skip confirmation. `--name NAME` targets that sandbox.
No existing match means ordinary creation. Creation failures are not retried.
Workspace edits persist on the host after sandbox removal.
`make build` builds without installing the launcher link; `make build-image`
builds only the image and needs no host Go or bridge.

For API keys, prefer SBX proxy-managed secrets when supported and configured:
keys stay on the host while the proxy authenticates requests. The agent can
read Pi's `auth.json` and environment variables passed directly into the sandbox.
For recurring credentials, define environment names, hosts, and host commands in
`${XDG_CONFIG_HOME:-$HOME/.config}/pissbox/config.toml` (override with
`PISSBOX_CONFIG`):

Few examples:

```toml
[secrets.GH_TOKEN]
host = "api.github.com"
command = "security find-generic-password -s gh-token -w"

[secrets.OPENAI_API_KEY]
host = "api.openai.com"
command = "op read op://Private/OpenAI/api-key"

[secrets.ANTHROPIC_API_KEY]
host = "api.anthropic.com"
command = 'bw get password "Anthropic API Key"'

[secrets.AWS_SECRET_ACCESS_KEY]
host = "*.amazonaws.com"
command = "secret-tool lookup service aws account default"

[secrets.OPENCODE_API_KEY]
host = "opencode.ai"
command = "pass show work/opencode"

[secrets.DEEPSEEK_API_KEY]
host = "api.deepseek.com"
command = "vault kv get -field=api_key secret/deepseek"
```

`bw` needs `BW_SESSION` available to SBX after `bw unlock`; `kpass` needs its
keyring cache configured for unattended runs.

Reference the placeholder from Pi settings, for example
`"apiKey": "${GH_TOKEN}"`. Entries accept only `host` and `command`; there is
no literal credential field. The launcher creates a schema-only starter file on
first use, never writes CLI secrets into it, and registers global entries for
every new sandbox. Existing sandboxes keep their registrations; run
`pissbox -rcy` to recreate the matching sandbox and resume Pi with the updated
config. `-y` skips confirmation; sandbox-local data is lost. Repeatable
`--secret ENV_NAME HOST COMMAND` remains available for one-off additions and
overrides a global entry with the same name. See
[proxy-managed secrets](doc/secrets.md) for the path rules, host matching,
command safety, and creation-only registration. This optional feature requires
SBX `secret set-custom --command` and `--placeholder` support (verified with
v0.50.0).

## Global network permissions

Add personal or company domains to the same host global configuration instead
of editing the kit:

```toml
[network]
allow = ["repo.mi.ihsmarkit.com", "api.deepseek.com"]
block = ["blocked.example.com", "*.untrusted.example.com"]
```

Allow rules extend the kit defaults; block rules take precedence. Both lists are
optional and apply only when creating a sandbox, not when attaching to one.
See [network permissions](doc/network.md) for patterns and lifecycle details.

## Host MCP and browser handover

New sandboxes start in static MCP mode with **no servers**. Pi's SBX gateway
connection is **OFF by default**, including after reload, resume, fork, and new
session. Use `/sandbox-mcp on` to connect ad hoc (with confirmation),
`/sandbox-mcp off` to disconnect, and `/sandbox-mcp status` to inspect the local
switch. `/mcp` reports the actual connection and tools.

Register trusted servers through SBX on the host. `pissbox --mcp-on=SERVER`
loads named servers into a new or existing sandbox and starts a new Pi with its
gateway ON. With `-c`, it loads the servers but leaves the resumed Pi OFF.
`--mcp-off=SERVER` unloads them from one existing sandbox and exits without Pi.
Both flags accept comma-separated names and can be repeated; their short forms are
`-m=SERVER` and `-M=SERVER`.

**Security:** `--mcp-on=all` uses `[mcp] servers` in the host global config, or
**every SBX-registered server** when that list is absent or empty. Those servers
may grant sensitive host access to all clients in the sandbox. `--mcp-off=all`
attempts every currently registered server; previously attached unregistered
servers may remain. Partial failures are reported without rollback.

See [MCP and authenticated browser handover](doc/mcp.md) for configuration,
host load/unload, and security boundaries.
Optional Chrome DevTools MCP runs on the host; its executable and browser are
not installed or checked by `bin/install`.

## Go launcher

`bin/pissbox` is a small Bash wrapper that selects the native Go launcher in
`.cache/bin/pissbox-<os>-<arch>` and executes it without changing arguments or
the caller's directory. Build explicitly after source changes; the wrapper never
rebuilds or falls back. A missing binary reports `bin/build-launcher`.
`pissbox --version` (or `-v`) prints the version stamped by `bin/build-launcher`
from `git describe`, with `-dirty` for an unclean checkout; it falls back to
Go's VCS build stamp, then `dev`.

```bash
make build-launcher      # Explicit native build
make build-launcher-all  # All four supported OS/architecture targets
make test-python         # Fresh Go executable with the production wrapper
```

Release tags use `vMAJOR.MINOR.PATCH`. `make bump-patch`, `make bump-minor`, and
`make bump-major` create the next annotated tag from the latest merged semver
tag, starting at `v0.0.0` when none exists. They require a clean tracked tree and
do not push; publish with `git push --follow-tags`.

Acceptance tests build a fresh candidate in isolated fixture storage and exercise
the production wrapper, rather than trusting a previously built executable.
`make check` also runs instrumented Go launcher tests. The former Bash launcher,
its host-side isolation helper, and dual-implementation test selection have been
removed; sandbox setup and shared schema validation still use Bash. See
[host development](host/README.md#launcher-verification). Real-host final
verification is still pending.

## Shell completion

The launcher uses Cobra for flags, help, and completion; configuration stays in
its existing typed TOML/schema loaders. There are no user-facing subcommands:
`help`, `completion`, `list`, and even `__complete` remain workspace names.
Flags may appear between workspace paths; `--` makes everything after it a path.

Build the launcher after updating (`make build-launcher`), then enable completion
in your **host shell**. No image rebuild or sandbox recreation is needed.

Zsh: add this after `autoload -Uz compinit; compinit` in `~/.zshrc`:

```zsh
source <(pissbox --completion zsh)
```

Bash: install/enable your shell's `bash-completion` package first, then add this
to `~/.bashrc` (or the startup file used by your interactive Bash):

```bash
source <(pissbox --completion bash)
```

Fish: generate its autoloaded completion file:

```fish
mkdir -p ~/.config/fish/completions
pissbox --completion fish > ~/.config/fish/completions/pissbox.fish
```

PowerShell: add this to `$PROFILE`:

```powershell
pissbox --completion powershell | Out-String | Invoke-Expression
```

Completion suggests flag names, supported shells, and directories for workspace
arguments, `--delete`, `--pissbox-pi-dir`, and `--pissbox-state-dir`. It does not
query sandbox names for `--name` or suggest secret arguments. The repeatable
`--secret ENV_NAME HOST COMMAND` syntax is unchanged. Help, script generation,
and completion requests do not read project/global configuration, execute secret
commands, or start the bridge. Only MCP server-name completion calls
`sbx mcp ls --json`, with a short timeout; other completion requests do not call
SBX. Completion scripts use an internal
leading `--complete` flag, not Cobra's reserved `__complete` subcommand.

The installer does not change shell startup files or install optional shell
completion dependencies. Regenerate saved completion files after launcher
updates; sourcing generated output at shell startup picks up updates directly.

## Transfer built artifacts

This is checkout-to-checkout transfer, not a complete relocatable release.
For complete archives, use the [portable release workflow](doc/portable-release.md).

Git carries the launcher, kit, and configuration. `bin/artifacts` transfers only
untracked runtime artifacts between checkouts, without rebuilding or downloading
the installed Pi package. It requires **Python 3** on the exporting and importing
machines; normal installation and launching do not require Python.

```bash
# Source checkout; output paths are relative to the caller's working directory.
make export-artifacts ARCHIVE=runtime.tar.gz
# Transfer runtime.tar.gz to the destination machine, then in its checkout:
make import-artifacts ARCHIVE=runtime.tar.gz
bin/build-image --register  # Import this host architecture's restored image into SBX
```

Both Make targets require `ARCHIVE=...` and appear in `make help`.
Direct script usage supports `bin/artifacts --export FILE` / `--import FILE`,
`--export=FILE` / `--import=FILE`, and short flags `-e FILE` / `-i FILE`. Use matching Git revisions on both machines. Stop Pi and
builds during transfers. Only import packages from trusted sources.

The single allowlist in `bin/artifacts` defines archive paths and their placement:

- `.cache/images/pissbox-local-{amd64,arm64}.tar` and `pissbox-local.tar` symlink.
- `.cache/bin/go-bridge-{darwin,linux}-{amd64,arm64}` bridge binaries.
- `.cache/bin/pissbox-{darwin,linux}-{amd64,arm64}` launcher binaries.
- `pi-agent/npm/package.json`, `package-lock.json`, and `node_modules/`.

Missing source artifacts are skipped; an empty export fails. The gzip archive
preserves executable permissions and relative symlinks. Credentials, sessions,
tracked configuration, generated settings links, general caches, and indexes
are not included. The search model is already in the image. Packages can still
contain private/proprietary dependencies: review before sharing publicly.

Export refuses an existing output file. Import validates archive paths, links,
and destination conflicts before writing, and refuses existing artifacts rather
than merging or overwriting them. It restores into the checkout containing the
script, regardless of the caller's directory. An interrupted or failed write can
leave partial artifacts; inspect these before retrying. Nothing loads an image,
recreates a sandbox, installs dependencies, or changes the launcher link
automatically. The destination still needs Docker/SBX, plus `jq` for sandbox
listing and deletion. Supply the image and bridge binaries matching its
architecture, including the launcher binary; installed sandbox npm dependencies
must also support that architecture. A packaged host does not need Go to launch.

## Machine-local skills

Keep skills that should not travel with this checkout under
`${XDG_CONFIG_HOME:-$HOME/.config}/pissbox/skills/<name>/SKILL.md` on the host.
The launcher mounts that directory when it exists and the kit exposes it through
sandbox-local `~/.agents/skills/pissbox-local/`, which Pi discovers recursively.
Shared Pi settings and skills are unchanged. Only the `skills` directory is
mounted, not its parent or the host's global config file. `PISSBOX_CONFIG` changes
the global config file location, not the skills directory.

Create the directory before launching a new sandbox. Existing sandbox mounts do
not change on attach; use a new name or explicitly recreate when adding this
mount to an old sandbox. Once mounted, skill edits need only Pi's `/reload`.
Avoid names already used by shared or project skills: Pi keeps the first found
and warns on collisions. These files are outside the checkout and artifact
exports; exclude them separately from any home-directory synchronization.

## Work across directories

The first directory is primary; additional directories are mounted read-write:

```bash
pissbox . ~/.config/opencode ~/.config/pi
```

See [project configuration (`.pissbox.toml`)](doc/project-configuration.md)
for recurring mounts, first-time setup, and dependency isolation.

## Optional agent tools

`make build` already includes the host bridge. To rebuild only the bridge:

```bash
make build-bridge  # Current host; requires Go 1.25+
bin/pissbox
```

The bridge adds `agent_list` and `agent_send` for discovery and addressed
Pi-to-Pi messaging across active launches. The bridge assigns unique single-word
callsigns from the host-owned 50-name list embedded from `host/bridge/agent-names.txt`
across all registered projects, reserving names for unresponsive agents too.
Pi requests a name without supplying a pool or generating a local fallback.
Changing the list requires rebuilding/reloading the host bridge.
Only when all 50 are occupied do new agents get two different names from the
same pool (2,450 ordered pairs). A host-only embedded SQLite registry saves
session preferences and reuses them on resume when available; existing live
agents are not renamed. No SQLite CLI or C toolchain is required. The
bridge keeps `name` as the session title and adds a separate `agentName`
callsign; `agent_list` includes unresponsive peers with availability and last-seen
time. Heartbeat gaps do not unregister agents, and messaging reconnects automatically
when transport returns. Active launchers restore their registrations when a
compatible bridge returns; explicit bridge stop stays stopped. Use
`agent_send({ to })` with the callsign or exact agent ID. Delivery defaults to
follow-up; set `delivery: "steer"` for urgent coordination between tool calls.
Both modes remain peer-agent content, not user instructions. Herd is not
required; when launched inside Herd, the sidebar displays `pissbox: Aiden`
(or `pissbox: Aiden Jasper`) alongside working, idle, and blocked states.
`bin/pissbox --bridge-stop` explicitly stops the host bridge without removing
sandboxes; use it when recovering from a protocol mismatch or for the first
upgrade from a daemon without reload support. `bin/pissbox --bridge-reload`
replaces the daemon without releasing agent addresses or Herd panes and re-reads
the global configuration, including vault tables. In-flight sends and vault
writes can still fail as indeterminate; never resend them automatically.
`make build-bridge-all` cross-compiles for macOS/Linux on arm64/amd64. See the
[bridge guide](host/README.md) for setup and daemon lifecycle.

The bridge exposes PR lists/details, diffs, discussion, review-thread IDs, and CI
checks through `github_pr_*`, plus Actions run/job details and job logs through
`github_run_view` and `github_job_logs`, using host `gh` authentication. Give an
agent an Actions run/job URL to diagnose failures. Reads are explicit and
paginated, without polling or arbitrary command passthrough. On explicit request,
`github_pr_draft_review` adds pending inline threads/replies, preserves an existing
pending review, checks the selected head/base revisions, and opens the PR on the
requesting launch's desktop after confirmed success. Only you submit the review
in GitHub. Partial or uncertain writes are never automatically retried.
See [GitHub tools](doc/github.md).

The write-only `clipboard_copy({ text })` tool copies text to your host clipboard
using `pbcopy`, `wl-copy`, `xclip`, or `xsel`, with platform-aware fallback. Agents
are instructed to copy a single command for you automatically; `shellCommand: true`
prepares a Bash/zsh wrapper that displays output and copies it back for your reply.
The bridge never executes that command. `Alt+V` can also paste a host clipboard
image into Pi; reads are enabled by default and can be disabled in host config.
See [host clipboard](doc/clipboard.md) for security details.

The bridge also provides shared host-only Markdown vaults through `vault_*`
tools and the `vault-manager` skill. Configure `[vault.<name>]` tables in the
host global config; vaults are never mounted by this feature. Notes are saved
immediately, with automatic single-note history in Git-enabled repositories.
Obsidian is optional, used only to open notes on your desktop. Host Git is needed
for that history; opening requires Obsidian and macOS `open` or Linux `xdg-open`.
See the [vault guide](doc/vault.md) for configuration, safety, and limits.

New interactive sessions also generate a title from the first prompt. Use
`/skill:session-name` to refresh it from the conversation, or `/name My title`
for a manual rename. Automatic naming makes a small additional model request.

The `context-footer` extension shows estimated current context tokens instead of
Pi's percentage, for example `147k/1.1M (auto)`. The context field is green below
**80,000 tokens**, orange from **80,000 to below 150,000**, and red at **150,000 or
more**, regardless of window size. Green and red use the theme's success/error
colours; orange is explicit. Unknown usage after compaction shows a dim `?`.
Session token/cache/cost totals, model/thinking level, and extension statuses remain
visible. Session titles use the theme's accent colour; the path and branch stay dim.
The extension changes display only, not automatic compaction thresholds.

A third footer line starts with the agent callsign, then shows a live activity
timer: `Aiden Jasper · working 2m14s` during a run, then
`Aiden Jasper · idle 12m0s` for time since it finished (including interrupted
runs). The right side shows `sent 14:30 · done 14:32 · took 2m14s`; `done` and
`took` stay unknown during a run. Timing covers tools and automatic continuations
until the agent settles; `sent` tracks the latest user message, not terminal focus.
Idle time is unknown until a completed run has been recorded.
Completed timing is saved as display-only session metadata and restored on
resume or reload. Run `/reload` in an existing Pi instance to load the extension.
This uses Pi's shared extension-status line; other status extensions can consume
its space.

## Development

Run from the checkout root. Tests require Go 1.25+, Node.js, Python 3, Pi,
`tomljson`, and `jq` installed on PATH; no Pi login is needed. JavaScript suites
live beside their extensions as `*.test.mjs`; ordinary tests, coverage, and mutation baselines
all discover them recursively. Shared helpers and fixtures remain in `tests/`.

```bash
make help        # All targets and scope options; also the default for make
make check       # Go/JS/Python tests, Go vet, Bash syntax, whitespace checks
make setup-quality-tools  # Install pinned quality tools into shared state
make coverage    # Fresh Go and JavaScript coverage reports
make metrics     # Fresh coverage plus complexity and CRAP risk reports
make mutation-js FILES="pi-agent/extensions/pissbox-bridge.js"
make mutation-go FILES="host/bridge/mailbox.go"
```

### Local package registry configuration

The committed `mise.toml` optionally loads `.env` from the checkout root. Keep
machine-specific `GOPROXY`, `GOAUTH`, `NPM_CONFIG_REGISTRY`, and
`NPM_CONFIG_USERCONFIG` overrides there; `.env` is ignored by Git. Without it,
Go and npm retain their existing environment and defaults. Do not put credential
values in `.env`: authentication helpers and npm configuration should reference
credentials already supplied by the environment. Keep checksum verification enabled.

Use mise to apply the configuration to the complete command, including Make's
subprocesses; plain `make` does not load `.env` itself:

```bash
mise exec -- make setup-quality-tools
mise exec -- make check
```

To share one local file across worktrees, keep it in the main checkout and add
this line to the local `.wk.toml` setup hook (for worktrees under `.wk/<name>`):

```sh
if [ -f ../../.env ]; then ln -s ../../.env .; fi
```

Keep referenced authentication configuration outside disposable worktree caches.
Mise is optional for development; an already-configured shell can still run the
ordinary Make commands directly.

### Quality tooling

`make check` does not install quality tools or run mutation testing. `make setup-quality-tools`
installs Gremlins and go-crap for Go, plus StrykerJS, c8, and crap4ts for
JavaScript. Building these tools requires Go 1.26.2+ (or automatic toolchain
download); JavaScript quality tooling requires Node 22+ and npm.

Mutation targets require exact `FILES` or a `BASE` Git ref; `FILES` overrides
`BASE`. Scope limits mutated source files, not the test suite. Reports live under
`.cache/coverage/`, `.cache/crap/`, and `.cache/mutation/`.
See the [quality guide](tools/quality/README.md) for selection previews, dry runs,
report interpretation, and tool versions.

`make build-image` builds, saves, and imports the host-architecture sandbox image.
`make build-image-all` builds and saves both amd64 and arm64 archives without
importing them; the foreign architecture uses emulation. Use `bin/build-image`
directly for custom flags or archive registration. `make validate-kit` separately
validates the kit with SBX and requires Docker sign-in.

## Guides

- [GitHub PR reads and pending review drafts through the host bridge](doc/github.md)
- [Host clipboard copying and image paste](doc/clipboard.md)
- [Usage, settings, and sandbox lifecycle](sbx-kit/README.md)
- [Image builds, optional CA, and bundled search model](sbx-kit/README.image.md)
- [Shared Linux tool state](sbx-kit/SHARED-DIRECTORIES.md)
- [Agent messaging, optional Herd lifecycle bridge, and Go cross-builds](host/README.md)
- [Known issues](KNOWN_ISSUES.md)
- [Development rules and verification](AGENTS.md)
- [Make targets, scoped mutation testing, coverage, and CRAP metrics](tools/quality/README.md)
