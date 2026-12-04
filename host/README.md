# Host Go code

The `pissbox/host` module keeps the bridge executable in `cmd/pissbox-bridge`
and its transport implementation and colocated tests together in `bridge/`.
Host services live under `bridge/services/`; the bridge owns their mailbox
adapters and worker queues, not their domain logic. They share the host module
and daemon, not separate processes. The default Go launcher lives in
`cmd/pissbox` and `launcher/`.

```text
host/
├── cmd/
│   ├── pissbox/
│   └── pissbox-bridge/
├── config/
├── bridge/
│   └── services/
│       ├── clipboard/
│       ├── github/
│       └── vault/
└── launcher/
```

The pure host configuration library lives in `host/config`: it owns the global
schema for secrets, network permissions, and vaults; TOML and JSON Schema
validation; path resolution; and starter file creation. It never calls SBX or
executes configured commands. Global network allow/block lists extend kit
permissions through a temporary v2 mixin at creation time; see
[network permissions](../doc/network.md).
`bin/pissbox` only resolves symlinks, selects the native binary, and execs it.

Optional host-side bridge providing addressed Pi-to-Pi messaging plus Herd sidebar
state and Herd's existing completion/attention notifications.
One persistent daemon per host OS user, shared across checkouts and state roots.
No MCP endpoint, HTTP listener, service manager, or third-party Go dependencies.

## Build

Requires **Go 1.25+ on the build machine only** (for rooted atomic rename):

```bash
make build-bridge      # Current host OS and CPU
make build-bridge-all  # darwin/linux × arm64/amd64, from either OS
```

Binaries go to the ignored `.cache/bin/go-bridge-<os>-<arch>` paths.
All builds use `CGO_ENABLED=0`; Linux can cross-compile macOS binaries without
an Apple SDK. Packaged hosts need only their matching binary, not Go. Building
for another target does not test its runtime behavior.

The launcher selects the binary from this checkout, independently of a custom
`PISSBOX_STATE_DIR`. It never compiles or installs tools automatically.

## Launcher verification

```bash
make build-launcher      # Explicit native build; also included in make build/install
make build-launcher-all  # darwin/linux × arm64/amd64
make test-python         # Fresh Go acceptance executable and production wrapper
```

Launcher binaries use `.cache/bin/pissbox-<os>-<arch>`. The wrapper never builds
or falls back; a missing/non-executable binary reports `bin/build-launcher`.
Both host build scripts select the native host despite inherited GOOS/GOARCH.
Artifact export/import includes all four launcher and unchanged bridge filenames.
Python acceptance tests build one fresh isolated Go executable per run and copy
it with the production wrapper into fixture checkouts; they never depend on
installed artifacts. Fixtures use public resources, not the developer checkout's
project config or Pi credentials. The legacy launcher and temporary
implementation-selection harness have been removed.
The Go launcher locates resources relative to its resolved executable under
`.cache/bin/`, preserves the caller's directory, and invokes the bridge as a
separate CLI process. Global secret configuration uses the Go-only
`github.com/BurntSushi/toml` and `github.com/santhosh-tekuri/jsonschema/v6`
dependencies with an embedded schema; no new host CLI dependency was added.
The launcher parses project configuration in Go; host `jq` remains necessary
only for listing and deleting sandboxes.

Go subprocess tests re-execute the instrumented test binary, including signal
forwarding and bridge cleanup. Linux PTY tests check single-key mode, terminal
restoration, and descriptor identity; Python PTY cases also run against the real
candidate. See the migration plan for remaining platform/manual verification.

## Use

Build, then launch `bin/pissbox` from any terminal. Agent discovery and messaging
work without Herd. Inside Herd the launcher additionally binds `HERDR_SOCKET_PATH`
and `HERDR_PANE_ID` when `HERDR_ENV=1`. An incomplete Herd binding warns but leaves
messaging enabled. Missing binaries/extensions and startup failures warn without
preventing Pi from starting.

The selected Pi directory must contain `extensions/pissbox-bridge.js` and the
helpers under `extensions/lib/`: `agent-messaging.js`, `agent-lifetime.js`,
`agent-identity.js`, `vault-tools.js`, `github-tools.js`, and `clipboard-tools.js`.
The repository's default `pi-agent/` already does; alternate Pi directories need
these resources too. Pi discovers the root extension automatically. These files
are plain JS; tests use Node and Go, not a TS compiler. Pi contains no name pool
or allocation policy; it requests its name from the host bridge.

