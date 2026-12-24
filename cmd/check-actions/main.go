// check-actions enforces the repository's GitHub Actions policy offline.
package main

import (
	"fmt"
	"io/fs"
	"os"
	"path"
	"regexp"
	"strings"

	"go.yaml.in/yaml/v3"
)

func main() {
	if err := fs.WalkDir(os.DirFS("."), ".github", checkFile); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func checkFile(file string, entry fs.DirEntry, err error) error {
	if err != nil || entry.IsDir() {
		return err
	}
	ext := path.Ext(file)
	if ext != ".yml" && ext != ".yaml" {
		return nil
	}
	if path.Dir(file) != ".github/workflows" && entry.Name() != "action"+ext {
		return nil
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	var doc struct {
		Jobs map[string]job
		Runs job
	}
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return fmt.Errorf("%s: %w", file, err)
	}
	for name, j := range doc.Jobs {
		if err := j.check(); err != nil {
			return fmt.Errorf("%s: job %s: %w", file, name, err)
		}
	}
	if err := doc.Runs.check(); err != nil {
		return fmt.Errorf("%s: %w", file, err)
	}
	return nil
}

type job struct {
	Uses  string
	Steps []struct{ Uses string }
}

func (j job) check() error {
	if err := checkUses(j.Uses); err != nil {
		return err
	}
	for _, step := range j.Steps {
		if err := checkUses(step.Uses); err != nil {
			return err
		}
	}
	return nil
}

var fullSHA = regexp.MustCompile(`^[0-9a-fA-F]{40}$`)

func checkUses(uses string) error {
	if uses == "" || strings.HasPrefix(uses, "./") {
		return nil
	}
	name, ref, _ := strings.Cut(uses, "@")
	name = strings.ToLower(name)
	owner, _, _ := strings.Cut(name, "/")
	// Mirror Settings > Actions > General, including the two explicit exceptions.
	if owner != "hotaisle" && owner != "actions" && owner != "github" &&
		name != "extractions/setup-just" && name != "extractions/setup-crate" {
		return fmt.Errorf("%s is not on the repository's Actions allowlist", uses)
	}
	if !fullSHA.MatchString(ref) {
		return fmt.Errorf("%s must be pinned to a full commit SHA", uses)
	}
	return nil
}
