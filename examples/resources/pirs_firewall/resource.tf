resource "pirs_firewall" "web" {
  server_id = pirs_server.web.id
  policy    = "allowlist"
  ping      = true

  # SSH only from the office
  rule {
    ports   = "22"
    sources = ["203.0.113.0/24"]
    note    = "office"
  }

  rule {
    proto = "both"
    ports = "80,443"
    note  = "web"
  }
}
