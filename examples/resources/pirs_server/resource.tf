resource "pirs_server" "web" {
  plan       = "start"
  region     = "de"
  os         = "debian"
  name       = "web-1"
  auto_renew = true
  tags       = ["web"]

  timeouts = {
    create = "20m"
  }
}

output "web_ip" {
  value = pirs_server.web.ip
}
