//go:build tools

package tools

import (
	// Documentation generator for the Terraform Registry format: `go generate ./...`
	_ "github.com/hashicorp/terraform-plugin-docs/cmd/tfplugindocs"
)
