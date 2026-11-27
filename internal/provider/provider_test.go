package provider

import (
	"fmt"
	"regexp"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"github.com/pirs-host/terraform-provider-pirs/internal/client"
)

var protoV6ProviderFactories = map[string]func() (tfprotov6.ProviderServer, error){
	"pirs": providerserver.NewProtocol6WithError(New("test")()),
}

func init() { pollEvery = 20 * time.Millisecond }

// providerCfg configures the provider through the environment, as users are told to.
func (m *mockAPI) env(t *testing.T) {
	t.Setenv("PIRS_API_KEY", m.token)
	t.Setenv("PIRS_ENDPOINT", m.endpoint())
}

const sshPub = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl ci@example"

func TestServerLifecycle(t *testing.T) {
	m := newMock(t)
	m.env(t)
	cfg := func(name string, auto bool) string {
		return fmt.Sprintf(`
resource "pirs_server" "web" {
  plan       = "start"
  region     = "de"
  os         = "debian"
  name       = %q
  auto_renew = %v
}`, name, auto)
	}
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: cfg("web-1", true),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("pirs_server.web", "status", "run"),
					resource.TestCheckResourceAttr("pirs_server.web", "ip", "203.0.113.10"),
					resource.TestCheckResourceAttr("pirs_server.web", "os", "debian"),
					resource.TestCheckResourceAttr("pirs_server.web", "months", "1"),
					resource.TestCheckResourceAttrSet("pirs_server.web", "id"),
				),
			},
			{ // rename and switch auto-renew off: in place, the same server
				Config: cfg("web-2", false),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("pirs_server.web", "name", "web-2"),
					resource.TestCheckResourceAttr("pirs_server.web", "auto_renew", "false"),
					func(s *terraform.State) error {
						if m.posts != 1 {
							return fmt.Errorf("expected one order, got %d", m.posts)
						}
						return nil
					},
				),
			},
			{ResourceName: "pirs_server.web", ImportState: true, ImportStateVerify: true,
				ImportStateVerifyIgnore: []string{"timeouts", "wait_until_running", "months"}},
		},
	})
	if n := len(m.servers); n != 0 {
		t.Fatalf("destroy left %d servers", n)
	}
}

func TestServerMissingOutsideIsRecreated(t *testing.T) {
	m := newMock(t)
	m.env(t)
	cfg := `resource "pirs_server" "a" { plan = "start" }`
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6ProviderFactories,
		Steps: []resource.TestStep{
			{Config: cfg},
			{PreConfig: func() { m.mu.Lock(); m.servers = map[string]map[string]any{}; m.mu.Unlock() },
				Config: cfg, PlanOnly: true, ExpectNonEmptyPlan: true},
		},
	})
}

func TestServerWaitTimeoutKeepsTheServerInState(t *testing.T) {
	m := newMock(t)
	m.env(t)
	m.readyAfter = 40 // not ready within the 300 ms below (about 15 polls), ready by the time destroy has waited a little
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6ProviderFactories,
		Steps: []resource.TestStep{{
			Config: `resource "pirs_server" "slow" {
  plan = "start"
  timeouts = { create = "300ms" }
}`,
			ExpectError: regexp.MustCompile(`(?s)did not become ready.*timed out waiting for status`),
		}},
	})
	// the tainted resource was destroyed by the test harness: nothing is left paid and forgotten
	if n := len(m.servers); n != 0 {
		t.Fatalf("a server was left behind: %d", n)
	}
	if m.posts != 1 {
		t.Fatalf("expected exactly one order, got %d", m.posts)
	}
}

func TestServerNoWait(t *testing.T) {
	m := newMock(t)
	m.env(t)
	m.readyAfter = 3
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6ProviderFactories,
		Steps: []resource.TestStep{{
			Config: `resource "pirs_server" "fast" {
  plan               = "start"
  wait_until_running = false
}`,
			Check: resource.TestCheckResourceAttr("pirs_server.fast", "status", "create"),
		}},
	})
}

func TestServerErrorsAreClear(t *testing.T) {
	m := newMock(t)
	m.env(t)
	m.balance = 10
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6ProviderFactories,
		Steps: []resource.TestStep{
			{Config: `resource "pirs_server" "poor" {
  plan = "start"
}`, ExpectError: regexp.MustCompile(`not enough money on the PIRS balance`)},
		},
	})
}

func TestServerNameIsValidated(t *testing.T) {
	m := newMock(t)
	m.env(t)
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6ProviderFactories,
		Steps: []resource.TestStep{{Config: `resource "pirs_server" "bad" {
  plan = "start"
  name = "bad name!"
}`, ExpectError: regexp.MustCompile(`must be 1 to 24\s+characters`)}},
	})
}

func TestSSHKeyMustBeAPublicKey(t *testing.T) {
	m := newMock(t)
	m.env(t)
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6ProviderFactories,
		Steps: []resource.TestStep{{Config: `resource "pirs_ssh_key" "x" {
  name       = "x"
  public_key = "-----BEGIN OPENSSH PRIVATE KEY-----"
}`, ExpectError: regexp.MustCompile(`one OpenSSH public key line`)}},
	})
}