```text
launchers → host control socket → persistent Go daemon
                                  ├─ mailbox A → Herd pane A
Pi lifecycle → atomic events ─────└─ mailbox B → Herd pane B
```

Herd's sidebar shows `pissbox: Aiden` (or `pissbox: Aiden Jasper` when single
names are exhausted). The lifecycle binding stays the custom agent `pissbox-pi`,
source `pissbox:pi`, so cleanup and daemon reload do not depend on a display name.
The bridge uses `pane.report_metadata` with `display_agent`, guarded by both the
agent and lifecycle source. Herd accepts spaces and colons in this presentation
field; no alternate label format is attempted. This requires Herd's metadata API.
The official Pi identity depends on native host process detection, which cannot
see Pi inside SBX. The example Herd-managed extension is not used by this bridge.

The extension reports idle at startup, working at agent start, blocked during
blocking extension UI prompts, and idle only after `agent_settled` confirms no
automatic continuation remains. It releases on session shutdown. Headless Pi
sessions do not report. This needs a Pi version exposing `agent_settled` and
`ui_prompt_start`/`ui_prompt_end`; ordinary model/tool output is not inspected.

The launcher registers a fresh mailbox with its launcher PID and an optional,
complete host-owned Herd socket/pane binding. Normal exit unregisters that opaque
registration ID, drains final events, and best-effort releases only its own Herd agent. The daemon also polls
owner PID liveness for launcher crashes. Duplicate mailbox or socket/pane bindings
are refused, including while the old registration is draining. Workers are
independent: one failed Herd connection or mailbox cannot stall the other panes.

The daemon survives launcher exit and can remain idle indefinitely. It does not
supervise or stop sandbox Pi. Reattaching through the launcher's Pi choice gets
a new registration and mailbox; shell/quit/delete do not register another.
Help/list/delete commands never contact the daemon. Direct `sbx run` bypasses
this integration.

The bridge also exposes write-only `clipboard_copy({ text })` through host
`pbcopy`, `wl-copy`, `xclip`, or `xsel`. Each launch supplies its own host desktop
connection environment over the control socket; daemon reload preserves it.
Clipboard operations run in a separate serialized worker. Writes never read
existing clipboard contents. Image-only reads are enabled by default and can be
disabled per launch through host configuration. With `shellCommand: true`, the
service prepares (but does not execute) a Bash/zsh command that displays stdout/stderr and copies
the output back.
Pi guidelines request automatic use for a single command handed to the user.
See [host clipboard](../doc/clipboard.md) for backend selection, optional
dependencies, and failure semantics.

## Daemon control and restart

The runtime directory is Go's per-user cache directory plus `pissbox/bridge`:
`~/Library/Caches/pissbox/bridge` on macOS; `$XDG_CACHE_HOME/pissbox/bridge` on
Linux, or `~/.cache/pissbox/bridge` when XDG is unset. It is independent of the
checkout and `PISSBOX_STATE_DIR`. It must be owned by the current user with mode
0700. `control.sock` is host-only, mode 0600; `daemon.lock` holds an OS flock for
the daemon's lifetime. A versioned handshake checks readiness. PID/socket files
alone never establish ownership. Concurrent starters converge on the lock holder;
a stale socket is recovered only under the lock. Standard streams are detached
from the launcher's terminal and pipes.

Use the matching binary for your host (example: macOS arm64):

```bash
.cache/bin/go-bridge-darwin-arm64 ensure  # Start if absent; otherwise check compatibility
.cache/bin/go-bridge-darwin-arm64 status  # JSON: protocol version, PID, registration count
.cache/bin/go-bridge-darwin-arm64 reload  # Hand off registrations and replace the daemon
.cache/bin/go-bridge-darwin-arm64 stop    # Explicitly stop and release all registrations
```

