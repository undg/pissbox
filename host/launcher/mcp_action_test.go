package launcher

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestMcpActionParsing(t *testing.T) {
	for _, tc := range []struct {
		args    []string
		on, off []string
	}{
		{[]string{"--mcp-on=browser,docs", "-m=metrics", "."}, []string{"browser", "docs", "metrics"}, nil},
		{[]string{"-M=all"}, nil, []string{"all"}},
		{[]string{"--mcp-off", "browser"}, nil, []string{"browser"}},
	} {
		o, err := parse(tc.args)
		if err != nil || !slices.Equal(o.mcpOn, tc.on) || !slices.Equal(o.mcpOff, tc.off) {
			t.Fatalf("parse %q: %+v, %v", tc.args, o, err)
		}
	}
	for _, args := range [][]string{
		{"--mcp-on"}, {"--mcp-off="}, {"-m=all,browser"}, {"-m=browser", "-m=ALL"},
		{"-M=-flag"}, {"-m=a,"}, {"-m=a b"}, {"-m=a", "-M=b"},
		{"-m=a", "--mcp=b"}, {"-m=a", "--shell"}, {"-M=a", "-c"},
		{"-M=a", "--recreate"}, {"-m=a", "--ls"}, {"-M=a", "--secret", "API", "host", "get"},
	} {
		f := newFixture(t)
		out, status, calls := f.launch("", nil, args...)
		if status == 0 || len(calls) != 0 {
			t.Errorf("%q: status=%d calls=%v: %s", args, status, calls, out)
		}
	}
}

func TestMcpOnCreatesOrAttachesBeforeStartingPi(t *testing.T) {
	for _, tc := range []struct {
		name, input string
		env         map[string]string
		args        []string
		steps       string
		last        []string
	}{
		{"new", "", map[string]string{"CREATED_NAME": "assigned"}, []string{"-m=browser,docs"}, "create,exec,mcp,mcp,run", []string{"run", "--name", "assigned", "--", "--pissbox-mcp-on"}},
		{"new continue", "", nil, []string{"-m=browser", "-c"}, "create,exec,mcp,run", []string{"run", "--name", "reported", "--", "--continue"}},
		{"named", "", map[string]string{"CREATED_NAME": "chosen"}, []string{"-m=browser", "--name=chosen"}, "create,exec,mcp,run", []string{"run", "--name", "chosen", "--", "--pissbox-mcp-on"}},
		{"attach", "p", map[string]string{"CONFLICT": "1"}, []string{"-m=browser"}, "create,exec,mcp,run", []string{"run", "--name", "reported", "--", "--pissbox-mcp-on"}},
		{"named attach", "p", map[string]string{"CONFLICT": "1"}, []string{"-m=browser", "--name=chosen"}, "create,exec,mcp,run", []string{"run", "--name", "chosen", "--", "--pissbox-mcp-on"}},
		{"menu continue", "c", map[string]string{"CONFLICT": "1"}, []string{"-m=browser"}, "create,exec,mcp,run", []string{"run", "--name", "reported", "--", "--continue"}},
		{"menu shell", "s", map[string]string{"CONFLICT": "1"}, []string{"-m=browser"}, "create,exec,exec", []string{"exec", "-it", "reported", "bash"}},
		{"cancel", "q", map[string]string{"CONFLICT": "1"}, []string{"-m=browser"}, "create", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			out, status, calls := f.launch(tc.input, tc.env, tc.args...)
			if status != 0 || kinds(calls) != tc.steps {
				t.Fatalf("status=%d calls=%v: %s", status, calls, out)
			}
			if flagValue(calls[0], "--static-mcp") != "none" {
				t.Fatalf("new sandbox must use static none: %v", calls)
			}
			if tc.last != nil && !slices.Equal(calls[len(calls)-1], tc.last) {
				t.Fatalf("last call %v, want %v", calls[len(calls)-1], tc.last)
			}
			for _, call := range calls {
				if call[0] == "mcp" && (call[1] != "load" || flagValue(call, "--sandbox") != flagValue(tc.last, "--name")) {
					t.Fatalf("wrong load: %v", call)
				}
			}
		})
	}
}

func TestMcpOnWaitsForIsolatedSetup(t *testing.T) {
	f := newFixture(t)
	f.config("isolated_directories = ['deps']")
	out, status, calls := f.launch("", nil, "--mcp-on=browser")
	if status != 0 || kinds(calls) != "create,mount,exec,exec,mcp,run" {
		t.Fatalf("status=%d calls=%v: %s", status, calls, out)
	}
	out, status, calls = f.launch("", map[string]string{"FINALIZE_STATUS": "23"}, "--mcp-on=browser")
	if status != 23 || kinds(calls) != "create,mount,exec,exec" {
		t.Fatalf("setup failed: status=%d calls=%v: %s", status, calls, out)
	}
}

