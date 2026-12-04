import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import { createRequire } from "node:module";
import test from "node:test";
import { resolvePiEntry } from "../../../tests/pi-installation.mjs";
import { registerGitHubTools } from "./github-tools.js";

test("GitHub read tools expose fixed operations and share session-bound transport", async () => {
	const tools = new Map(), calls = [];
	const result = { nodes: [], pageInfo: { hasNextPage: false, endCursor: null } };
	registerGitHubTools({ registerTool(tool) { tools.set(tool.name, tool); } }, async (...args) => {
		calls.push(args);
		return { structuredContent: { result } };
	});
	assert.deepEqual([...tools.keys()], ["github_pr_list", "github_pr_view", "github_pr_diff", "github_pr_comments", "github_pr_review_threads", "github_pr_checks", "github_run_view", "github_job_logs", "github_pr_draft_review"]);
	const signal = new AbortController().signal;
	for (const [name, tool] of tools) {
		if (name === "github_pr_draft_review") continue;
		const inputs = { github_pr_list: { state: "all" }, github_run_view: { runId: 6000000000, page: 2, limit: 1 }, github_job_logs: { jobId: 7000000000, offset: 12000 } };
		const params = { repo: "acme/project", ...(inputs[name] ?? { number: 7 }) };
		const response = await tool.execute("call", params, signal);
		assert.deepEqual(calls.at(-1), ["github", { githubOp: name.slice("github_".length), githubParams: params }, signal]);
		assert.deepEqual(response.structuredContent, result);
		assert.deepEqual(response.details, result);
		assert.deepEqual(JSON.parse(response.content[0].text), result);
		assert.equal(tool.parameters.additionalProperties, false);
		assert.equal(tool.annotations.readOnlyHint, true);
		assert.equal(tool.annotations.destructiveHint, false);
		assert.equal(tool.namespace.name, "github");
		assert.ok(tool.promptGuidelines[0].includes(name));
		assert.ok(!["command", "args", "query", "endpoint", "headers"].some((key) => key in tool.parameters.properties));
	}
	assert.deepEqual(tools.get("github_pr_list").parameters.properties.state.enum, ["open", "closed", "merged", "all"]);
	assert.deepEqual(tools.get("github_pr_comments").parameters.properties.kind.enum, ["conversation", "reviews", "inline"]);
	assert.deepEqual(tools.get("github_pr_list").parameters.required, ["repo"]);
	assert.deepEqual(tools.get("github_pr_view").parameters.required, ["repo", "number"]);
	assert.ok(tools.get("github_pr_review_threads").parameters.properties.cursor);
	assert.deepEqual(tools.get("github_pr_review_threads").parameters.required, ["repo", "number"]);
	assert.ok(tools.get("github_pr_checks").parameters.properties.cursor);
	assert.ok(tools.get("github_pr_diff").parameters.properties.offset);
	assert.deepEqual(tools.get("github_run_view").parameters.required, ["repo", "runId"]);
	assert.deepEqual(tools.get("github_job_logs").parameters.required, ["repo", "jobId"]);
	assert.equal(tools.get("github_run_view").parameters.properties.runId.maximum, Number.MAX_SAFE_INTEGER);
	assert.equal(tools.get("github_job_logs").parameters.properties.jobId.maximum, Number.MAX_SAFE_INTEGER);
	assert.ok(tools.get("github_run_view").parameters.properties.page);
	assert.ok(tools.get("github_job_logs").parameters.properties.offset);
	assert.ok(!("number" in tools.get("github_run_view").parameters.properties));
	assert.ok(!("runId" in tools.get("github_job_logs").parameters.properties));
});

test("GitHub adapter rejects incompatible results and never retries a failed request", async () => {
	for (const result of [undefined, null, "text", [], 4]) {
		let call;
		registerGitHubTools({ registerTool(tool) { if (tool.name === "github_pr_view") call = tool.execute; } }, async () => ({ structuredContent: { result } }));
		await assert.rejects(call("call", {}), /Invalid GitHub response/);
	}
	let call, attempts = 0;
	registerGitHubTools({ registerTool(tool) { if (tool.name === "github_pr_view") call = tool.execute; } }, async () => {
		attempts++;
		throw new Error("host gh unavailable");
	});
	await assert.rejects(call("call", {}), /host gh unavailable/);
	assert.equal(attempts, 1);
});

test("draft review exposes only inline threads and replies with explicit write guidance", () => {
	let draft;
	registerGitHubTools({ registerTool(tool) { if (tool.name === "github_pr_draft_review") draft = tool; } }, () => {});
	assert.deepEqual(draft.parameters.required, ["repo", "number", "expectedHead", "expectedBase", "actions"]);
	assert.equal(draft.parameters.additionalProperties, false);
	assert.equal(draft.parameters.properties.actions.minItems, 1);
	assert.equal(draft.parameters.properties.actions.maxItems, 10);
	assert.match("a".repeat(40), new RegExp(draft.parameters.properties.expectedHead.pattern));
	assert.doesNotMatch("a".repeat(39), new RegExp(draft.parameters.properties.expectedHead.pattern));
	const [thread, reply] = draft.parameters.properties.actions.items.anyOf;
	assert.deepEqual(thread.required, ["kind", "body", "path", "line", "side"]);
	assert.deepEqual(thread.properties.kind.enum, ["thread"]);
	assert.deepEqual(thread.properties.side.enum, ["LEFT", "RIGHT"]);
	assert.equal(thread.additionalProperties, false);
	assert.deepEqual(reply.required, ["kind", "body", "threadId"]);
	assert.deepEqual(reply.properties.kind.enum, ["reply"]);
	assert.equal(reply.additionalProperties, false);
	assert.deepEqual(draft.annotations, { readOnlyHint: false, destructiveHint: false, idempotentHint: false, openWorldHint: true });
	assert.match(draft.description, /explicitly asks/);
	assert.match(draft.description, /never automatically retry/i);
	assert.match(draft.promptGuidelines.join(" "), /provided wording/);
});

