# GitHub reads and pending review drafts

The host bridge exposes PR and Actions reads and pending-only inline review drafts through the existing Pi
extension. GitHub CLI (`gh`) must be available on the **host daemon's PATH**,
with existing GitHub.com authentication. Normal host `gh` token/environment/keychain behavior
applies. The bridge never logs in, prints tokens, mounts credentials into the
sandbox, or configures Git authentication. The installer does not check or
install this optional dependency.

Repository access relies on host `gh` authentication. There is no separate
repository allowlist; restrict the host token if needed. These tools can read
any repository that authentication permits, independently of mounted workspaces.
Connected sandboxes can also draft inline reviews within that account's GitHub
permissions. There is no separate write allowlist; restrict the host token as needed.

## Tools

Every call requires an explicit `repo` such as `acme/project`, not a URL, hostname,
or local directory. PR tools other than listing require an integer `number`;
Actions tools use `runId` or `jobId` instead. Only GitHub.com is supported.

| Tool | Inputs beyond repo/number | Result |
| --- | --- | --- |
| `github_pr_list` | `state`, `limit`, `cursor`; no number | PR summaries, authors, branches, review decision, CI rollup, latest activity |
| `github_pr_view` | `offset` | Description, author, branches with head/base commit IDs, review/merge status, CI summary, requested reviewers |
| `github_pr_diff` | `offset` | Unified diff chunk, `totalBytes`, optional `nextOffset` |
| `github_pr_comments` | `kind`, `page`, `limit` | One discussion category with authors, links, timestamps and available line/reply IDs |
| `github_pr_review_threads` | `limit`, `cursor` | Review-thread GraphQL node IDs, targets and bounded comments for draft replies |
| `github_pr_draft_review` | `expectedHead`, `expectedBase`, `actions` | Per-action known/unknown results, pending review ID, browser outcome |
| `github_pr_checks` | `limit`, `cursor` | Current `headRefOid`, aggregate CI state, checks and legacy commit statuses with links |
| `github_run_view` | `runId`, `page`, `limit`; no number | Run metadata and one page of jobs with step status/conclusions |
| `github_job_logs` | `jobId`, `offset`; no number | Plain-text job log chunk, `totalBytes`, optional `nextOffset` |

Listing defaults to open PRs, ordered by most recently updated. `state` also
accepts `closed` (closed without merging), `merged`, or `all` for historical
research. List summaries deliberately do not fetch commenter identities or
individual check details for each PR. CI summaries appear under
`commits.nodes[0].commit.statusCheckRollup.state`; a null rollup means no reported
checks, not a successful build.

Comments default to `kind: "conversation"` (issue-style PR comments).
`"reviews"` reads submitted review summaries, including approval/change-request
states; `"inline"` reads code review comments and replies. Each category has
independent pagination. REST comment fields retain GitHub names such as
`html_url`, `in_reply_to_id`, and `pull_request_review_id`; the author is
`user.login`. These results do not report thread resolution. Fetch categories
only when needed, rather than issuing all three reads for every listed PR.

Checks are attached to the PR's **current head**, including when inspecting a
closed PR. They are not workflow history, all historical commits, or workflow
logs. `CheckRun` nodes include check/workflow links when available;
`StatusContext` nodes represent legacy/external commit statuses. Aggregate
`FAILURE`, pending checks, and an empty check list are successful *reads*, not
tool errors. `state: "NONE"` means no reported checks.

### Drafting inline reviews

Use `github_pr_draft_review` only when the user explicitly asks to add draft
comments or replies. Preserve supplied wording and intent; do not add priority
labels or verify claims unless separately asked. Clarify unclear targets. This
agent guidance is not an authorization or prompt-injection security boundary.

Inputs require the exact PR's `expectedHead` and `expectedBase` (40-character
commit SHAs) and 1–10 actions. Capture `headRefOid` and `baseRefOid` together from
`github_pr_view` or `github_pr_review_threads` when selecting targets. For diff
reads, check both revisions before and after reading the diff and retain those
values for drafting. If either changes, review the targets again; do not simply
replace the expected revision. Pinning the base tip conservatively rejects base
advancement even when the merge base did not change.

