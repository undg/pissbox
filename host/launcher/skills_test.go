package launcher

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestLocalSkillsMountIsOptionalAndScoped(t *testing.T) {
	f := newFixture(t)
	out, status, calls := f.launch("", nil)
	if status != 0 || strings.Contains(strings.Join(calls[0], " "), "PISSBOX_SKILLS_DIR") {
		t.Fatalf("absent skills: %d %s %v", status, out, calls)
	}
	skills := filepath.Join(f.configDir, "pissbox", "skills")
	f.write(filepath.Join(skills, "maintenance", "SKILL.md"), "# local skill")
	out, status, calls = f.launch("", nil)
	if status != 0 {
		t.Fatalf("%d: %s", status, out)
	}
	args := calls[0]
	if !slices.Contains(args, skills) || !slices.Contains(args, "PISSBOX_SKILLS_DIR="+skills) {
		t.Fatalf("missing skills mount/env: %v", args)
	}
	if slices.Contains(args, filepath.Dir(skills)) || slices.Contains(args, f.userConfig) {
		t.Fatalf("exposed host config: %v", args)
	}
}

func TestLocalSkillsPathValidationPrecedesLaunch(t *testing.T) {
	f := newFixture(t)
	f.write(filepath.Join(f.configDir, "pissbox", "skills"), "not a directory")
	out, status, calls := f.launch("", nil)
	if status == 0 || !strings.Contains(out, "Local skills path must be a directory") || len(calls) != 0 {
		t.Fatalf("%d %s %v", status, out, calls)
	}
}

func TestLocalSkillsAbsentWhenConfigParentIsNotDirectory(t *testing.T) {
	parent := filepath.Join(t.TempDir(), "not-a-directory")
	if err := os.WriteFile(parent, nil, 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_CONFIG_HOME", parent)
	got, err := localSkillsDir(t.TempDir())
	if err != nil || got != "" {
		t.Fatalf("got %q, %v; want no optional skills", got, err)
	}
}

func TestLocalSkillsHomeFallbackAndPhysicalPath(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", "")
	target := t.TempDir()
	parent := filepath.Join(home, ".config", "pissbox")
	if err := os.MkdirAll(parent, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(parent, "skills")); err != nil {
		t.Fatal(err)
	}
	got, err := localSkillsDir(home)
	want, _ := filepath.EvalSymlinks(target)
	if err != nil || got != want {
		t.Fatalf("got %q, %v; want %q", got, err, want)
	}
}

func TestGlobalConfigCannotBeInsideLocalSkills(t *testing.T) {
	f := newFixture(t)
	path := filepath.Join(f.configDir, "pissbox", "skills", "config.toml")
	f.write(path, "")
	out, status, calls := f.launch("", map[string]string{"PISSBOX_CONFIG": path})
	if status == 0 || !strings.Contains(out, "Global configuration must not be inside") || len(calls) != 0 {
		t.Fatalf("%d %s %v", status, out, calls)
	}
}
