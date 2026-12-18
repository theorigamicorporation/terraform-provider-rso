// Copyright (c) The Origami Corporation
// SPDX-License-Identifier: LicenseRef-Proprietary

package provider_test

import (
	"os"
	"path/filepath"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"

	"github.com/theorigamicorporation/terraform-provider-rso/internal/fakerso"
	"github.com/theorigamicorporation/terraform-provider-rso/internal/provider"
)

// testAccProtoV6ProviderFactories runs the provider in-process for
// acceptance tests. It works with both terraform and tofu; pick the binary
// with TF_ACC_TERRAFORM_PATH.
var testAccProtoV6ProviderFactories = map[string]func() (tfprotov6.ProviderServer, error){
	"rso": providerserver.NewProtocol6WithError(provider.New("test")()),
}

// example returns examples/<name>/main.tf: the published examples are the test
// configurations, so an example that stops applying fails the build.
func example(t *testing.T, name string) string {
	t.Helper()
	body, err := os.ReadFile(filepath.Join("..", "..", "examples", name, "main.tf"))
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}

var outputBlock = regexp.MustCompile(`(?ms)^output "[^"]+" \{.*?^\}\n`)

// withoutOutputs drops the outputs of a configuration, for the steps before
// an import: an import starts from an empty state, where an output of a
// resource that is not imported has no value to show.
func withoutOutputs(config string) string {
	return outputBlock.ReplaceAllString(config, "")
}

// newAccAPI starts one fake API per test and points the provider at it.
// Acceptance tests are skipped without TF_ACC, as usual. With RSO_ACC_LIVE=1
// nothing is started: the tests then use the real credentials already in the
// environment (and the returned server is nil).
func newAccAPI(t *testing.T) *fakerso.Server {
	t.Helper()
	if os.Getenv("TF_ACC") == "" {
		t.Skip("acceptance tests are skipped unless TF_ACC is set")
	}
	if os.Getenv("RSO_ACC_LIVE") == "1" {
		return nil
	}
	api := fakerso.New()
	t.Cleanup(api.Close)
	t.Setenv("RSO_API_URL", api.URL)
	t.Setenv("RSO_ACCESS_TOKEN", "test-token")
	t.Setenv("RSO_TENANT", "acme")
	return api
}