`register --mailbox DIR --owner-pid PID [--herdr-socket PATH --herdr-pane ID] [--no-clipboard-images]`
ensures the daemon, then prints an opaque ID after mailbox readiness is installed.
`reconnect` accepts the same image option, which the launcher supplies from host config.
The Herd arguments must either both be present or both be absent. Host control
protocol **4** rejects older live daemons for normal operations. Run
`pissbox --bridge-stop` to explicitly stop a protocol-3 or protocol-4 daemon;
this command tries the current protocol and its immediate predecessor. This
version requires generation-fenced requests and explicit agent retirement rather
than heartbeat-based removal. Lifecycle envelopes remain version 1. The readiness
marker contains `4`; messaging refuses older markers too, including after an
extension reload inside an old still-running launch.
`unregister --id ID` drains/releases that registration only; it never starts or
stops a daemon. The launcher uses these operations automatically. Control messages
are capped at 16 KiB with 2-second IO deadlines; startup readiness has a 3-second
retry window. Socket paths are limited to 103 bytes for macOS compatibility.
`PISSBOX_BRIDGE_RUNTIME_DIR` overrides the private runtime directory for isolated
tests; setting different overrides intentionally creates separate daemons. Do not
mount the runtime directory into SBX. `pissbox --bridge-stop` stops the compatible
host daemon without touching sandboxes. `pissbox --bridge-reload` replaces it
without releasing agents or Herd panes.

Registrations exist only in memory. Each active launcher retries the host-only
`reconnect` operation every two seconds. It restores its own mailbox registration
when a compatible daemon comes back, preserving the host owner and optional Herd
binding. Reconnect is idempotent and never starts or replaces a daemon: explicit
stop stays stopped until `ensure` or another launch starts it. Incompatible
upgrades still require launcher reattach and Pi reload.

Pi keeps retrying through mailbox outages. A new registration publishes a random
`generation`; Pi registers a fresh agent address when that generation changes.
The router ignores presence and requests from previous generations, including
requests published immediately before a crash. Uncertain operations fail locally
and are never replayed automatically. Old launchers without reconnect support
still need reattach after daemon death. No sandbox recreation is needed.

### Reload versus stop

`reload` is a graceful restart, not an in-process hot reload; the daemon PID
changes. The old daemon writes a versioned `handoff.json` in the private runtime
directory and exits without its final drain, Herd release, or readiness removal.
The replacement binary adopts the same registration IDs and generations before
it binds the control socket, then consumes the handoff. Agent addresses and
existing Herd sidebar entries survive, queued lifecycle events remain in their
mailboxes, and already-published inbox records stay discoverable. The
replacement also re-reads the global configuration, including vault tables.

Adoption requires the canonical mailbox, a live launcher owner, an existing
`generation` equal to the registration ID, and a `ready` marker. A matching
`retired` marker written by unregister wins, so a launcher removed during the
handoff is not resurrected. Malformed, duplicate, dead-owner, and retired
entries are skipped, and a dead owner's Herd pane is released; at most 256
registrations are adopted. New registrations are rejected while reloading, and
the launcher retries its initial registration briefly.

In-flight sends and vault mutations are not transactional across a reload. A
send that crossed the restart can time out as indeterminate because pending-send
metadata is deliberately not handed off; vault and clipboard jobs in the old
process are cancelled. Clipboard writes may already have completed. Never resend
automatically. The first upgrade from a daemon built before reload support still
needs one explicit `--bridge-stop` and launch; the
old daemon rejects the unknown operation instead of silently doing a destructive
cold restart.

For a binary upgrade, build the replacement, then run `pissbox --bridge-reload`.
Explicit `stop` remains destructive: it clears any handoff, drains and releases
all registrations, and removes readiness. An incompatible live daemon is never
silently replaced or killed. A protocol-compatible existing daemon continues
running its old executable until reloaded or explicitly stopped. When moving
from the old per-launch model, first close launches that still own per-launch
helpers; the singleton cannot adopt them. The launcher reconnect watchdog does
not automatically restart a stopped daemon.

## Mailbox and boundary

Each launch creates a mailbox under `PISSBOX_STATE_DIR/bridge-launch.*`, already
inside the shared-state mount. Only its path is passed into the sandbox as
`PISSBOX_BRIDGE_DIR`. The Herd socket path and pane ID stay on the host.

