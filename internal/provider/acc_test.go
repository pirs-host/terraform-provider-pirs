package provider

// Acceptance tests run against a real PIRS API on a local test installation, never production:
//
//	PIRS_ENDPOINT=http://127.0.0.1:<port>/api/v1 PIRS_API_KEY=pirs_... TF_ACC=1 go test ./internal/provider -run TestAcc -v -timeout 20m
//
// They need PIRS_API_KEY and PIRS_ENDPOINT in the environment and refuse to run against pirs.host.

import (
	"context"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"github.com/pirs-host/terraform-provider-pirs/internal/client"
)

func accPreCheck(t *testing.T) *client.Client {
	t.Helper()
	if os.Getenv("TF_ACC") == "" {
		t.Skip("acceptance tests need TF_ACC=1 and a local test API")
	}
	key, ep := os.Getenv("PIRS_API_KEY"), os.Getenv("PIRS_ENDPOINT")
	if key == "" || ep == "" {
		t.Fatal("PIRS_API_KEY and PIRS_ENDPOINT must point to a local test API")
	}
	if !strings.Contains(ep, "127.0.0.1") && !strings.Contains(ep, "localhost") {
		t.Fatalf("acceptance tests run only against a local test API, not %q", ep)
	}
	pollEvery = 500 * time.Millisecond
	return client.New(ep, key, "acc")
}

func TestAccServerLifecycle(t *testing.T) {
	accPreCheck(t)
	cfg := func(name string, auto bool) string {
		return `
resource "pirs_server" "acc" {
  plan       = "start"
  region     = "de"
  os         = "debian"
  name       = "` + name + `"
  auto_renew = ` + map[bool]string{true: "true", false: "false"}[auto] + `
  timeouts   = { create = "2m" }
}`
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6ProviderFactories,
		Steps: []resource.TestStep{
			{Config: cfg("acc-one", true), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("pirs_server.acc", "status", "run"),
				resource.TestCheckResourceAttr("pirs_server.acc", "os", "debian"),
				resource.TestCheckResourceAttr("pirs_server.acc", "region", "de"),
				resource.TestCheckResourceAttr("pirs_server.acc", "name", "acc-one"),
				resource.TestCheckResourceAttrSet("pirs_server.acc", "ip"),
			)},
			{Config: cfg("acc-two", false), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("pirs_server.acc", "name", "acc-two"),
				resource.TestCheckResourceAttr("pirs_server.acc", "auto_renew", "false"),
			)},
			{ResourceName: "pirs_server.acc", ImportState: true, ImportStateVerify: true,
				ImportStateVerifyIgnore: []string{"timeouts", "wait_until_running", "months"}},
		},
	})
}

func TestAccServerGoneAfterDestroy(t *testing.T) {
	c := accPreCheck(t)
	var id string
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6ProviderFactories,
		Steps: []resource.TestStep{{
			Config: `resource "pirs_server" "gone" {
  plan = "mini"
}`,
			Check: func(s *terraform.State) error {
				id = s.RootModule().Resources["pirs_server.gone"].Primary.ID
				return nil
			},
		}},
	})
	if _, err := c.GetServer(context.Background(), id); !client.IsNotFound(err) {
		t.Fatalf("server %s still exists after destroy: %v", id, err)
	}
}

func TestAccDataSources(t *testing.T) {
	accPreCheck(t)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6ProviderFactories,
		Steps: []resource.TestStep{{
			Config: `
data "pirs_plans" "cloud" { line = "regular" }
data "pirs_regions" "all" {}`,
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttrSet("data.pirs_plans.cloud", "plans.0.id"),
				resource.TestCheckResourceAttrSet("data.pirs_plans.cloud", "plans.0.regions.0.price_month"),
				resource.TestCheckResourceAttrSet("data.pirs_plans.cloud", "systems.ubuntu"),
				resource.TestCheckResourceAttrSet("data.pirs_regions.all", "regions.0.id"),
			),
		}},
	})
}

func TestAccSSHKey(t *testing.T) {
	c := accPreCheck(t)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6ProviderFactories,
		Steps: []resource.TestStep{
			{Config: `resource "pirs_ssh_key" "acc" {
  name       = "acc-key"
  public_key = "` + sshPub + `"
}`, Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttrSet("pirs_ssh_key.acc", "id"),
				resource.TestMatchResourceAttr("pirs_ssh_key.acc", "fingerprint", regexp.MustCompile(`^SHA256:`)),
				resource.TestCheckResourceAttr("pirs_ssh_key.acc", "name", "acc-key"),
			)},
			{ResourceName: "pirs_ssh_key.acc", ImportState: true, ImportStateVerify: true, ImportStateVerifyIgnore: []string{"public_key"}},
		},
	})
	keys, err := c.ListSSHKeys(context.Background())
	if err != nil || len(keys) != 0 {
		t.Fatalf("keys left after destroy: %v %v", keys, err)
	}
}

