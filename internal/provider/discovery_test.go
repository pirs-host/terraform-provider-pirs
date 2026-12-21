package provider

import (
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"testing"
)

func TestDiscovery(t *testing.T) {
	m := newMock(t)
	m.env(t)
	m.servers["b"] = map[string]any{"id": "b", "name": "web", "region": "de", "status": "run", "plan": "start", "tags": []string{"prod", "api"}, "project": map[string]any{"id": 7, "name": "shop"}, "networks": []any{map[string]any{"id": 10, "state": "pending"}, map[string]any{"id": 2, "state": "applied", "ip": "10.77.0.4"}}}
	m.servers["a"] = map[string]any{"id": "a", "name": "web", "region": "fr", "status": "off", "tags": []string{"prod"}}
	m.servers["c"] = map[string]any{"id": "c", "status": "deleted"}
	resource.UnitTest(t, resource.TestCase{ProtoV6ProviderFactories: protoV6ProviderFactories, Steps: []resource.TestStep{{
		Config: `
 data "pirs_servers" "all" {}
 data "pirs_servers" "unassigned" { project_id = 0 }
 data "pirs_servers" "web" {
  project_id = 7
  tags = ["api","prod"]
  status = "run"
  region = "de"
  plan = "start"
 }
 data "pirs_servers" "none" { tags = ["prod","missing"] }
 data "pirs_plans" "in_stock" {
  region = "de"
  line = "regular"
  in_stock = true
 }
 data "pirs_plans" "not_available" {
  region = "fr"
  in_stock = false
 }
 data "pirs_plans" "empty" {
  region = "fr"
  in_stock = true
 }
 `,
		Check: resource.ComposeTestCheckFunc(
			resource.TestCheckResourceAttr("data.pirs_servers.all", "servers.#", "2"),
			resource.TestCheckResourceAttr("data.pirs_servers.all", "servers.0.id", "a"),
			resource.TestCheckResourceAttr("data.pirs_servers.all", "servers.0.networks.#", "0"),
			resource.TestCheckResourceAttr("data.pirs_servers.unassigned", "servers.#", "1"),
			resource.TestCheckResourceAttr("data.pirs_servers.web", "servers.#", "1"),
			resource.TestCheckResourceAttr("data.pirs_servers.web", "servers.0.tags.0", "api"),
			resource.TestCheckResourceAttr("data.pirs_servers.web", "servers.0.project_name", "shop"),
			resource.TestCheckResourceAttr("data.pirs_servers.web", "servers.0.networks.0.ip", "10.77.0.4"),
			resource.TestCheckResourceAttr("data.pirs_servers.web", "servers.0.networks.1.state", "pending"),
			resource.TestCheckResourceAttr("data.pirs_servers.none", "servers.#", "0"),
			resource.TestCheckResourceAttr("data.pirs_plans.in_stock", "plans.#", "1"),
			resource.TestCheckResourceAttr("data.pirs_plans.in_stock", "plans.0.regions.#", "1"),
			resource.TestCheckResourceAttr("data.pirs_plans.in_stock", "plans.0.regions.0.region", "de"),
			resource.TestCheckResourceAttr("data.pirs_plans.not_available", "plans.#", "1"),
			resource.TestCheckResourceAttr("data.pirs_plans.empty", "plans.#", "0"),
		),
	}}})
}
