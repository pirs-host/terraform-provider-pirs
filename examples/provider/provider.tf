terraform {
  required_providers {
    pirs = {
      source = "pirs-host/pirs"
    }
  }
}

# The key is read from the PIRS_API_KEY environment variable; do not write it here.
provider "pirs" {}
