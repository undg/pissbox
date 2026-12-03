package launcher

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"pissbox/host/config"
)

// loadGlobalConfig resolves, validates, and loads the user-level config. It
// only creates the starter for the default path; an explicit override must
// already exist. A starter creation failure warns unless MCP defaults are required.
func loadGlobalConfig(root, cwd string, mounts []string, requireMcpDefaults bool) (*config.Settings, int) {
	explicit := os.Getenv("PISSBOX_CONFIG")
	path, err := config.Path(explicit, cwd)
	if err != nil {
		return nil, fail("%s", err)
	}
	candidate, err := physicalCandidate(path)
	if err != nil {
		return nil, fail("%s", err)
	}
	for _, mount := range mounts {
		target, err := physicalCandidate(mount)
		if err != nil {
			return nil, fail("%s", err)
		}
		if within(candidate, target) {
			return nil, fail("Global configuration must not be inside a mounted workspace, Pi, or state directory: %s", path)
		}
	}
	if explicit != "" {
		if _, err := os.Stat(path); err != nil {
			if os.IsNotExist(err) {
				return nil, fail("Global configuration file does not exist: %s", path)
			}
			return nil, fail("read global configuration %s: %v", path, err)
		}
	} else if _, err := os.Stat(path); missing(err) {
		created, err := config.CreateStarter(path, root)
		if err != nil {
			if requireMcpDefaults {
				return nil, fail("Cannot determine MCP defaults from global configuration %s: %v", path, err)
			}
			fmt.Fprintf(os.Stderr, "Warning: Could not create global configuration %s: %v\n", path, err)
			return &config.Settings{}, 0
		}
		if created {
			return &config.Settings{}, 0
		}
	}
	settings, err := config.LoadSettings(path)
	if err != nil {
		return nil, fail("%s", err)
	}
	return settings, 0
}

// accessibleSecrets drops global entries whose command cannot run, warning by
// environment name. Entries overridden by a CLI secret are kept without probing.
func accessibleSecrets(secrets, overrides []secret) []secret {
	kept := secrets[:0]
	for _, s := range secrets {
		if overridden(s.Env, overrides) || commandRuns(s.Command) {
			kept = append(kept, s)
			continue
		}
		fmt.Fprintf(os.Stderr, "Warning: Global secret %s was not added: command could not be executed.\n", s.Env)
	}
	return kept
}

func overridden(env string, secrets []secret) bool {
	for _, s := range secrets {
		if s.Env == env {
			return true
		}
	}
	return false
}

func commandRuns(command string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "sh", "-c", command)
	cmd.Stdout = io.Discard
	cmd.Stderr = io.Discard
	return cmd.Run() == nil
}

// mergeSecrets applies CLI entries over global entries by environment name.
func mergeSecrets(global, cli []secret) []secret {
	merged := append([]secret(nil), global...)
	for _, candidate := range cli {
		replaced := false
		for i := range merged {
			if merged[i].Env == candidate.Env {
				merged[i] = candidate
				replaced = true
				break
			}
		}
		if !replaced {
			merged = append(merged, candidate)
		}
	}
	return merged
}

// physicalCandidate resolves symlinks in the existing part of path and keeps
// the missing suffix. It lets config safety checks work before state creation.
func physicalCandidate(path string) (string, error) {
	current, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	var suffix []string
	for {
		resolved, err := filepath.EvalSymlinks(current)
		if err == nil {
			for i := len(suffix) - 1; i >= 0; i-- {
				resolved = filepath.Join(resolved, suffix[i])
			}
			return resolved, nil
		}
		if !missing(err) {
			return "", err
		}
		parent := filepath.Dir(current)
		if parent == current {
			return "", err
		}
		suffix = append(suffix, filepath.Base(current))
		current = parent
	}
}

func missing(err error) bool {
	return errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR)
}

func within(path, dir string) bool {
	relative, err := filepath.Rel(dir, path)
	if err != nil {
		return false
	}
	return relative == "." || (relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator)))
}