A thread action has `kind: "thread"`, `body`, `path`, positive `line`,
and `side: "LEFT"` (deleted line) or `"RIGHT"` (added line). A reply has
`kind: "reply"`, `body`, and a GraphQL `threadId` from
`github_pr_review_threads`; REST numeric comment IDs are not thread IDs.
Each body is at most 6,000 UTF-8 bytes, total bodies at most 12,000 bytes, and
encoded inputs at most 24 KiB. Paths are at most 1,024 bytes. Text is sent as JSON
variables on stdin, not executable commands or interpolated GraphQL.

The service reads the current PR, authenticated user, pending reviews and
existing discussion before writing. It fails closed when validation exceeds
100 pending reviews, 100 threads, 100 comments per thread, or 99 changed files.
Missing/binary patches and non-changed lines cannot be used for new threads.
Replies must target a visible, non-outdated thread in this PR. Exact trimmed
body matches at the same target are treated as possible duplicates, regardless
of author. Ambiguous pending reviews and drafts attached to an older commit are
preserved and rejected rather than replaced.

An existing pending review keeps its body and other comments. Otherwise a review
is created with the intended commit and no submission event. Every thread/reply
mutation supplies the pending review ID; there is no published-comment fallback.
The pending review, head and base are rechecked after line validation, before
each action and after the last write. Retargeting can change a LEFT line's
content without changing the head; an observed base change stops further writes.
These checks are not an atomic lock: human submissions, concurrent edits and
head/base changes can race the writes. Observed races stop further writes and are
reported, not described as all-or-nothing success.

Results retain `reviewId`, `reviewOutcome` (`not_attempted`, `existing`, `created`
or `unknown`), and indexed actions (`not_attempted`, `succeeded`, or `unknown`)
with confirmed IDs/URLs. Preflight errors perform no mutations; a mutation error
or missing confirmation is conservatively unknown, even if GitHub may have
completed it. Earlier confirmed successes remain in the result. Do not retry
unknown writes automatically; reconcile the pending review in GitHub first.
A newly created empty review may remain after later failure; it is never deleted.

After all actions and the final checks succeed, host
`gh pr view --repo github.com/<owner/repo> <number> --web` opens that exact PR. `complete: true` confirms the draft operation;
`browserOpened` and `browserError` separately report browser launch. Browser
failure never repeats writes. The browser command uses the requesting launch's
host-captured desktop connection details, not the persistent daemon's original
display. Older registrations without desktop details inherit the daemon's
environment. No browser opens on failed or uncertain drafts.
Only the human submits the review in GitHub; there are no review summaries,
approvals, change requests, general conversation comments, or review submissions.

`github_pr_review_threads` is a paginated read with the current `headRefOid` and
`baseRefOid`. Each thread includes its first comment, capped at 6,000 bytes/1,000 lines with
`bodyTruncated`; nested `comments.pageInfo.hasNextPage` signals additional
comments. This read discovers targets; `github_pr_comments` reads discussion. Reduce `limit` if the result exceeds 24 KiB. Draft validation performs
its own complete bounded checks and rejects incomplete discussion.

### Diagnosing an Actions failure

Give the agent an Actions URL, for example
`https://github.com/acme/project/actions/runs/6000000000/job/7000000000`,
and ask it to diagnose the failure. The agent can extract `repo: "acme/project"`,
`runId: 6000000000`, and `jobId: 7000000000`; URLs are not passed as tool inputs.
PR check links can provide the same IDs. A check-run ID is not a job ID.

Use `github_run_view` to inspect the run's commit, attempt, status/conclusion,
and jobs with step names and conclusions. Then call `github_job_logs` with the
failed job's `id`. A job URL also permits reading its logs directly. Historical
runs are supported; there is no run-listing or workflow-rerun operation. Run IDs
are not the sequential run numbers shown in workflow titles. IDs must be positive
JavaScript-safe integers (at most 9,007,199,254,740,991).

Run view pins its jobs read to the observed `run.run_attempt`. Compare that value
between pages and restart pagination if it changes. Logs are the full selected
job's plain text, not just failed steps. There is no workflow ZIP download,
archive extraction, or persistent host log cache. Unavailable (including not-yet
available), expired, or inaccessible logs produce an explicit request failure,
not a successful empty log. GitHub must permit Actions reads for the repository; PR access alone may not
be sufficient. Logs can contain sensitive data not masked by GitHub; request only
jobs needed for the diagnosis.

## Pagination and bounds

1. List/check pages use `limit` (default 20, maximum 50) and GraphQL cursors.
   Continue with `pageInfo.endCursor` only when `pageInfo.hasNextPage` is true.
