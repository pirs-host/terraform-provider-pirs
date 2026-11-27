package provider

import (
	"fmt"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

func TestProjectAndTagsLifecycle(t *testing.T) {
	m := newMock(t)
	m.env(t)
	cfg := func(project, tags string) string {
		return fmt.Sprintf(`
resource "pirs_project" "a" {
  name  = "Alpha"
  color = "blue"
}
resource "pirs_project" "b" {
  name = "Beta"
}
resource "pirs_server" "web" {
  plan       = "start"
  project_id = %s
  tags       = %s
}
data "pirs_tags" "all" {
  depends_on = [pirs_server.web]
}`, project, tags)
	}
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6ProviderFactories,
		Steps: []resource.TestStep{
			{Config: cfg("pirs_project.a.id", `["web", "prod"]`), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttrPair("pirs_server.web", "project_id", "pirs_project.a", "id"),
				resource.TestCheckResourceAttr("pirs_server.web", "tags.#", "2"),
				resource.TestCheckResourceAttr("pirs_project.a", "color", "blue"),
				resource.TestCheckNoResourceAttr("pirs_project.b", "color"),
				resource.TestCheckResourceAttr("data.pirs_tags.all", "tags.#", "2"),
			)},
			{ // move to the other project and change the tags: in place, no new order
				Config: cfg("pirs_project.b.id", `["web"]`), Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrPair("pirs_server.web", "project_id", "pirs_project.b", "id"),
					resource.TestCheckResourceAttr("pirs_server.web", "tags.#", "1"),
					func(*terraform.State) error {
						if m.posts != 1 {
							return fmt.Errorf("expected one order, got %d", m.posts)
						}
						return nil
					}),
			},
			{Config: cfg("null", `[]`), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckNoResourceAttr("pirs_server.web", "project_id"),
				resource.TestCheckResourceAttr("pirs_server.web", "tags.#", "0"),
			)},
			{ResourceName: "pirs_project.a", ImportState: true, ImportStateVerify: true},
		},
	})
	if len(m.projects) != 0 || len(m.servers) != 0 {
		t.Fatalf("destroy left projects %v servers %d", m.projects, len(m.servers))
	}
}

func TestProjectRenameRecolorAndErrors(t *testing.T) {
	m := newMock(t)
	m.env(t)
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6ProviderFactories,
		Steps: []resource.TestStep{
			{Config: `resource "pirs_project" "p" {
  name  = "One"
  color = "blue"
}`},
			{Config: `resource "pirs_project" "p" {
  name = "Two"
}`, Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("pirs_project.p", "name", "Two"),
				resource.TestCheckNoResourceAttr("pirs_project.p", "color"))},
			{Config: `resource "pirs_project" "p" {
  name = "Two"
}
resource "pirs_project" "dup" {
  name = "two"
}`, ExpectError: regexp.MustCompile(`already exists`)},
		},
	})
}

func TestProjectAndTagValidation(t *testing.T) {
	m := newMock(t)
	m.env(t)
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6ProviderFactories,
		Steps: []resource.TestStep{
			{Config: `resource "pirs_project" "p" {
  name = "  spaced  "
}`, ExpectError: regexp.MustCompile(`Invalid project name`)},
			{Config: `resource "pirs_project" "p" {
  name  = "ok"
  color = "magenta"
}`, ExpectError: regexp.MustCompile(`color value must be one of`)},
			{Config: `resource "pirs_server" "s" {
  plan = "start"
  tags = ["Prod"]
}`, ExpectError: regexp.MustCompile(`Invalid tag`)},
		},
	})
}

const fwServer = `resource "pirs_server" "web" {
  plan = "start"
}
`

func TestFirewallLifecycle(t *testing.T) {
	m := newMock(t)
	m.env(t)
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6ProviderFactories,
		Steps: []resource.TestStep{
			{Config: fwServer + `
resource "pirs_firewall" "fw" {
  server_id = pirs_server.web.id
  policy    = "allowlist"
  rule {
    ports = "22"
  }
  rule {
    proto   = "both"
    ports   = "80,443"
    sources = ["203.0.113.0/24", "198.51.100.7"]
    note    = "web"
  }
}`, Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("pirs_firewall.fw", "policy", "allowlist"),
				resource.TestCheckResourceAttr("pirs_firewall.fw", "ping", "true"),
				resource.TestCheckResourceAttr("pirs_firewall.fw", "state", "applied"),
				resource.TestCheckResourceAttr("pirs_firewall.fw", "rule.#", "2"),
				resource.TestCheckResourceAttr("pirs_firewall.fw", "rule.0.proto", "tcp"),
				resource.TestCheckResourceAttr("pirs_firewall.fw", "rule.0.sources.#", "0"),
				resource.TestCheckResourceAttr("pirs_firewall.fw", "rule.1.sources.#", "2"),
			)},
			{Config: fwServer + `
resource "pirs_firewall" "fw" {
  server_id = pirs_server.web.id
  policy    = "allowlist"
  ping      = false
  rule {
    ports = "22"
  }
}`, Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("pirs_firewall.fw", "ping", "false"),
				resource.TestCheckResourceAttr("pirs_firewall.fw", "rule.#", "1"))},
			{ResourceName: "pirs_firewall.fw", ImportState: true, ImportStateId: "", ImportStateIdFunc: func(s *terraform.State) (string, error) {
				return s.RootModule().Resources["pirs_server.web"].Primary.ID, nil
			}, ImportStateVerify: true, ImportStateVerifyIdentifierAttribute: "server_id", ImportStateVerifyIgnore: []string{"confirm_ssh_close"}},
		},
	})
	for _, fw := range m.firewalls { // destroy resets it to open
		if fw["policy"] != "open" {
			t.Fatalf("firewall not reset on destroy: %v", fw)
		}
	}
}

func TestFirewallSSHCloseNeedsConfirm(t *testing.T) {
	m := newMock(t)
	m.env(t)
	m.sshClosed = true
	cfg := func(extra string) string {
		return fwServer + `
resource "pirs_firewall" "fw" {
  server_id = pirs_server.web.id
  policy    = "allowlist"
  rule {
    ports = "443"
  }
` + extra + `
}`
	}
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6ProviderFactories,
		Steps: []resource.TestStep{
			{Config: cfg(""), ExpectError: regexp.MustCompile(`set confirm_ssh_close = true`)},
			{Config: cfg("confirm_ssh_close = true"), Check: resource.TestCheckResourceAttr("pirs_firewall.fw", "rule.#", "1")},
		},
	})
}

func TestFirewallValidation(t *testing.T) {
	m := newMock(t)
	m.env(t)
	bad := func(rule, want string) resource.TestStep {
		return resource.TestStep{Config: fwServer + `
resource "pirs_firewall" "fw" {
  server_id = pirs_server.web.id
  policy    = "allowlist"
  ` + rule + `
}`, ExpectError: regexp.MustCompile(want)}
	}
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6ProviderFactories,
		Steps: []resource.TestStep{
			bad(`rule {
    ports = "80, 443"
  }`, `Invalid ports`),
			bad(`rule {
    ports   = "80"
    sources = ["203.0.113.5/24"]
  }`, `write "203.0.113.5/24" as "203.0.113.0/24"`),
			bad(`rule {
    ports   = "80"
    sources = ["2001:db8::/32"]
  }`, `not an IPv4 network`),
			bad(`rule {
    ports = "80"
  }
  rule {
    ports = "80"
  }`, `Duplicate rule`),
			bad(`rule {
    proto = "icmp"
    ports = "80"
  }`, `proto value must be one of`),
		},
	})
}
