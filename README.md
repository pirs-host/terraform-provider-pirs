# PIRS for Terraform

[Registry](https://registry.terraform.io/providers/pirs-host/pirs/latest/docs) · [Examples](examples/) · [Changelog](CHANGELOG.md) · [API](https://pirs.host/en/developers/) · [Ansible](https://github.com/pirs-host/ansible-collection-cloud)

Inspect an existing fleet, compare cloud plans by country and manage servers on [PIRS](https://pirs.host).

## Your first plan

Create a **read-only** key in [API → Keys](https://pirs.host/panel/#/api) and provide it through the
`PIRS_API_KEY` environment variable. Save this as `main.tf` in an empty directory.

```hcl
terraform {
  required_providers {
    pirs = {
      source  = "pirs-host/pirs"
      version = "~> 0.2.0"
    }
  }
}

# Set PIRS_API_KEY in your environment. A read-only key is enough.
provider "pirs" {}

data "pirs_servers" "running" {
  status = "run"
}

output "running_count" {
  value = length(data.pirs_servers.running.servers)
}
```

```shell
terraform init
terraform plan
```

Expect a `running_count` output, which can be zero. This example makes no changes.
The [discovery example](examples/discovery/) adds a stock check for Germany and an ID-to-address map for machines tagged both `prod` and `web`.

## Work with existing infrastructure

| Task | Reference |
| --- | --- |
| Filter by project, region, plan, status or tags | [Servers](docs/data-sources/servers.md) |
| Get available offers, units and traffic allowances | [Plans](docs/data-sources/plans.md) · [Regions](docs/data-sources/regions.md) |
| Organize a fleet | [Project](docs/resources/project.md) · [Tags](docs/data-sources/tags.md) |
| Adopt a server | [Server and import](docs/resources/server.md) |
| Manage access | [SSH key](docs/resources/ssh_key.md) · [Firewall](docs/resources/firewall.md) |

Use the stable server ID for automation. Display names can repeat. Empty filters return all non-deleted servers.
For private addresses check each membership's `state` before connecting.

## Apply deliberately

The [complete example](examples/complete/) **orders two paid servers** when applied.
A full-access key is required for writes. All account SSH keys are installed on new machines.
Changes to `plan`, `region` or `os` replace the machine. Review `terraform plan` after importing and before applying.
Keep saved plans and state private.

## Development

With Go and the Terraform CLI installed, run `make test`, `make lint` and `make docs`.
Tests use an in-process API. Acceptance tests require a separate local test installation.
Please include your provider and Terraform versions in issue reports and remove secrets, IPs and account details.

[MIT license](LICENSE)
