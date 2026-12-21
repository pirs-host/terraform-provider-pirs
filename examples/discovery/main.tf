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