test("Pi validates draft actions as distinct bounded thread and reply variants", async () => {
	const piEntry = resolvePiEntry(execFileSync("sh", ["-c", "command -v pi"], { encoding: "utf8" }).trim());
	const { createJiti } = createRequire(piEntry)("jiti");
	const { compile } = await createJiti(piEntry, { fsCache: false }).import("@earendil-works/pi-schema");
	let draft;
	registerGitHubTools({ registerTool(tool) { if (tool.name === "github_pr_draft_review") draft = tool; } }, () => {});
	const check = compile(draft.parameters).check;
	const thread = { kind: "thread", body: "Check this line.", path: "src/app.js", line: 3, side: "RIGHT" };
	const reply = { kind: "reply", body: "Thanks!", threadId: "PRRT_thread" };
	const input = { repo: "acme/project", number: 7, expectedHead: "a".repeat(40), expectedBase: "b".repeat(40), actions: [thread, reply] };
	assert.equal(check(input), true);
	assert.equal(check({ ...input, actions: [{ ...reply, threadId: "abc+/==" }] }), true);
	assert.equal(check({ ...input, actions: [] }), false);
	assert.equal(check({ ...input, actions: Array(11).fill(thread) }), false);
	assert.equal(check({ ...input, expectedHead: "a".repeat(39) }), false);
	assert.equal(check({ ...input, expectedBase: "b".repeat(39) }), false);
	const { expectedBase, ...missingBase } = input;
	assert.equal(check(missingBase), false);
	assert.equal(check({ ...input, actions: [{ ...thread, side: "UNKNOWN" }] }), false);
	assert.equal(check({ ...input, actions: [{ ...thread, threadId: "PRRT_thread" }] }), false);
	assert.equal(check({ ...input, actions: [{ ...reply, line: 3 }] }), false);
	assert.equal(check({ ...input, actions: [{ ...reply, threadId: "bad id" }] }), false);
	assert.equal(check({ ...input, actions: [{ ...reply, body: "" }] }), false);
});

test("draft review passes actions through once and preserves partial results", async () => {
	let draft, nextResult;
	const calls = [];
	registerGitHubTools({ registerTool(tool) { if (tool.name === "github_pr_draft_review") draft = tool; } }, async (...args) => {
		calls.push(args);
		return { structuredContent: { result: nextResult } };
	});
	const signal = new AbortController().signal;
	const params = {
		repo: "acme/project", number: 7, expectedHead: "a".repeat(40), expectedBase: "b".repeat(40),
		actions: [
			{ kind: "thread", body: "Check this line.", path: "src/app.js", line: 3, side: "RIGHT" },
			{ kind: "reply", body: "Thanks!", threadId: "PRRT_thread" },
		],
	};
	nextResult = { reviewId: "review", reviewOutcome: "existing", actions: [{ index: 0, status: "succeeded", id: "one" }, { index: 1, status: "succeeded", id: "two" }], complete: true, browserOpened: true };
	const success = await draft.execute("call", params, signal);
	assert.deepEqual(calls, [["github", { githubOp: "pr_draft_review", githubParams: params }, signal]]);
	assert.deepEqual(success.details, nextResult);
	assert.deepEqual(success.structuredContent, nextResult);
	assert.deepEqual(JSON.parse(success.content[0].text), nextResult);
	assert.equal(success.isError, false);

	nextResult = { reviewId: "review", actions: [{ index: 0, status: "succeeded", id: "one" }, { index: 1, status: "unknown" }], complete: false, browserOpened: false, error: "uncertain" };
	const partial = await draft.execute("call", params, signal);
	assert.equal(partial.isError, true);
	assert.deepEqual(partial.structuredContent, nextResult);
	assert.equal(calls.length, 2);

	nextResult = { reviewId: "review", actions: [{ index: 0, status: "succeeded" }, { index: 1, status: "succeeded" }], complete: true, browserOpened: false, browserError: "browser unavailable" };
	const browserFailure = await draft.execute("call", params, signal);
	assert.equal(browserFailure.isError, true);
	assert.deepEqual(browserFailure.structuredContent, nextResult);
	assert.equal(calls.length, 3);
});

test("draft review warns of uncertain writes on transport or invalid response without retrying", async () => {
	for (const response of [undefined, { structuredContent: { result: {} } }]) {
		let draft, attempts = 0;
		registerGitHubTools({ registerTool(tool) { if (tool.name === "github_pr_draft_review") draft = tool; } }, async () => {
			attempts++;
			return response;
		});
		await assert.rejects(draft.execute("call", {}), /may have completed.*do not retry automatically/);
		assert.equal(attempts, 1);
	}
	let draft, attempts = 0;
	registerGitHubTools({ registerTool(tool) { if (tool.name === "github_pr_draft_review") draft = tool; } }, async () => {
		attempts++;
		throw new Error("request interrupted");
	});
	await assert.rejects(draft.execute("call", {}), /request interrupted.*may have completed.*do not retry automatically/);
	assert.equal(attempts, 1);
});