func TestMcpOnAllUsesDefaultsOrRegistryAndExplicitOverrides(t *testing.T) {
	for _, tc := range []struct {
		name, config, arg, listing, want string
	}{
		{"configured", "[mcp]\nservers = ['browser', 'docs']", "--mcp-on=all", "broken", "browser,docs"},
		{"explicit overrides", "[mcp]\nservers = ['browser']", "--mcp-on=custom", "broken", "custom"},
		{"empty fallback", "[mcp]\nservers = []", "--mcp-on=all", `[{"name":"alpha","gateway":{"signed_in_as":"private"}},{"name":"beta"}]`, "alpha,beta"},
		{"missing fallback", "", "--mcp-on=all", `[{"name":"alpha"}]`, "alpha"},
		{"empty registry", "", "--mcp-on=all", `[]`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			f.write(f.userConfig, tc.config)
			out, status, calls := f.launch("", map[string]string{"MCP_LISTING": tc.listing}, tc.arg)
			if status != 0 || strings.Contains(out, "private") {
				t.Fatalf("status=%d calls=%v: %s", status, calls, out)
			}
			var loaded []string
			for _, call := range calls {
				if len(call) > 2 && call[0] == "mcp" && call[1] == "load" {
					loaded = append(loaded, call[2])
				}
			}
			if strings.Join(loaded, ",") != tc.want {
				t.Fatalf("loaded=%v, want %q; calls=%v", loaded, tc.want, calls)
			}
		})
	}
}

func TestMcpOnFailsClosedForRegistryAndConfigErrors(t *testing.T) {
	for _, env := range []map[string]string{
		{"MCP_LIST_STATUS": "5"}, {"MCP_LISTING": "null"}, {"MCP_LISTING": "{}"},
		{"MCP_LISTING": `[{"name":null}]`}, {"MCP_LISTING": `[{"name":"-bad"}]`},
	} {
		f := newFixture(t)
		out, status, calls := f.launch("", env, "--mcp-on=all")
		if status == 0 || kinds(calls) != "mcp" {
			t.Fatalf("status=%d calls=%v: %s", status, calls, out)
		}
		if _, err := os.Stat(f.state); !os.IsNotExist(err) {
			t.Fatalf("registry failure created state: %v", err)
		}
	}
	f := newFixture(t)
	f.write(f.userConfig, "[mcp]\nservers = [5]")
	out, status, calls := f.launch("", nil, "--mcp-on=all")
	if status == 0 || len(calls) != 0 {
		t.Fatalf("invalid config: status=%d calls=%v: %s", status, calls, out)
	}
	parent := filepath.Join(f.root, "not-a-directory")
	f.write(parent, "x")
	out, status, calls = f.launch("", map[string]string{"PISSBOX_CONFIG": "", "XDG_CONFIG_HOME": parent}, "--mcp-on=all")
	if status == 0 || len(calls) != 0 || !strings.Contains(out, "Cannot determine MCP defaults") {
		t.Fatalf("unreadable defaults: status=%d calls=%v: %s", status, calls, out)
	}
}