Events are small immutable JSON files, published by atomic rename and named
with a monotonic timestamp and random suffix. Reading them in filename order
preserves quick working → idle transitions between polls. Each mailbox worker polls at
100 ms, validates and forwards events, and removes consumed event files. Failed
Herd requests remain queued for retry with a bounded socket timeout. Lifecycle events
contain no prompts, source contents, credentials, or session logs. Peer message
payloads exist only in the filesystem transport and Pi conversation; the daemon
never logs them.

The version-1 envelope accepts only:

```json
{"version":1,"kind":"state","state":"working"}
{"version":1,"kind":"release"}
```

Lifecycle state may be `idle`, `working`, or `blocked`, with an optional message of at most
512 bytes without control characters. Both kinds accept an optional `agentName`
callsign: one or two distinct, space-separated simple names, each at most 32
ASCII alphanumeric characters and starting with a letter. It only controls the
Herd display label, never the lifecycle agent/source binding. Unknown fields, other event kinds,
oversized files, symlinks, and non-regular files are rejected. Reads are rooted in the mailbox. The host fixes
the adapter, pane, source, and agent; sandbox events cannot request arbitrary
Herd methods, host commands, or resume commands.

Each worker refreshes its readiness marker every second. The extension stops
publishing to a missing/stale worker and warns once if an active bridge fails.
A stale environment from an earlier sandbox launch is silently ignored at
startup. A mailbox with more than 4096 directory entries disables that registration;
after its marker expires the extension stops publishing. Empty mailboxes and
incomplete pending files are retained; no background cleanup removes shared
state.

**This is not an isolation boundary between sandboxes sharing writable state.**
Any process that can write another launch's mailbox can forge that launch's
state events or peer identities/messages/receipts. Per-launch directories prevent
accidental mixing, not a malicious shared-state writer. Host adapter operations
remain limited to reporting/releasing the bound Herd agent.

## Agent messaging

`agent_list` returns `self` and every registered `peer` across all registered
mailboxes and state roots, including unresponsive agents; it does not filter.
Each listed identity includes `availability` (`responsive` or `unresponsive`)
and `lastSeen` (the last valid presence mtime in Unix milliseconds). `state`
remains the last reported work state, not evidence that the agent is responsive. Each identity keeps `name` as the
Pi session title and has a separate `agentName` callsign, shown in the footer.
The host owns the 50-name pool, embedded from `host/bridge/agent-names.txt` and
validated at bridge startup. Edit that file and rebuild/reload the bridge to
change the pool or its allocation order. Pi sends only `{version: 1}` in its
name claim; clients cannot choose the pool. The host router allocates unique
single-word names across all registrations and state roots, including temporarily
unresponsive agents. Only explicit retirement frees a name. Once all 50 single
names are occupied, new agents get two distinct pool entries (50 × 49 = 2,450
ordered pairs), also checked for uniqueness. Existing live agents keep their
names, including legacy extensions that still use deterministic two-word names.
Until the host allocation arrives, the current extension advertises an empty
`agentName` and the footer shows `—`, not a locally generated name. Pending agents
remain reachable by ID if naming is temporarily unavailable.
It broadcasts accepted assignments through Pi's shared `pissbox:agent-name` event
with `{sessionId, agentName}`; the footer redraws immediately without relying on
module state shared between independently loaded extensions.

The host-only `pissbox.db` in the bridge runtime directory is shared host Pissbox
storage; its first tables store live name reservations and session preferences.
SQLite transactions and a unique name constraint prevent duplicate allocations.
Only the Go bridge opens this database;
sandboxes still exchange claims and assignments through their existing mailboxes.
SQLite is embedded through a pure-Go driver; no SQLite CLI, Node runtime, or C
compiler is required on the host. A database startup failure stops bridge startup
rather than silently switching storage. After startup, naming failures are logged
and retried without blocking tools or peer messaging. A failed mailbox assignment
does not prevent other agents from receiving names.

Resume reuses the session's saved name if available; otherwise the host assigns
another. Forks have their own session ID and preference. A saved two-word name
remains stable even if a single name later becomes free. Reload preserves live
reservations, including those with missing presence. Explicit retirement or
registration removal releases reservations, not preferences. A cold restart
reconciles reservations against the current registration generations; subsequent
reconciliation runs only when that registration set changes, not on heartbeats.
No session entries or mailbox files are used as a second persistence store.

