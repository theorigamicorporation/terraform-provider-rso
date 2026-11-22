// Copyright (c) The Origami Corporation
// SPDX-License-Identifier: LicenseRef-Proprietary

package provider_test

import (
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// The queues example: queue, topic, subscription, webhook, scheduled message,
// AMQP login and the endpoints data source.
func TestAccQueues(t *testing.T) {
	api := newAccAPI(t)
	changed := strings.Replace(example(t, "queues"), `schedule     = "0 * * * *"`, `schedule     = "*/30 * * * *"`, 1)
	// Import is verified without the outputs: a sensitive output has no value
	// the import check can read.
	plain, _, found := strings.Cut(example(t, "queues"), "\noutput ")
	if !found {
		t.Fatal("examples/queues has no output block")
	}
	changed = strings.Replace(changed, `url    = "https://hooks.example.com/rso"`, `url    = "https://hooks.example.com/v2"`+"\n  enabled = false", 1)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: example(t, "queues"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("rso_queue.orders", "status", "READY"),
					resource.TestCheckResourceAttr("rso_topic.events", "id", "tf-example-events"),
					resource.TestCheckResourceAttr("rso_topic_subscription.orders", "filter", "order.*"),
					resource.TestCheckResourceAttrSet("rso_topic_subscription.orders", "id"),
					resource.TestCheckResourceAttr("rso_queue_webhook.notify", "enabled", "true"),
					resource.TestCheckResourceAttrSet("rso_queue_webhook.notify", "dead_letter_queue"),
					resource.TestCheckResourceAttr("rso_scheduled_message.heartbeat", "enabled", "true"),
					resource.TestMatchResourceAttr("rso_queue_credential.worker", "uri", regexp.MustCompile(`^amqp://`)),
					resource.TestCheckResourceAttrSet("data.rso_queues.this", "http_endpoint"),
				),
			},
			{Config: plain},
			{ResourceName: "rso_queue.orders", ImportState: true, ImportStateVerify: true},
			{ResourceName: "rso_topic.events", ImportState: true, ImportStateVerify: true},
			{ResourceName: "rso_topic_subscription.orders", ImportState: true, ImportStateVerify: true},
			{ResourceName: "rso_scheduled_message.heartbeat", ImportState: true, ImportStateVerify: true},
			{
				ResourceName: "rso_queue_webhook.notify", ImportState: true, ImportStateVerify: true,
				// The platform never returns the signing secret.
				ImportStateVerifyIgnore: []string{"secret"},
			},
			{
				// The schedule and the webhook change in place.
				Config: changed,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("rso_scheduled_message.heartbeat", "schedule", "*/30 * * * *"),
					resource.TestCheckResourceAttr("rso_queue_webhook.notify", "url", "https://hooks.example.com/v2"),
					resource.TestCheckResourceAttr("rso_queue_webhook.notify", "enabled", "false"),
					func(*terraform.State) error {
						if api == nil {
							return nil
						}
						if hook := api.Webhooks["tf-example-notify"]; hook["enabled"] != false || hook["secret"] != "change-me" {
							return fmt.Errorf("webhook on the platform: %v", hook)
						}
						if got := api.Messages["tf-example-heartbeat"]["schedule"]; got != "*/30 * * * *" {
							return fmt.Errorf("schedule on the platform: %v", got)
						}
						return nil
					},
				),
			},
		},
	})
	if api != nil && (len(api.Queues)+len(api.Topics)+len(api.Subscriptions)+len(api.Webhooks)+len(api.Messages)+len(api.Credentials) != 0) {
		t.Fatalf("not destroyed: %v %v %v %v %v %v", api.Queues, api.Topics, api.Subscriptions, api.Webhooks, api.Messages, api.Credentials)
	}
}

// A name the platform refuses fails the apply with the platform's message.
func TestAccQueueInvalidName(t *testing.T) {
	newAccAPI(t)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{{
			Config:      `resource "rso_queue" "bad" { name = "rso-reserved" }`,
			ExpectError: regexp.MustCompile(`VALIDATION_ERROR`),
		}},
	})
}

// A webhook needs exactly one source; that is caught at plan time.
func TestAccQueueWebhookNeedsOneSource(t *testing.T) {
	newAccAPI(t)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{{
			Config: `resource "rso_queue_webhook" "bad" {
  name  = "both"
  topic = "a"
  queue = "b"
  url   = "https://hooks.example.com/x"
}`,
			ExpectError: regexp.MustCompile(`exactly one of topic and queue`),
		}},
	})
}

// A queue deleted behind Terraform's back is planned for creation again.
func TestAccQueueDrift(t *testing.T) {
	api := newAccAPI(t)
	if api == nil {
		t.Skip("needs the fake API")
	}
	config := `resource "rso_queue" "q" { name = "tf-example-drift" }`
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{Config: config},
			{
				PreConfig:          func() { delete(api.Queues, "tf-example-drift") },
				Config:             config,
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
			},
		},
	})
}