func TestAccProjectAndTags(t *testing.T) {
	c := accPreCheck(t)
	cfg := func(project, tags string) string {
		return `
resource "pirs_project" "a" {
  name  = "acc-alpha"
  color = "teal"
}
resource "pirs_project" "b" {
  name = "acc-beta"
}
resource "pirs_server" "s" {
  plan       = "mini"
  project_id = ` + project + `
  tags       = ` + tags + `
}
data "pirs_tags" "all" {
  depends_on = [pirs_server.s]
}`
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6ProviderFactories,
		Steps: []resource.TestStep{
			{Config: cfg("pirs_project.a.id", `["web", "env:prod"]`), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttrPair("pirs_server.s", "project_id", "pirs_project.a", "id"),
				resource.TestCheckResourceAttr("pirs_server.s", "tags.#", "2"),
				resource.TestCheckResourceAttr("pirs_project.a", "color", "teal"),
				resource.TestCheckResourceAttr("data.pirs_tags.all", "tags.#", "2"),
			)},
			{Config: cfg("pirs_project.b.id", `["web"]`), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttrPair("pirs_server.s", "project_id", "pirs_project.b", "id"),
				resource.TestCheckResourceAttr("pirs_server.s", "tags.#", "1"),
			)},
			{Config: cfg("null", `[]`), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckNoResourceAttr("pirs_server.s", "project_id"),
				resource.TestCheckResourceAttr("pirs_server.s", "tags.#", "0"),
			)},
			{ResourceName: "pirs_project.a", ImportState: true, ImportStateVerify: true},
		},
	})
	ps, err := c.ListProjects(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range ps {
		if strings.HasPrefix(p.Name, "acc-") {
			t.Fatalf("project %q left after destroy", p.Name)
		}
	}
}

func TestAccFirewall(t *testing.T) {
	c := accPreCheck(t)
	var sid string
	cfg := func(body string) string {
		return `
resource "pirs_server" "s" {
  plan = "mini"
}
resource "pirs_firewall" "fw" {
  server_id = pirs_server.s.id
` + body + `
}`
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6ProviderFactories,
		Steps: []resource.TestStep{
			{Config: cfg(`
  policy = "allowlist"
  rule {
    ports = "22"
  }
  rule {
    proto   = "both"
    ports   = "80,443,8000-8100"
    sources = ["203.0.113.0/24", "198.51.100.7"]
    note    = "web"
  }`), Check: resource.ComposeAggregateTestCheckFunc(
				func(s *terraform.State) error { sid = s.RootModule().Resources["pirs_server.s"].Primary.ID; return nil },
				resource.TestCheckResourceAttr("pirs_firewall.fw", "policy", "allowlist"),
				resource.TestCheckResourceAttr("pirs_firewall.fw", "rule.#", "2"),
				resource.TestCheckResourceAttr("pirs_firewall.fw", "rule.1.ports", "80,443,8000-8100"),
				resource.TestCheckResourceAttr("pirs_firewall.fw", "rule.1.sources.#", "2"),
				resource.TestCheckResourceAttrSet("pirs_firewall.fw", "state"),
			)},
			// closing SSH is refused by the API unless confirmed: with the flag it goes through
			{Config: cfg(`
  policy            = "allowlist"
  ping              = false
  confirm_ssh_close = true
  rule {
    ports = "443"
  }`), Check: resource.TestCheckResourceAttr("pirs_firewall.fw", "ping", "false")},
			{ResourceName: "pirs_firewall.fw", ImportState: true, ImportStateIdFunc: func(*terraform.State) (string, error) { return sid, nil },
				ImportStateVerify: true, ImportStateVerifyIdentifierAttribute: "server_id", ImportStateVerifyIgnore: []string{"confirm_ssh_close"}},
		},
	})
	_ = c
}

func TestAccFirewallRefusesToCloseSSHWithoutConfirm(t *testing.T) {
	accPreCheck(t)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6ProviderFactories,
		Steps: []resource.TestStep{{Config: `
resource "pirs_server" "s" {
  plan = "mini"
}
resource "pirs_firewall" "fw" {
  server_id = pirs_server.s.id
  policy    = "allowlist"
  rule {
    ports = "443"
  }
}`, ExpectError: regexp.MustCompile(`set confirm_ssh_close = true`)}},
	})
}