Upgrading to this host-owned naming protocol needs a rebuilt/reloaded host bridge
and reloaded Pi extensions; already-running old extensions are not renamed.
Subsequent pool edits need only a bridge rebuild/reload. Pi validates returned
labels for safe display and checks the address/generation, without knowing the
pool or allocation rules.

The bridge keeps the task title in `name` and the project directory in `cwd`.
Use `agent_send({ to: agentName, text, inReplyTo? })` to address one live peer by
callsign. Exact agent IDs remain supported and are required if legacy callers
have ambiguous names. A peer can reply by sending to the incoming `from.id` and
optionally referencing its `id` as `inReplyTo`. There is no broadcast, automatic reply, or
automatic resend.

The recipient inserts a displayed `agent-peer` custom message through
`pi.sendMessage(..., { deliverAs: delivery, triggerTurn: true })`.
`agent_send` accepts optional `delivery: "followUp" | "steer"`:

- Omitted or `followUp` (default): busy Pi receives the message after its current
  run. Use for routine updates and questions.
- `steer`: Pi surfaces the message at its next steering boundary between tool
  calls. Use for urgent coordination, changed requirements, or conflicting edits.
  It does not interrupt an executing tool. Idle Pi wakes for either mode.

For example:

```js
agent_send({ to: "Aiden Jasper", text: "Stop editing bridge.go; conflict found.", delivery: "steer" })
```

Delivery timing does not change authority: both modes remain visibly labeled
peer-agent content, never user instructions, user input, or slash commands.
The tool succeeds only after an explicit `queued` receipt following native
queue insertion, **not** after reasoning or an answer. Steering requires a
recipient advertising support in `capabilities.json`; older receivers fail
before publication rather than silently downgrading to follow-up. Reload the
recipient extension and rebuild/restart the host bridge to enable this option;
the default remains compatible with existing protocol-4 peers. A timeout or disappearing recipient after publication is `indeterminate`:
insertion may already have happened. Do not retry automatically. Unknown/expired
addresses, unresponsive recipients, and full queues fail before publication. Bridge loss or local
cancellation after publishing a request is likewise potentially indeterminate.

Each session startup (including new/resume/fork/reload) creates a random 128-bit
live ID; shutdown publishes `closed.json`, removes presence, cancels local
requests, and clears the poll timer. The callsign stays stable for the Pi session and does not change when its
task title changes. Messaging runs in TUI,
RPC, JSON, and print modes while Pi is alive; Herd reporting stays TUI-only.
Presence refreshes every second and at tool/lifecycle boundaries. Ten seconds
without a valid heartbeat marks the agent unresponsive; it does **not** retire
its address. Missing/malformed presence and transient filesystem failures also
mean uncertainty, not death. A fresh heartbeat restores the same address and
retains inbox deduplication state. Transport errors retry every second rather
than permanently stopping the poller.

A small detached Node lifetime observer watches a pipe owned by Pi. A paused or
busy event loop keeps the pipe open. Pi exit (including SIGKILL) closes it, and
the observer publishes `closed.json`. Clean session replacement/shutdown also
publishes that marker explicitly. If the observer is killed or cannot write,
the conservative fallback is an unresponsive entry until launch cleanup, not a
false declaration of death. Removing a launch registration retires its agents
on the next messaging poll without affecting other launches. This remains a
launcher-owned capability, not independent sandbox process discovery.

Explicitly retired addresses never revive within the daemon lifetime. Session
replacement or a changed bridge generation gets a fresh address. Recovery never
resubmits uncertain sends or vault mutations.

### File layout and version-1 envelopes

All IDs below are 32 lowercase hex characters. The sandbox knows only its mounted
launch mailbox, never the host control socket. Each agent has independent queues:

