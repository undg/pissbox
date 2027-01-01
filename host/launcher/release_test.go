package launcher

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func releaseFixture(t *testing.T) (fixture, releaseMetadata) {
	t.Helper()
	f := newFixture(t)
	release := releaseMetadata{Schema: 1, Version: "v1.2.3", OS: runtime.GOOS, Arch: runtime.GOARCH, Image: "pissbox:release-v1.2.3-" + runtime.GOARCH, Archive: ".cache/images/pissbox-release-" + runtime.GOARCH + ".tar"}
	f.release(release)
	f.write(filepath.Join(f.root, "sbx-kit/spec.yaml"), "sandbox:\n  image: "+release.Image+"\n")
	f.write(filepath.Join(f.root, release.Archive), "synthetic image")
	return f, release
}
func (f fixture) release(release releaseMetadata) {
	f.t.Helper()
	data, err := json.Marshal(release)
	if err != nil {
		f.t.Fatal(err)
	}
	f.write(filepath.Join(f.root, "release.json"), string(data))
}

func TestReleaseImportsOnlyMissingImage(t *testing.T) {
	f, release := releaseFixture(t)
	for _, present := range []bool{false, true} {
		listing := "other:tag\n" + release.Image + "-not-exact\n"
		if present {
			listing += release.Image + "\n"
		}
		out, status, calls := f.launch("", map[string]string{"TEMPLATE_LISTING": listing}, "-y")
		if status != 0 {
			t.Fatalf("launch: %d %s", status, out)
		}
		if len(calls) == 0 || strings.Join(calls[0], " ") != "template ls --quiet" {
			t.Fatalf("query: %v", calls)
		}
		loads := 0
		for _, call := range calls {
			if len(call) > 1 && call[0] == "template" && call[1] == "load" {
				loads++
				if call[2] != filepath.Join(f.root, release.Archive) {
					t.Fatalf("archive: %v", call)
				}
			}
		}
		if (loads == 0) != present || loads > 1 {
			t.Fatalf("present=%v calls=%v", present, calls)
		}
	}
}

func TestReleaseQueryAndImportFailureRetry(t *testing.T) {
	for _, failure := range []string{"TEMPLATE_QUERY_STATUS", "TEMPLATE_LOAD_STATUS"} {
		t.Run(failure, func(t *testing.T) {
			f, _ := releaseFixture(t)
			out, status, calls := f.launch("", map[string]string{failure: "7"}, "-y")
			if status != 7 || !strings.Contains(out, "SBX") {
				t.Fatalf("status=%d output=%s", status, out)
			}
			for _, call := range calls {
				if call[0] == "run" || call[0] == "bridge" {
					t.Fatalf("continued after failure: %v", calls)
				}
			}
			if _, err := os.Stat(f.state); !os.IsNotExist(err) {
				t.Fatalf("created state: %v", err)
			}
			out, status, calls = f.launch("", nil, "-y")
			if status != 0 || len(calls) < 2 || calls[1][1] != "load" {
				t.Fatalf("retry: %d %s %v", status, out, calls)
			}
		})
	}
}

func TestReleaseRejectsInvalidMetadataBeforeSBX(t *testing.T) {
	cases := map[string]func(*releaseMetadata){
		"schema":         func(r *releaseMetadata) { r.Schema = 2 },
		"version":        func(r *releaseMetadata) { r.Version = "../bad" },
		"target":         func(r *releaseMetadata) { r.OS = "other" },
		"archive escape": func(r *releaseMetadata) { r.Archive = "../image.tar" },
		"image":          func(r *releaseMetadata) { r.Image = "unrelated:tag" },
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			f, r := releaseFixture(t)
			change(&r)
			f.release(r)
			out, status, calls := f.launch("", nil, "-y")
			if status == 0 || len(calls) != 0 {
				t.Fatalf("accepted invalid release: %d %s %v", status, out, calls)
			}
		})
	}
}

func TestReleaseHonorsConfigValidationAndManagementBypass(t *testing.T) {
	f, _ := releaseFixture(t)
	f.config("not valid toml = [")
	_, status, calls := f.launch("", nil, "-y")
	if status == 0 || len(calls) != 0 {
		t.Fatalf("config did not prevent SBX: %d %v", status, calls)
	}
	f.write(filepath.Join(f.root, "release.json"), "invalid metadata")
	_, status, calls = f.launch("", nil, "--help")
	if status != 0 || len(calls) != 0 {
		t.Fatalf("help: %d %v", status, calls)
	}
}

func TestReleaseRejectsKitMismatchAndEscapingArchive(t *testing.T) {
	for _, kind := range []string{"kit", "archive"} {
		t.Run(kind, func(t *testing.T) {
			f, r := releaseFixture(t)
			if kind == "kit" {
				f.write(filepath.Join(f.root, "sbx-kit/spec.yaml"), "sandbox:\n  image: wrong:tag\n")
			} else {
				archive := filepath.Join(f.root, r.Archive)
				if err := os.Remove(archive); err != nil {
					t.Fatal(err)
				}
				outside := filepath.Join(f.configDir, "outside.tar")
				f.write(outside, "image")
				if err := os.Symlink(outside, archive); err != nil {
					t.Fatal(err)
				}
			}
			out, status, calls := f.launch("", nil, "-y")
			if status == 0 {
				t.Fatalf("accepted %s: %s", kind, out)
			}
			for _, call := range calls {
				if len(call) > 1 && call[1] == "load" {
					t.Fatalf("unsafe import: %v", calls)
				}
			}
		})
	}
}

func TestReleaseExistingSandboxKeepsReadinessAttach(t *testing.T) {
	f, r := releaseFixture(t)
	out, status, calls := f.launch("", map[string]string{"TEMPLATE_LISTING": r.Image, "CONFLICT": "1"}, "-y")
	if status != 0 {
		t.Fatalf("attach: %d %s", status, out)
	}
	readiness := false
	for _, call := range calls {
		if call[0] == "exec" && strings.Contains(strings.Join(call, " "), "pissbox-readiness") {
			readiness = true
		}
	}
	if !readiness {
		t.Fatalf("missing readiness: %v", calls)
	}
}
