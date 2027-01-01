package launcher

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"

	"gopkg.in/yaml.v3"
)

type releaseMetadata struct {
	Schema  int    `json:"schema"`
	Version string `json:"version"`
	OS      string `json:"os"`
	Arch    string `json:"arch"`
	Image   string `json:"image"`
	Archive string `json:"archive"`
}

// prepareRelease leaves source checkouts alone and registers bundled images in
// SBX's image store, not Docker's independent image store.
func (p *processes) prepareRelease(root string) int {
	path := filepath.Join(root, "release.json")
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return 0
	}
	if err != nil {
		return fail("Read release metadata: %s", err)
	}
	if !info.Mode().IsRegular() {
		return fail("Release metadata must be a regular file")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return fail("Read release metadata: %s", err)
	}
	var release releaseMetadata
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&release); err != nil {
		return fail("Invalid release metadata: %s", err)
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return fail("Invalid release metadata: trailing data")
	}
	if release.Schema != 1 || !regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]*$`).MatchString(release.Version) {
		return fail("Invalid release schema or version")
	}
	if (release.OS != "linux" && release.OS != "darwin") || (release.Arch != "amd64" && release.Arch != "arm64") || release.OS != runtime.GOOS || release.Arch != runtime.GOARCH {
		return fail("Release target %s/%s does not match host %s/%s", release.OS, release.Arch, runtime.GOOS, runtime.GOARCH)
	}
	tag := "release-" + release.Version + "-" + release.Arch
	if len(tag) > 128 || release.Image != "pissbox:"+tag || release.Archive != ".cache/images/pissbox-release-"+release.Arch+".tar" {
		return fail("Invalid release image or archive")
	}
	kitData, err := os.ReadFile(filepath.Join(root, "sbx-kit", "spec.yaml"))
	if err != nil {
		return fail("Read release kit: %s", err)
	}
	var kit struct {
		Sandbox struct {
			Image string `yaml:"image"`
		} `yaml:"sandbox"`
	}
	if err := yaml.Unmarshal(kitData, &kit); err != nil {
		return fail("Invalid release kit: %s", err)
	}
	if kit.Sandbox.Image != release.Image {
		return fail("Release kit image does not match metadata")
	}
	return p.registerReleaseImage(root, release)
}

func (p *processes) registerReleaseImage(root string, release releaseMetadata) int {
	listing, status := p.capture("sbx", []string{"template", "ls", "--quiet"}, nil)
	if status != 0 {
		fmt.Fprintln(os.Stderr, "Cannot query SBX release images")
		return status
	}
	for _, image := range strings.Split(listing, "\n") {
		if strings.TrimSpace(image) == release.Image {
			return 0
		}
	}
	archive := filepath.Join(root, filepath.FromSlash(release.Archive))
	resolved, err := filepath.EvalSymlinks(archive)
	if err != nil {
		return fail("Read bundled release image: %s", err)
	}
	resolvedRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return fail("Resolve release directory: %s", err)
	}
	relative, err := filepath.Rel(resolvedRoot, resolved)
	if err != nil || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
		return fail("Bundled release image escapes release directory")
	}
	info, err := os.Stat(resolved)
	if err != nil || !info.Mode().IsRegular() {
		return fail("Bundled release image must be a regular file")
	}
	fmt.Fprintf(os.Stderr, "Importing bundled SBX image %s\n", release.Image)
	status = p.sbx("template", "load", resolved)
	if status != 0 {
		fmt.Fprintln(os.Stderr, "Cannot import bundled SBX image; next launch will retry")
	}
	return status
}