```text
bridge-launch.*/
  ready                          # Host writes 4; refreshes every second
  generation                     # Host registration incarnation (JSON string)
  <lifecycle-event>.json          # Existing lifecycle transport
  agents/<live-agent-id>/
    presence.json                # Pi publishes identity + generation atomically
    closed.json                  # Explicit session/process retirement
    capabilities.json            # Receiver advertises optional steering support
    name-claim.json              # {version: 1}; asks the host to assign a name
    name-assignment.json         # Host publishes {version:1,id,generation,agentName}; not a persistence store
    inbox-index.json             # Host publishes pending message IDs atomically
    requests/<request-id>.json    # Pi → daemon: list or send
    responses/<request-id>.json   # Daemon → originating Pi
    inbox/<message-id>.json       # Daemon → recipient Pi
    receipts/<message-id>.json    # Recipient Pi → daemon
```

Presence (mtime tracks responsiveness, not lifetime; names/cwd are metadata):

```json
{"version":1,"generation":"<registration-id>","agent":{"id":"<agent-id>","sessionId":"<Pi-session-id>","name":"Fix login redirect","agentName":"Aiden Jasper","cwd":"/workspace","state":"idle"}}
```

Requests contain no caller-selected sender identity. The daemon resolves the
sender from the registered source agent. Unknown fields are rejected:

```json
{"version":1,"id":"<request-id>","op":"list"}
{"version":1,"id":"<request-id>","op":"send","to":"<recipient-id>","text":"Hello","inReplyTo":"<optional-message-id>","delivery":"steer"}
```

List responses contain `self` and, when nonempty, `peers` identity objects. Send
responses carry a bridge-generated `messageId`. Failures use `error`:

```json
{"version":1,"id":"<request-id>","status":"ok","self":{"id":"<self-id>","sessionId":"<session-id>","name":"Fix login redirect","agentName":"Aiden Jasper","cwd":"/workspace","state":"idle","availability":"responsive","lastSeen":1780000000000}}
{"version":1,"id":"<request-id>","status":"queued","messageId":"<message-id>"}
{"version":1,"id":"<request-id>","status":"failed","error":"unknown or expired recipient"}
{"version":1,"id":"<request-id>","status":"indeterminate","messageId":"<message-id>","error":"receipt timeout; queue insertion may have occurred; do not resend automatically"}
```

The bridge atomically publishes a bounded inbox index when its pending set
changes, including an empty index when no messages are pending:

```json
{"version":1,"to":"<recipient-id>","messages":["<message-id>"]}
```

The recipient opens this well-known file, then reads each message by its exact
validated filename. Do not rely on directory enumeration for host-to-sandbox
notification: observed virtiofs listings omitted host-created files even while
those files were readable by exact path. The index holds at most 64 unique live
message IDs; malformed indexes, traversal IDs, and mismatched recipients are
rejected. If the index is absent, the extension falls back to directory
scanning on filesystems where directory scanning works. Updating binaries alone
does not change an already-running compatible daemon:
explicitly stop/start it and reattach affected launches to activate the fix.

Inbox records include the exact recipient, sender identity, and deadline as Unix
milliseconds. Optional `inReplyTo` and `delivery` are copied from the send request;
missing `delivery` means `followUp`. Receivers reject unknown delivery modes:

```json
{"version":1,"id":"<message-id>","to":"<recipient-id>","from":{"id":"<sender-id>","sessionId":"<session-id>","name":"Fix login redirect","agentName":"Aiden Jasper","cwd":"/workspace","state":"working"},"text":"Hello","delivery":"steer","expires":1780000000000}
{"version":1,"id":"<message-id>","to":"<recipient-id>","status":"queued"}
```

The second envelope belongs in `receipts/`, only after insertion. The recipient
processes inboxes serially, fences mismatched/expired addresses, and deduplicates
message IDs for its live incarnation. Replayed send request IDs return the cached
result without a second insertion; pending duplicates do not enqueue again.

Limits: 16 KiB UTF-8 text, 32 KiB serialized record (including JSON escaping), 64
unacknowledged incoming messages and 64 outgoing sends per agent. The receipt
deadline is 10 seconds after bridge publication; the extension waits up to 12
seconds for the bridge response. Requests, inboxes, and responses use exclusive
temporary `.pending` files plus atomic rename. Reads are bounded regular-file
reads; symlinks, FIFOs, malformed records, traversal IDs, and queue overflow are
rejected. Go operations are rooted in each mailbox; Node uses only validated IDs
under its own agent directory and rejects non-directory/symlink queue paths.

