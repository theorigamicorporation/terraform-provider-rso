// Copyright (c) The Origami Corporation
// SPDX-License-Identifier: LicenseRef-Proprietary

package provider_test

import (
	"fmt"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

func TestAccIngress(t *testing.T) {
	api := newAccAPI(t)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: example(t, "ingress"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("rso_external_service.web", "ports.0.protocol", "TCP"),
					resource.TestCheckResourceAttr("rso_ingress_route.web", "cert_resolver", "letsencrypt-http"),
					resource.TestCheckResourceAttr("rso_ingress_route.web", "entry_points.0", "websecure"),
					resource.TestCheckResourceAttr("rso_ingress_route.web", "routes.0.services.0.external_service", "tf-example-web"),
				),
			},
			{ResourceName: "rso_external_service.web", ImportState: true, ImportStateVerify: true},
			{ResourceName: "rso_ingress_route.web", ImportState: true, ImportStateVerify: true},
		},
	})
	if api != nil && (len(api.ExternalServices) != 0 || len(api.IngressRoutes) != 0) {
		t.Fatalf("ingress not destroyed: %v %v", api.ExternalServices, api.IngressRoutes)
	}
}

func TestAccIngressRouteWithoutTLS(t *testing.T) {
	api := newAccAPI(t)
	if api == nil {
		t.Skip("mock only")
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{{
			Config: example(t, "ingress") + `
resource "rso_ingress_route" "plain" {
  name          = "plain"
  cert_resolver = "none"
  entry_points  = ["web"]
  routes = [{
    match       = "Host(` + "`plain.example.com`" + `)"
    middlewares = ["redirect"]
    services = [{
      external_service = rso_external_service.web.name
      port             = 80
      scheme           = "http"
    }]
  }]
}`,
			Check: func(*terraform.State) error {
				in := api.IngressRoutes["plain"]
				if v, present := in["certResolver"]; !present || v != nil {
					return fmt.Errorf("certResolver must be sent as an explicit null, got %v (present=%v)", v, present)
				}
				return nil
			},
		}},
	})
}
