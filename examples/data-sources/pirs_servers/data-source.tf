data "pirs_servers" "web" {
  status = "run"
  tags   = ["prod", "web"]
}

# Key by stable ID. Two servers can have the same display name.
output "web_addresses" {
  value = { for s in data.pirs_servers.web.servers : s.id => s.ip if s.ip != "" }
}