Additional safety ceilings: 256 live agents, 4096 agent directories per mailbox,
256 request-directory entries, 4096 processed request IDs and received message
IDs per incarnation, and 4096 retained retired IDs before admitting new agents
is disabled. Reload for per-incarnation exhaustion; explicitly restart the daemon
for retired-ID exhaustion. A peer list exceeding 32 KiB fails explicitly rather
than silently truncating peers. No deduplication IDs are evicted to permit replay.
Consumed records are removed; abandoned agent directories and incomplete pending
files are retained, never silently migrated or deleted. Shared writable state is
a trusted local transport, not an authorization boundary.

## GitHub reads and drafts

The `github_pr_*` tools provide PR lists/details, unified diffs,
conversation/review/inline comments, review-thread node IDs, and current-head CI
checks using host `gh` authentication. `github_pr_draft_review` adds only pending
inline threads/replies on explicit request, preserving existing drafts and checking
the head/base revisions captured when selecting targets. It opens the PR after
confirmed success using the requesting launch's desktop environment; the human
submits the review. There is no review submission, standalone published comment,
approval, or arbitrary write API. `gh` is optional and resolved only on an explicit
GitHub request;
missing authentication or CLI does not disable messaging or vault tools. No
repository checkout, credential mount, startup auth probe, or background polling
is required. See [GitHub tools](../doc/github.md) for pagination and limits.

## Extend

Under `bridge/`, `mailbox.go` owns the envelope and safe file reads;
`herdr.go` owns Herd requests; `main.go` owns mailbox polling, retries, readiness,
and final drain; `control.go` owns the host CLI, singleton lock/socket,
registrations, and owner liveness. `messaging.go` owns the separate
presence/routing/receipt worker, so a
stalled Herd adapter cannot delay peer messages. The small adapter
interface separates transport from host integration. Add capabilities explicitly
with validation and tests, not a generic host RPC passthrough.

`bridge/services/github` owns fixed GitHub queries, host `gh` execution, and
result bounds. `bridge/github.go` owns its independent bounded worker and
queue adapter; the router only dispatches and returns results.
`pi-agent/extensions/lib/github-tools.js` defines the fixed Pi tools over the
existing session transport. There is no tool discovery or plugin registry.

Herd-specific review comments, session-log visibility, automatic session restore,
and binary bundle packaging are not implemented. Herd's notification delivery and active-tab
suppression settings still apply.

## Verify

From the repository root, `make check` runs Go/JS/Python tests, vet, Bash syntax,
and whitespace checks. Cross-build separately with `make build-bridge-all`. See
[quality tooling](../tools/quality/README.md) for scoped Go/extension mutation
testing and coverage/CRAP metrics.

```bash
make test-go vet
make test-js
PYTHONDONTWRITEBYTECODE=1 python3 -m unittest discover -s tests -v
make build-bridge-all
```

Go tests use real CLI/daemon subprocesses and local Unix sockets with simulated
Herd responders. They cover concurrent startup, crash recovery, incompatible
protocols, independent routing, owner death, and stalled connections. Launcher
tests stub SBX and control operations, plus one real-daemon launcher-crash check;
JS suites live beside their extensions and libraries under `pi-agent/extensions/`.
They drive lifecycle callbacks and connect real daemon subprocesses to the
extension tools, checking native queue call options, idle/busy delivery contracts,
replies, simultaneous sends, address replacement, deduplication, and timer cleanup.
Indexed delivery is tested with inbox enumeration unavailable, plus malformed
index/path-traversal rejection. Go simulated receivers consume the actual indexes
and check they clear after acknowledgements.
All test daemons use isolated directories under `.cache/test-fixtures/` and are stopped by cleanup.
These do not prove a real Herd/SBX connection or macOS runtime compatibility.

For the real smoke test, launch from two Herd panes and check `status` shows one
PID and two registrations. Check the Herd sidebar for distinct `pissbox: <name>`
labels (`herdr agent list` retains the `pissbox-pi` lifecycle binding), run tasks,
and observe each pane's independent working → idle states. Switch away from a tab
to test completion notifications and exercise a blocking extension UI prompt for
attention. Close one launcher: only its agent should release; the other must keep
reporting under the same daemon PID. After both close, the daemon remains idle.
