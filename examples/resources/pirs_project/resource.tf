resource "pirs_project" "shop" {
  name  = "Shop"
  color = "teal"
}

resource "pirs_server" "web" {
  plan       = "start"
  project_id = pirs_project.shop.id
  tags       = ["web", "env:prod"]
}