func TestMcpRegistryTimeoutFailsClosed(t *testing.T) {
	f := newFixture(t)
	t.Setenv("PATH", f.tools+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("LAUNCHER_LOG", f.log)
	t.Setenv("MCP_DELAY_MS", "1000")
	_, err := registeredMcpServers(50 * time.Millisecond)
	if err == nil || !strings.Contains(err.Error(), "timed out") {
		t.Fatalf("registry timeout: %v", err)
	}
}

func TestMcpPartialFailureDoesNotStartPiOrRollback(t *testing.T) {
	f := newFixture(t)
	out, status, calls := f.launch("", map[string]string{"MCP_FAIL_NAME": "bad"}, "--mcp-on=good,bad,last")
	if status != 7 || kinds(calls) != "create,exec,mcp,mcp,mcp" || !strings.Contains(out, "earlier changes remain") {
		t.Fatalf("status=%d calls=%v: %s", status, calls, out)
	}
	out, status, calls = f.launch("", map[string]string{"MCP_FAIL_NAME": "bad"}, "--name=target", "--mcp-off=good,bad,last")
	if status != 7 || kinds(calls) != "mcp,mcp,mcp" || !strings.Contains(out, "earlier changes remain") {
		t.Fatalf("status=%d calls=%v: %s", status, calls, out)
	}
}

func TestMcpDoesNotRepeatNamesOrContinueAfterInterrupt(t *testing.T) {
	f := newFixture(t)
	out, status, calls := f.launch("", nil, "--name=chosen", "--mcp-off=one,one,two", "-M=two")
	if status != 0 || kinds(calls) != "mcp,mcp" {
		t.Fatalf("duplicate unload: status=%d calls=%v: %s", status, calls, out)
	}
	for _, interrupted := range []string{"128", "130"} {
		out, status, calls = f.launch("", map[string]string{"MCP_FAIL_NAME": "bad", "MCP_FAIL_STATUS": interrupted}, "--name=chosen", "--mcp-off=first,bad,last")
		if fmt.Sprint(status) != interrupted || kinds(calls) != "mcp,mcp" {
			t.Fatalf("interrupted unload: status=%d calls=%v: %s", status, calls, out)
		}
	}
}

func TestMcpOffFailsWithoutAnUnambiguousTarget(t *testing.T) {
	f := newFixture(t)
	for _, tc := range []struct {
		input string
		args  []string
		env   map[string]string
		steps string
	}{
		{"", []string{"--mcp-off=browser", "--name=-bad"}, nil, ""},
		{"", []string{"--mcp-off=browser", "missing"}, nil, ""},
		{"", []string{"--mcp-off=browser"}, map[string]string{"LIST_STATUS": "9"}, "ls"},
		{"", []string{"--mcp-off=browser"}, map[string]string{"LISTING": "null"}, "ls"},
		{"", []string{"--mcp-off=all", "--name=chosen"}, map[string]string{"MCP_LIST_STATUS": "9"}, "mcp"},
	} {
		out, status, calls := f.launch(tc.input, tc.env, tc.args...)
		if status == 0 || kinds(calls) != tc.steps {
			t.Errorf("%q: status=%d calls=%v: %s", tc.args, status, calls, out)
		}
	}
}

func TestMcpOffTargetsExactlyOneExistingSandbox(t *testing.T) {
	f := newFixture(t)
	entry := func(name string) map[string]any {
		return map[string]any{"name": name, "agent": "pi", "status": "running", "workspaces": []string{f.project}}
	}
	listing, err := json.Marshal([]any{entry("first"), entry("second")})
	if err != nil {
		t.Fatal(err)
	}
	single, err := json.Marshal([]any{entry("first")})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		input          string
		args           []string
		listing        string
		steps, sandbox string
		status         int
	}{
		{"2\n", []string{"--mcp-off=browser"}, string(listing), "ls,mcp", "second", 0},
		{"0\n1\n", []string{"--mcp-off=browser", "-y"}, string(listing), "ls,mcp", "first", 0},
		{"q\n", []string{"--mcp-off=browser"}, string(listing), "ls", "", 0},
		{"", []string{"--mcp-off=browser"}, string(listing), "ls", "", 1},
		{"", []string{"--mcp-off=browser"}, `[]`, "ls", "", 1},
		{"", []string{"--mcp-off=browser"}, string(single), "ls,mcp", "first", 0},
		{"", []string{"--mcp-off=browser", "--name=chosen"}, "broken", "mcp", "chosen", 0},
	} {
		out, status, calls := f.launch(tc.input, map[string]string{"LISTING": tc.listing}, tc.args...)
		if status != tc.status || kinds(calls) != tc.steps {
			t.Fatalf("status=%d calls=%v: %s", status, calls, out)
		}
		if tc.sandbox != "" && flagValue(calls[len(calls)-1], "--sandbox") != tc.sandbox {
			t.Fatalf("wrong sandbox: %v", calls)
		}
		if tc.listing == string(listing) && (!strings.Contains(out, "1) first") || !strings.Contains(out, "2) second")) {
			t.Fatalf("incorrect selection menu: %s", out)
		}
	}
	f.write(f.userConfig, "not valid TOML")
	out, status, calls := f.launch("", map[string]string{"MCP_LISTING": `[{"name":"one"},{"name":"two"}]`}, "--name=chosen", "--mcp-off=all")
	if status != 0 || kinds(calls) != "mcp,mcp,mcp" || !strings.Contains(out, "unregistered attachments may remain") {
		t.Fatalf("status=%d calls=%v: %s", status, calls, out)
	}
	if got := fmt.Sprint(calls[1:]); !strings.Contains(got, "one --sandbox chosen") || !strings.Contains(got, "two --sandbox chosen") {
		t.Fatal(calls)
	}
}
