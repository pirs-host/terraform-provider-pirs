terraform {
  required_providers {
    pirs = {
      source  = "pirs-host/pirs"
      version = "~> 0.2.0"
    }
  }
}

# SSH keys of the account go onto every new server, so create them first.
resource "pirs_ssh_key" "deploy" {
  name       = "deploy"
  public_key = file(pathexpand("~/.ssh/id_ed25519.pub"))
}

data "pirs_plans" "cloud" {
  line = "regular"
}

resource "pirs_project" "shop" {
  name  = "Shop"
  color = "teal"
}

resource "pirs_server" "app" {
  count  = 2
  plan   = "start"
  region = "de"
  os     = "debian"
  name   = "app-${count.index + 1}"

  project_id = pirs_project.shop.id
  tags       = ["web", "env:prod"]

  depends_on = [pirs_ssh_key.deploy]
}

resource "pirs_firewall" "app" {
  count     = 2
  server_id = pirs_server.app[count.index].id
  policy    = "allowlist"

  rule {
    ports = "22"
  }

  rule {
    proto = "both"
    ports = "80,443"
  }
}

output "ips" {
  value = pirs_server.app[*].ip
}
