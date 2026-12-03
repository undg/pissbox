package launcher

import (
	"slices"
	"testing"
)

func TestRemovedMcpFlagFailsBeforeLaunch(t *testing.T) {
	for _, args := range [][]string{{"--mcp", "browser"}, {"--mcp=browser"}} {
		f := newFixture(t)
		out, status, calls := f.launch("", nil, args...)
		if status == 0 || len(calls) != 0 {
			t.Fatalf("%q: status=%d calls=%v output=%s", args, status, calls, out)
		}
	}
	o, err := parse([]string{"--", "--mcp", "browser"})
	if err != nil || !slices.Equal(o.workspaces, []string{"--mcp", "browser"}) {
		t.Fatalf("paths=%q, err=%v", o.workspaces, err)
	}
}

func TestCreationUsesStaticMcpNoneAndAttachPreservesMode(t *testing.T) {
	for _, staged := range []bool{false, true} {
		f := newFixture(t)
		if staged {
			f.config("isolated_directories = ['deps']\n")
		}
		out, status, calls := f.launch("", nil, "-y")
		if status != 0 || flagValue(calls[0], "--static-mcp") != "none" {
			t.Fatalf("creation: status=%d calls=%v output=%s", status, calls, out)
		}
		out, status, calls = f.launch("", map[string]string{"CONFLICT": "1"}, "-y")
		if status != 0 || flagValue(calls[0], "--static-mcp") != "none" || flagValue(calls[len(calls)-1], "--static-mcp") != "" {
			t.Fatalf("attach: status=%d calls=%v output=%s", status, calls, out)
		}
	}
}

func TestRecreationKeepsStaticMcpNoneOnRetry(t *testing.T) {
	f := newFixture(t)
	out, status, calls := f.launch("", map[string]string{"CONFLICT_UNTIL_REMOVED": "1"}, "--recreate", "-y")
	if status != 0 || kinds(calls) != "run,rm,run" {
		t.Fatalf("status=%d calls=%v: %s", status, calls, out)
	}
	for _, i := range []int{0, 2} {
		if flagValue(calls[i], "--static-mcp") != "none" {
			t.Fatal(calls)
		}
	}
}
