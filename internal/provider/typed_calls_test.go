// Copyright (c) The Origami Corporation
// SPDX-License-Identifier: LicenseRef-Proprietary

package provider_test

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// The provider talks to the platform through the SDK's typed calls only: the
// SDK checks every one of its documents against the API schema and uses no
// deprecated field, which a document written here would escape.
func TestProviderSendsNoDocumentsOfItsOwn(t *testing.T) {
	raw := regexp.MustCompile("\\.Do\\(|`\\s*(query|mutation|subscription)\\b")
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		body, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		for number, line := range strings.Split(string(body), "\n") {
			if raw.MatchString(line) {
				t.Errorf("%s:%d: use a typed call of the SDK instead of a document", file, number+1)
			}
		}
	}
}
