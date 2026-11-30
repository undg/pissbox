import assert from "node:assert/strict";
import test from "node:test";
import { isAgentCallsign } from "./agent-identity.js";

test("accepts host display labels without knowing the name pool or allocation policy", () => {
	for (const name of ["Rex", "Aiden Jasper", "Copper-7", "Custom Host Label", "Aiden Aiden", "Émile", "x".repeat(80)]) {
		assert.equal(isAgentCallsign(name), true, JSON.stringify(name));
	}
});

test("rejects malformed or unsafe host display labels", () => {
	for (const name of [undefined, null, 1, {}, "", " Aiden", "Aiden ", "x".repeat(81), "Aiden\n", "Aiden\tJasper", "\u001b[31mAiden", "Rex\u007f", "Rex\u009b"]) {
		assert.equal(isAgentCallsign(name), false, JSON.stringify(name));
	}
});
