// Copyright (c) The Origami Corporation
// SPDX-License-Identifier: LicenseRef-Proprietary

// Terraform provider for the RSO cloud (rso.dev).
package main

import (
	"context"
	"flag"
	"log"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"

	"github.com/theorigamicorporation/terraform-provider-rso/internal/provider"
)

// version is set by the release build (-ldflags "-X main.version=...").
var version = "dev"

func main() {
	var debug bool
	flag.BoolVar(&debug, "debug", false, "run with support for debuggers like delve")
	flag.Parse()

	err := providerserver.Serve(context.Background(), provider.New(version), providerserver.ServeOpts{
		Address: "registry.terraform.io/theorigamicorporation/rso",
		Debug:   debug,
	})
	if err != nil {
		log.Fatal(err)
	}
}
