# Terraform provider for PIRS

Manage [PIRS](https://pirs.host) cloud servers as code: servers, SSH keys, projects, tags and the inbound firewall,
on top of the public PIRS API v1 (`https://pirs.host/api/v1`).

## Use

```hcl
terraform {
  required_providers {
    pirs = { source = "pirs-host/pirs" }
  }
}

provider "pirs" {}   # the API key comes from the PIRS_API_KEY environment variable

resource "pirs_ssh_key" "me" {
  name       = "laptop"
  public_key = file("~/.ssh/id_ed25519.pub")
}

resource "pirs_project" "shop" {
  name = "shop"
}

resource "pirs_server" "web" {
  plan       = "start"
  region     = "nl"
  os         = "debian"
  name       = "web-1"
  project_id = tonumber(pirs_project.shop.id)
  tags       = ["web", "prod"]
  depends_on = [pirs_ssh_key.me]   # account keys go onto every new server
}

resource "pirs_firewall" "web" {
  server_id = pirs_server.web.id
  policy    = "allowlist"
  rule {
    proto = "tcp"
    ports = "22,80,443"
  }
}

output "ip" { value = pirs_server.web.ip }
```

Create the API key in the PIRS panel (Settings → API keys). A full-access key creates, changes and deletes; a read-only key
is enough for the data sources. Keep it in the environment, never in a file:

```sh
export PIRS_API_KEY="pirs_..."
```

Orders are paid from the account balance: top it up in the panel first. Changing `plan`, `region` or `os` replaces the
server; `name`, `tags` and `project_id` change in place. `terraform import pirs_server.web <id>` works.

Full documentation: the Terraform Registry page of `pirs-host/pirs`, or [`docs/`](docs/) here. API reference:
https://pirs.host/en/developers/

## Build and test

```sh
go build -o terraform-provider-pirs .
go test ./...                      # unit tests against a mock API
```

Acceptance tests need a test PIRS API on a local address (`PIRS_ENDPOINT`, `PIRS_API_KEY`, `TF_ACC=1`) and refuse to run
against production.

## License

MIT, see [LICENSE](LICENSE).
