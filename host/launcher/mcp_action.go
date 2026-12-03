package launcher

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var mcpServerName = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)

func validateMcpActions(o options) error {
	if len(o.mcpOn) > 0 && len(o.mcpOff) > 0 {
		return fmt.Errorf("--mcp-on and --mcp-off cannot be combined")
	}
	if len(o.mcpOn)+len(o.mcpOff) == 0 {
		return nil
	}
	if o.shell || o.list || o.deleteDir != "" || o.bridgeStop || o.bridgeReload || o.version || o.completion != "" {
		return fmt.Errorf("MCP actions cannot be combined with --shell, list, delete, bridge management, version, or completion")
	}
	if len(o.mcpOff) > 0 && (o.continued || o.recreate || len(o.secrets) > 0) {
		return fmt.Errorf("--mcp-off cannot be combined with --continue, --recreate, or --secret")
	}
	for _, names := range [][]string{o.mcpOn, o.mcpOff} {
		for _, name := range names {
			if !validMcpActionName(name) {
				return fmt.Errorf("MCP action requires server names containing only letters, numbers, dots, hyphens, or underscores, without a leading hyphen")
			}
			if strings.EqualFold(name, "all") && len(names) != 1 {
				return fmt.Errorf("MCP action all must be the sole value")
			}
		}
	}
	return nil
}

func validMcpActionName(name string) bool {
	return mcpServerName.MatchString(name) && !strings.HasPrefix(name, "-")
}

// registeredMcpServers uses only the name field, never printing registry metadata.
func registeredMcpServers(timeout time.Duration) ([]string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "sbx", "mcp", "ls", "--json")
	cmd.WaitDelay = time.Second
	data, err := cmd.Output()
	if err != nil {
		if ctx.Err() != nil {
			return nil, fmt.Errorf("listing registered MCP servers timed out")
		}
		return nil, fmt.Errorf("cannot list registered MCP servers: %w", err)
	}
	var entries []struct {
		Name *string `json:"name"`
	}
	if err := json.Unmarshal(data, &entries); err != nil || entries == nil {
		return nil, fmt.Errorf("invalid registered MCP server listing")
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		if entry.Name == nil || !validMcpActionName(*entry.Name) {
			return nil, fmt.Errorf("invalid registered MCP server name")
		}
		names = append(names, *entry.Name)
	}
	return names, nil
}

func selectMcpServers(names, defaults []string) ([]string, error) {
	if len(names) == 1 && strings.EqualFold(names[0], "all") {
		if len(defaults) > 0 {
			return defaults, nil
		}
		return registeredMcpServers(5 * time.Second)
	}
	return names, nil
}

func (p *processes) changeMcp(action, sandbox string, names []string) int {
	status := 0
	seen := map[string]bool{}
	for _, name := range names {
		if seen[name] {
			continue
		}
		seen[name] = true
		code := p.sbx("mcp", action, name, "--sandbox", sandbox)
		if code == 0 {
			fmt.Fprintf(os.Stderr, "MCP %s succeeded: %s in %s.\n", action, name, sandbox)
			continue
		}
		fmt.Fprintf(os.Stderr, "MCP %s failed: %s in %s (status %d); earlier changes remain.\n", action, name, sandbox, code)
		if status == 0 {
			status = code
		}
		if code >= 128 {
			break
		}
	}
	return status
}

func (p *processes) mcpOff(o options) int {
	name := o.name
	if name != "" {
		if !validName.MatchString(name) {
			return fail("Invalid sandbox name: %q", name)
		}
	} else {
		workspace := "."
		if len(o.workspaces) > 0 {
			workspace = o.workspaces[0]
		}
		if !isDir(workspace) {
			return fail("Directory does not exist: %s", workspace)
		}
		directory, err := physical(workspace)
		if err != nil {
			return fail("%s", err)
		}
		data, status := p.capture("sbx", []string{"ls", "--json"}, os.Stdin)
		if status != 0 {
			return status
		}
		list, err := sandboxListing(data, directory)
		if err != nil {
			return fail("%s", err)
		}
		var names []string
		for _, sandbox := range list {
			if sandbox.associated {
				names = append(names, sandbox.Name)
			}
		}
		if len(names) == 0 {
			return fail("No sandbox associated with directory: %s", directory)
		}
		name = names[0]
		if len(names) > 1 {
			for i, candidate := range names {
				fmt.Fprintf(os.Stderr, "  %d) %s\n", i+1, candidate)
			}
			for {
				fmt.Fprint(os.Stderr, "Select one sandbox number, or q to cancel: ")
				choice, status := p.readInput(false)
				if status != 0 {
					return status
				}
				if strings.EqualFold(strings.TrimSpace(choice), "q") {
					return 0
				}
				index, err := strconv.Atoi(strings.TrimSpace(choice))
				if err == nil && index > 0 && index <= len(names) {
					name = names[index-1]
					break
				}
				fmt.Fprintln(os.Stderr, "Choose a listed number or q.")
			}
		}
	}
	selected, err := selectMcpServers(o.mcpOff, nil)
	if err != nil {
		return fail("%s", err)
	}
	if len(o.mcpOff) == 1 && strings.EqualFold(o.mcpOff[0], "all") {
		fmt.Fprintln(os.Stderr, "Unloading registered servers only; unregistered attachments may remain.")
	}
	return p.changeMcp("unload", name, selected)
}
