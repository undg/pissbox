# Proxy-managed secrets

Requires SBX's experimental `secret set-custom --command` and `--placeholder`
support (CLI verified with v0.50.0). The sandbox receives a placeholder
environment variable; the proxy substitutes the real value in request headers
sent to `HOST`.

## Global configuration

Put recurring secrets in one user-level TOML file:

```toml
[secrets.GH_TOKEN]
host = "api.github.com"
command = "security find-generic-password -s gh-token -w"

[secrets.OPENAI_API_KEY]
host = "api.openai.com"
command = "op read op://Private/OpenAI/api-key"

[secrets.ARTIFACTORY_AUTH]
host = ["repo.mi.ihsmarkit.com", "repo.ihsmarkit.com"]
command = "/absolute/path/to/artifactory-token-helper"
```

The path is `PISSBOX_CONFIG` when set, otherwise
`${XDG_CONFIG_HOME:-$HOME/.config}/pissbox/config.toml`. A relative
`PISSBOX_CONFIG` uses the caller's directory; empty means unset. The file must
not be inside a workspace, Pi directory, or state directory mounted into the
sandbox: it contains host commands, so sandbox-writable storage must not be able
to change the next launch.

On a normal launch, a missing default file is created with parent directories,
mode `0600`, and a first line like:

```toml
#:schema ~/Code/pissbox/host/config/global-schema.json
```

The path comes from the checkout that supplied the launcher executable and
compacts a `$HOME` prefix to `~`. The schema is embedded in the launcher at
`host/config/global-schema.json`; the directive is for editor completion and
documentation. If starter creation fails, the launcher warns and continues with
no global entries. A missing explicit `PISSBOX_CONFIG` target is an error;
possibly mistyped paths are never created silently.

Entries accept only `host` and `command`. `host` accepts a single string or a
non-empty array of strings; each host becomes a separate SBX `--host` flag for
the same credential and placeholder. Arrays preserve host order. Every host
must satisfy the matching rules below. Unknown keys, literal value fields,
invalid environment names, URLs, ports, empty hosts, and empty or dash-prefixed
commands are rejected. The schema is the single source for shape and key validation; the
launcher adds host/command grammar checks. An empty or comment-only file is
valid and means no global secrets.

**Review before committing:** this format stores host commands, not credential
values, so it is usually commit-friendly. It is not a guarantee. A command can
still embed a secret by mistake, and command text is not proof that it did not.

## Registration and precedence

Global entries are registered for every **new** sandbox, sorted by environment
name, before project setup and Pi. Existing sandboxes keep their registrations;
attaches never add or update them. Use a new sandbox name to change the set,
or run `pissbox --recreate -c` to replace the matching sandbox and resume Pi.
Recreation confirms data loss: sandbox-local data is deleted; mounted host files
and shared Pi sessions remain. Add `-y` to skip that confirmation.

`--secret ENV_NAME HOST COMMAND` remains available for one-off additions.
A CLI entry overrides the same environment name from global config. Duplicate
CLI environment names are still errors. CLI flags never write into the global
file. The launcher passes the command string unchanged to
`sbx secret set-custom --command`; SBX resolves and refreshes the value.

Before merging, the launcher runs each global command once with stdin, stdout,
and stderr discarded and a 10-second timeout. A command that exits non-zero or
times out is dropped and reported by environment name on stderr; other entries
continue. This lets one config work on machines that lack some credentials.
Entries overridden by a CLI `--secret` are not probed. Commands therefore run
more than once and must be repeatable and free of side effects. Help, list,
delete, and bridge-stop never probe.

Staged creation makes the sandbox before the launcher knows its name. The
launcher generates a unique `sbx-cs-...` placeholder for each entry, passes it as
`--env ENV_NAME=...` during `sbx create`, and registers the same value with
`--placeholder` afterward. Registration deliberately omits `set-custom --env`:
creation already populated the environment, so an SBX-managed binding is not
needed. Project setup, Pi, and later shells therefore see the placeholder. The
placeholder is not a credential; after the availability probe the command remains
opaque and its output is never captured.

A sandbox name can be reused after deletion while its scoped secret survives in
SBX. Fresh registrations use new placeholders without rebinding environment
names, so stale bindings do not require deletion. The launcher never removes
existing secret registrations automatically. This avoids the stale-name conflict
and delete/retry path that fails with macOS Keychain error `-25244` on affected
SBX installations. It does not repair SBX's secret cleanup: old registrations can
remain, and sandbox deletion can still report a scoped-secret cleanup failure.
Real SBX v0.54.0 verification must confirm that explicit creation environment
values take precedence over stale bindings and proxy substitution works.

To use a different or smaller set for one launch, point `PISSBOX_CONFIG` at
another file outside writable mounts, including an empty TOML file. To disable
global secrets for one launch, do the same with an empty file; do not rely on a
flag. Help, list, delete, and bridge-stop never create, read, or validate the
global file.

## Arguments

1. **ENV_NAME** receives a placeholder, not the credential. The proxy substitutes
   the real value in request headers sent to `HOST`, not URLs or request bodies.
   Duplicate names, `PISSBOX_*`, and `SANDBOX_NAME` are rejected.
2. **HOST** is a host/IP or quoted wildcard, without scheme, port, or path.
   `example.com` does not match `api.example.com`. `'*.example.com'` matches
   one subdomain level; `'**.example.com'` covers deeper levels.
3. **COMMAND** is one quoted host command; SBX uses its stdout as the credential.
   Do not use `"$(get_token)"`: that exposes the resolved token in arguments.
   Helpers must be executable by SBX, not just interactive shell functions.

For github.com, use `GH_TOKEN`, even with an Enterprise subscription.
`GH_ENTERPRISE_TOKEN` is for a separate Enterprise Server host.
`api.github.com` covers REST/GraphQL calls, not Git operations or every upload/download.

## Register once per sandbox

Registration is sandbox-scoped, during creation, before project setup and Pi.
Afterward, run `pissbox` normally. On attach, secret flags do not add or update
registrations. Manage existing registrations with `sbx secret set-custom
--sandbox NAME ...`.

SBX handles verification and refresh (`on-demand` by default), so the command
may run again later. Registration failure blocks Pi and later Pi/shell attaches;
use a new sandbox name or explicitly delete the failed sandbox. Once registration
succeeds, failed or interrupted project setup commands still allow later Pi/shell
access for repair. Completed work and registrations are not rolled back; setup
is never replayed.

## Host command safety

Keep helpers, dependencies, configuration, and the host temporary directory
outside writable sandbox mounts. SBX runs commands from a fresh host temporary
directory; prefer absolute helper paths. Commands do not belong in `.pissbox.toml`.
A sandbox can use the credential through the proxy even without reading it;
use narrow host patterns and scoped credentials.

Global config validation uses the embedded JSON Schema with Go libraries, not
the sandbox project-setup script, `tomljson`, or `jq`. The launcher parses
project configuration with the same Go TOML library; the sandbox project-setup
script still validates it before running commands.

Launcher tests use stubbed SBX with real project setup. Real placeholder
injection and proxy substitution still need a host SBX smoke test.
