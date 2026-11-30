/** Validate a host-provided display label without knowing the host's name pool. @param {unknown} name */
export function isAgentCallsign(name) {
	return typeof name === "string" && name.length > 0 && name.length <= 80 &&
		name.trim() === name && !/[\u0000-\u001f\u007f-\u009f]/.test(name);
}