func TestProviderNeedsKey(t *testing.T) {
	t.Setenv("PIRS_API_KEY", "")
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6ProviderFactories,
		Steps:                    []resource.TestStep{{Config: `data "pirs_plans" "all" {}`, ExpectError: regexp.MustCompile(`Set the PIRS_API_KEY environment variable`)}},
	})
	t.Setenv("PIRS_API_KEY", "notakey")
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6ProviderFactories,
		Steps:                    []resource.TestStep{{Config: `data "pirs_plans" "all" {}`, ExpectError: regexp.MustCompile(`starts with "pirs_"`)}},
	})
}

func TestWrongKeyMessage(t *testing.T) {
	m := newMock(t)
	t.Setenv("PIRS_API_KEY", "pirs_wrongwrongwrongwrongwrongwrongwrong")
	t.Setenv("PIRS_ENDPOINT", m.endpoint())
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6ProviderFactories,
		Steps:                    []resource.TestStep{{Config: `data "pirs_plans" "all" {}`, ExpectError: regexp.MustCompile(`API key was not accepted`)}},
	})
}

func TestDataSources(t *testing.T) {
	m := newMock(t)
	m.env(t)
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6ProviderFactories,
		Steps: []resource.TestStep{{
			Config: `
data "pirs_plans" "all" {}
data "pirs_plans" "cloud" { line = "regular" }
data "pirs_regions" "all" {}`,
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("data.pirs_plans.all", "plans.#", "2"),
				resource.TestCheckResourceAttr("data.pirs_plans.all", "currency", "RUB"),
				resource.TestCheckResourceAttr("data.pirs_plans.all", "systems.debian", "Debian 12"),
				resource.TestCheckResourceAttr("data.pirs_plans.all", "plans.0.id", "start"),
				resource.TestCheckResourceAttr("data.pirs_plans.all", "plans.0.regions.0.region", "de"),
				resource.TestCheckResourceAttr("data.pirs_plans.all", "plans.0.regions.0.price_month", "690"),
				resource.TestCheckResourceAttr("data.pirs_plans.all", "plans.0.regions.1.traffic_tb_month", "20"),
				resource.TestCheckResourceAttr("data.pirs_plans.all", "plans.1.disk_gb", "0"),
				resource.TestCheckResourceAttr("data.pirs_plans.cloud", "plans.#", "1"),
				resource.TestCheckResourceAttr("data.pirs_regions.all", "regions.#", "2"),
				resource.TestCheckResourceAttr("data.pirs_regions.all", "regions.0.id", "de"),
				resource.TestCheckResourceAttr("data.pirs_regions.all", "regions.0.plan_ids.#", "2"),
				resource.TestCheckResourceAttr("data.pirs_regions.all", "regions.1.in_stock_plan_ids.#", "0"),
			),
		}},
	})
}

func TestSSHKeyLifecycle(t *testing.T) {
	m := newMock(t)
	m.env(t)
	cfg := func(name string) string {
		return fmt.Sprintf(`resource "pirs_ssh_key" "ci" {
  name       = %q
  public_key = %q
}`, name, sshPub)
	}
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6ProviderFactories,
		Steps: []resource.TestStep{
			{Config: cfg("ci"), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("pirs_ssh_key.ci", "id", "1"),
				resource.TestCheckResourceAttr("pirs_ssh_key.ci", "fingerprint", "SHA256:fp1"))},
			{Config: cfg("ci-renamed"), Check: resource.TestCheckResourceAttr("pirs_ssh_key.ci", "id", "2")}, // replaced
			{ResourceName: "pirs_ssh_key.ci", ImportState: true, ImportStateVerify: true, ImportStateVerifyIgnore: []string{"public_key"}},
		},
	})
	if len(m.keys) != 0 {
		t.Fatalf("destroy left keys: %v", m.keys)
	}
}

func TestSSHKeyWithoutApiSupportSaysSo(t *testing.T) {
	m := newMock(t)
	m.env(t)
	m.noKeyRoutes = true
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6ProviderFactories,
		Steps: []resource.TestStep{{
			Config: fmt.Sprintf(`resource "pirs_ssh_key" "ci" {
  name       = "ci"
  public_key = %q
}`, sshPub),
			ExpectError: regexp.MustCompile(`does not offer SSH key endpoints`),
		}},
	})
}

var _ = client.DefaultEndpoint

func TestDeleteWhileCreatingDoesNotLeaveAServer(t *testing.T) {
	m := newMock(t)
	m.env(t)
	m.readyAfter = 3
	m.resurrect = true
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6ProviderFactories,
		Steps: []resource.TestStep{{
			Config: `resource "pirs_server" "fast" {
  plan               = "start"
  wait_until_running = false
}`,
		}},
	})
	if len(m.servers) != 0 {
		t.Fatalf("server left behind: %d", len(m.servers))
	}
}
