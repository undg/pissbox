package launcher

import (
	"fmt"
	"os"
	"path/filepath"

	"pissbox/host/config"
)

// localSkillsDir selects optional machine-local skills, independently of the
// global config file override. Only this subdirectory is exposed to sandboxes.
func localSkillsDir(cwd string) (string, error) {
	path, err := config.Path("", cwd)
	if err != nil {
		return "", err
	}
	path = filepath.Join(filepath.Dir(path), "skills")
	info, err := os.Stat(path)
	if missing(err) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", fmt.Errorf("Local skills path must be a directory: %s", path)
	}
	return physical(path)
}
