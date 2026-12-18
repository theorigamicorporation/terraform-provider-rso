// Copyright (c) The Origami Corporation
// SPDX-License-Identifier: LicenseRef-Proprietary

package guard

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// exceptions are files allowed to carry a refused name, each with the reason.
var exceptions = map[string]string{
	// The one place the provider translates plain names to the API's spellings.
	filepath.Join("internal", "provider", "api_values.go"): "values the platform API spells after the software behind it",
}

func TestOrdinaryTextPasses(t *testing.T) {
	if Refused("an ordinary sentence about queues and apps") != "" {
		t.Fatal("ordinary text was refused")
	}
}

// TestRepositoryIsClean reads every file of the repository and fails on a
// name that must not be published: the operator's own infrastructure and the
// products the platform is built on.
func TestRepositoryIsClean(t *testing.T) {
	root := filepath.Join("..", "..")
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name := entry.Name()
		if entry.IsDir() {
			if name == ".git" || name == "bin" || name == "dist" || name == ".terraform" {
				return filepath.SkipDir
			}
			return nil
		}
		rel, _ := filepath.Rel(root, path)
		if _, ok := exceptions[rel]; ok {
			return nil
		}
		// Dependency lists name other projects' modules, not ours.
		if name == "go.mod" || name == "go.sum" || name == "coverage.out" || name == "coverage.html" ||
			strings.HasSuffix(name, ".test") || strings.HasSuffix(name, ".svg") || strings.HasSuffix(name, ".png") {
			return nil
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for number, line := range strings.Split(string(raw), "\n") {
			if found := Refused(line); found != "" {
				t.Errorf("%s:%d: %q must not be in this repository", rel, number+1, found)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
