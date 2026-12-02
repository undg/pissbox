import assert from "node:assert/strict";
import { mkdirSync, mkdtempSync, readFileSync, readdirSync, utimesSync, writeFileSync } from "node:fs";
import path from "node:path";
import { EventEmitter } from "node:events";
import { fileURLToPath } from "node:url";
import test from "node:test";
import extension from "./pissbox-bridge.js";

const fixtures = fileURLToPath(new URL("../../.cache/test-fixtures/", import.meta.url));
mkdirSync(fixtures, { recursive: true });

function session(mode = "tui", ready = true) {
	const mailbox = mkdtempSync(path.join(fixtures, "extension-"));
	if (ready) {
		writeFileSync(path.join(mailbox, "ready"), "4\n");
		writeFileSync(path.join(mailbox, "generation"), JSON.stringify("a".repeat(32)));
	}
	const previous = process.env.PISSBOX_BRIDGE_DIR;
	process.env.PISSBOX_BRIDGE_DIR = mailbox;
	const handlers = new Map();
	const warnings = [];
	const bus = new EventEmitter();
	let idle = true;
	try {
		extension({
			events: bus,
			on: (name, handler) => handlers.set(name, [...(handlers.get(name) ?? []), handler]),
			registerTool() {},
			registerShortcut() {},
		});
	} finally {
		if (previous === undefined) delete process.env.PISSBOX_BRIDGE_DIR;
		else process.env.PISSBOX_BRIDGE_DIR = previous;
	}
	const ctx = {
		mode, cwd: "/workspace", isIdle: () => idle,
		sessionManager: { getSessionId: () => "test", getSessionName: () => undefined },
		ui: { notify: (message) => warnings.push(message) },
	};
	return {
		mailbox,
		warnings,
		bus,
		setIdle(value) { idle = value; },
		emit(name) { for (const handler of handlers.get(name) ?? []) handler({}, ctx); },
		events() {
			return readdirSync(mailbox).filter((name) => name.endsWith(".json")).sort()
				.map((name) => JSON.parse(readFileSync(path.join(mailbox, name), "utf8")));
		},
	};
}

test("preserves fast state transitions, nested prompts, final settlement and release", () => {
	const s = session();
	s.emit("session_start");
	s.setIdle(false);
	s.emit("agent_start");
	s.emit("agent_start");
	s.emit("ui_prompt_start");
	s.emit("ui_prompt_start");
	s.emit("ui_prompt_end");
	s.emit("ui_prompt_end");
	// agent_end may be followed by retries or queued work; only settled finishes.
	s.emit("agent_end");
	s.emit("agent_settled");
	s.setIdle(true);
	s.emit("agent_settled");
	s.emit("session_shutdown");
	s.emit("session_shutdown");
	assert.deepEqual(s.events(), [
		{ version: 1, kind: "state", state: "idle" },
		{ version: 1, kind: "state", state: "working" },
		{ version: 1, kind: "state", state: "blocked" },
		{ version: 1, kind: "state", state: "working" },
		{ version: 1, kind: "state", state: "idle" },
		{ version: 1, kind: "release" },
	]);
	assert.deepEqual(s.warnings, []);
});

test("publishes the assigned name even when the lifecycle state has not changed", async (t) => {
	const s = session();
	t.after(() => s.emit("session_shutdown"));
	const names = [];
	s.bus.on("pissbox:agent-name", (data) => names.push(data));
	s.emit("session_start");
	const [id] = readdirSync(path.join(s.mailbox, "agents"));
	writeFileSync(path.join(s.mailbox, "agents", id, "name-assignment.json"), JSON.stringify({
		version: 1, id, generation: "a".repeat(32), agentName: "Aiden",
	}));
	const deadline = Date.now() + 2000;
	while (s.events().length < 2 && Date.now() < deadline) {
		await new Promise((resolve) => setTimeout(resolve, 20));
	}
	assert.equal(s.events().length, 2);
	assert.deepEqual(s.events()[1], { version: 1, kind: "state", state: "idle", agentName: "Aiden" });
	assert.deepEqual(names, [{ sessionId: "test", agentName: "Aiden" }], "broadcast the allocation to other extensions");
	s.emit("session_shutdown");
	assert.deepEqual(s.events().at(-1), { version: 1, kind: "release", agentName: "Aiden" });
});

test("does not report Herd state for headless sessions or a stale mailbox", () => {
	for (const s of [session("rpc"), session("json"), session("tui", false)]) {
		s.emit("session_start");
		s.emit("agent_start");
		s.emit("ui_prompt_start");
		s.emit("session_shutdown");
		assert.deepEqual(s.events(), []);
		assert.deepEqual(s.warnings, []);
	}
	const stale = session();
	utimesSync(path.join(stale.mailbox, "ready"), new Date(0), new Date(0));
	stale.emit("session_start");
	assert.deepEqual(stale.events(), []);
	stale.emit("session_shutdown");
});

test("reload startup reflects a busy run and helper failure warns only once", () => {
	const s = session();
	s.setIdle(false);
	s.emit("session_start");
	assert.deepEqual(s.events(), [{ version: 1, kind: "state", state: "working" }]);
	utimesSync(path.join(s.mailbox, "ready"), new Date(0), new Date(0));
	s.emit("ui_prompt_start");
	s.emit("ui_prompt_end");
	s.emit("session_shutdown");
	assert.equal(s.warnings.length, 1);
	assert.equal(s.events().length, 1);
});