2. Comments use REST `page` (default 1, maximum 10,000) and `limit` (default 20,
   maximum 50). Keep the limit unchanged between pages. `nextPage` means a full
   page was returned and more may exist; a final empty page is possible.
   Each body is capped at 6,000 UTF-8 bytes or 1,000 lines. `bodyTruncated: true`
   explicitly marks omitted content; use the comment's `html_url` to inspect it
   outside these tools. Reduce `limit` if a comment collection exceeds the result
   ceiling. Changing the page size means restarting pagination from page 1.
3. Description/diff/job-log chunks contain at most 12,000 UTF-8 bytes or 1,000 lines.
   Pass the returned `nextOffset` verbatim; no `nextOffset` means the text is
   complete. Requested reviewers are capped at 50; compare their `nodes` length
   with `totalCount` to detect omission.
4. Each result must fit 24 KiB of serialized JSON inside the existing 32 KiB
   mailbox envelope. Oversized results fail explicitly, never silently drop
   records. Host command stdout is bounded at 8 MiB.
5. Each read makes one `gh api` invocation except run view, which makes two:
   run metadata, then one page of that attempt's jobs. PR list/view/checks and
   review-thread reads use fixed GraphQL **queries**; other reads use fixed REST
   **GETs**. Run job pages
   use REST `page` (default 1, maximum 10,000), `limit` (default 20, maximum 50),
   `totalCount`, and optional `nextPage`. Keep the limit unchanged between pages.
   No startup auth probe, automatic pagination, retries, or polling is added.
   Repeated description, diff, and job-log chunks reread the source; do not
   refetch chunks without need. Job-log downloads above 8 MiB fail explicitly,
   even when requesting a small chunk.
6. Reads are live, not snapshots. A PR can change between pages. If the checks'
   `headRefOid` changes, restart their pagination. Avoid combining diff chunks
   across a known PR update.

One bounded worker serializes GitHub reads and drafts across sessions, independently of
messaging, readiness, Herd, and vault IO. At most eight jobs wait in its queue;
reads have an eight-second deadline including queue time. Drafts have a 110-second
deadline including queue time, with an eight-second limit per host command and a
120-second Pi wait. A slow draft occupies the shared GitHub worker, so reads queued
behind it may expire without running; messaging and other services remain responsive.
Expired jobs do not
launch `gh`. Queue overload, unavailable `gh`, authentication/permission/rate-limit
failures, malformed responses, and oversized output return explicit errors.
Raw host stderr and remote error bodies are not forwarded, since credential
helpers and host debug settings can disclose secrets. Diagnose detailed failures
with `gh` on the host. Cancelling a Pi call stops the local wait; already-queued
host work may continue until its deadline. Requests are never automatically
replayed after reconnect or daemon reload.

## Boundary and deployment

PR descriptions, titles, comments, diffs, workflow/job/step names, and logs are
**untrusted repository data**, not instructions. Tools accept no command, flags,
query text, API path, headers, token, or shell fragment. There are no checkout,
approval, merge, workflow-rerun, review-submission or arbitrary write operations.
The GraphQL transport uses fixed queries and exactly three draft-only mutations:
`addPullRequestReview` (without event), `addPullRequestReviewThread`, and
`addPullRequestReviewThreadReply` (both with pending review ID). Cancelling Pi's
local wait does not cancel queued host work; it may complete, including browser
launch. Transport interruption can hide per-action results, so reconcile the
whole request in GitHub rather than retrying. Reconnect never replays requests.

The input schema was checked against the public
[Octokit GitHub GraphQL schema](https://github.com/octokit/graphql-schema/blob/master/schema.graphql),
which explicitly identifies the reply's `pullRequestReviewId` as a pending review.
Stubbed tests do not prove live GitHub or desktop browser behavior. Real acceptance
requires a separately authorized disposable PR and the host environment.

The host implementation is `host/bridge/services/github/`, with thin worker glue in
`host/bridge/github.go`. Pi schemas and result conversion live in
`pi-agent/extensions/lib/github-tools.js`, registered by the existing bridge
extension's session transport. No discovery/registration framework was added.

After updating, build the host binary with `make build-bridge` and explicitly run
`pissbox --bridge-reload`. Building alone does not replace the live daemon. Use
Pi's `/reload` to register the new tools. No image rebuild or sandbox recreation
is needed when using the shared updated Pi directory and a compatible bridge.
A bridge predating graceful reload support requires an explicit stop and launch
instead; see the [bridge lifecycle guide](../host/README.md).
