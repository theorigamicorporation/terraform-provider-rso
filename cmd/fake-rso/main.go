// Copyright (c) The Origami Corporation
// SPDX-License-Identifier: LicenseRef-Proprietary

// Command fake-rso runs the in-memory fake RSO API so the examples can be
// tried with terraform or tofu without an account.
package main

import (
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"

	"github.com/theorigamicorporation/terraform-provider-rso/internal/fakerso"
)

func main() {
	addr := flag.String("listen", "127.0.0.1:8080", "address to listen on")
	flag.Parse()

	srv, err := fakerso.NewOn(*addr)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf(`Fake RSO API listening on %s

  export RSO_API_URL=%s
  export RSO_ACCESS_TOKEN=fake
  export RSO_TENANT=acme

To try rso_tenant, sign in as a service account instead of RSO_ACCESS_TOKEN
(any name and secret): a token works in the organisations that existed when
it was issued, and only a sign-in can be repeated.

  unset RSO_ACCESS_TOKEN RSO_TENANT
  export RSO_TOKEN_URL=%s
  export RSO_SERVICE_ACCOUNT_NAME=fake
  export RSO_SERVICE_ACCOUNT_SECRET=fake

Nothing is kept: every object is gone when this stops. Press Ctrl+C to stop.
`, srv.URL, srv.URL, srv.TokenURL())

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	<-sig
	srv.Close()
}
