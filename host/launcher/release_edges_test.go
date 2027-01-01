package launcher

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReleaseRejectsMalformedMetadata(t *testing.T) {
	for _, kind := range []string{"unknown field", "trailing data", "symlink", "long version"} {
		t.Run(kind, func(t *testing.T) {
			f, r := releaseFixture(t)
			path := filepath.Join(f.root, "release.json")
			switch kind {
			case "unknown field":
				data, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				f.write(path, strings.TrimSuffix(string(data), "}")+`,"extra":true}`)
			case "trailing data":
				data, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				f.write(path, string(data)+" {}")
			case "symlink":
				target := filepath.Join(f.root, "metadata.json")
				if err := os.Rename(path, target); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(target, path); err != nil {
					t.Fatal(err)
				}
			case "long version":
				r.Version = strings.Repeat("a", 128)
				r.Image = "pissbox:release-" + r.Version + "-" + r.Arch
				f.release(r)
			}
			out, status, calls := f.launch("", nil, "-y")
			if status == 0 || len(calls) != 0 {
				t.Fatalf("accepted malformed metadata: %d %s %v", status, out, calls)
			}
		})
	}
}

func TestReleaseRequiresRegularArchiveOnlyWhenMissingFromSBX(t *testing.T) {
	for _, kind := range []string{"missing", "directory"} {
		t.Run(kind, func(t *testing.T) {
			f, r := releaseFixture(t)
			archive := filepath.Join(f.root, r.Archive)
			if err := os.Remove(archive); err != nil {
				t.Fatal(err)
			}
			if kind == "directory" {
				if err := os.Mkdir(archive, 0700); err != nil {
					t.Fatal(err)
				}
			}
			out, status, calls := f.launch("", nil, "-y")
			if status == 0 || len(calls) != 1 {
				t.Fatalf("accepted archive: %d %s %v", status, out, calls)
			}
			out, status, _ = f.launch("", map[string]string{"TEMPLATE_LISTING": r.Image}, "-y")
			if status != 0 {
				t.Fatalf("existing template requires archive: %d %s", status, out)
			}
		})
	}
}

func TestReleaseInvalidGlobalConfigPreventsSBX(t *testing.T) {
	f, _ := releaseFixture(t)
	f.write(f.userConfig, "invalid toml = [")
	out, status, calls := f.launch("", nil, "-y")
	if status == 0 || len(calls) != 0 {
		t.Fatalf("invalid config reached SBX: %d %s %v", status, out, calls)
	}
}

func TestReleaseMetadataDoesNotAffectManagement(t *testing.T) {
	for _, args := range [][]string{{"--version"}, {"--list"}, {"--delete", "unused", "-y"}} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			f, _ := releaseFixture(t)
			f.write(filepath.Join(f.root, "release.json"), "invalid metadata")
			out, _, calls := f.launch("", nil, args...)
			if strings.Contains(out, "release metadata") {
				t.Fatalf("management read release: %s", out)
			}
			for _, call := range calls {
				if call[0] == "template" {
					t.Fatalf("management queried images: %v", calls)
				}
			}
		})
	}
}
