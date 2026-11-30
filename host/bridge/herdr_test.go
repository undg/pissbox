package bridge

import (
	"context"
	"path/filepath"
	"testing"
)

func TestHerdShowsCallsignWithoutChangingLifecycleBinding(t *testing.T) {
	dir, _ := fixture(t)
	socket := filepath.Join(dir, "herdr.sock")
	requests := herdFixture(t, socket)
	h := herdr{socket: socket, pane: "w1:p7"}
	var lastSeq float64
	for _, name := range []string{"Aiden", "Aiden Jasper"} {
		if err := h.Send(context.Background(), event{Version: 1, Kind: "state", State: "working", AgentName: name}); err != nil {
			t.Fatal(err)
		}
		state := receive(t, requests)
		if state.Method != "pane.report_agent" || state.Params["agent"] != "pissbox-pi" ||
			state.Params["source"] != "pissbox:pi" || state.Params["state"] != "working" {
			t.Fatalf("changed lifecycle binding: %+v", state)
		}
		metadata := receive(t, requests)
		if metadata.Method != "pane.report_metadata" || metadata.Params["display_agent"] != "pissbox: "+name ||
			metadata.Params["pane_id"] != "w1:p7" || metadata.Params["source"] != "pissbox:pi" ||
			metadata.Params["agent"] != "pissbox-pi" || metadata.Params["applies_to_source"] != "pissbox:pi" {
			t.Fatalf("incorrect sidebar label or missing authority guards: %+v", metadata)
		}
		seq := metadata.Params["seq"].(float64)
		if seq <= lastSeq || seq != state.Params["seq"] {
			t.Fatal("metadata sequence does not track lifecycle ordering")
		}
		lastSeq = seq
	}
	// Host cleanup does not know the callsign; it must still release the agent.
	if err := h.Send(context.Background(), event{Version: 1, Kind: "release"}); err != nil {
		t.Fatal(err)
	}
	release := receive(t, requests)
	if release.Method != "pane.release_agent" || release.Params["agent"] != "pissbox-pi" {
		t.Fatalf("cleanup depends on the display name: %+v", release)
	}
}
