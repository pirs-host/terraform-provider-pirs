data "pirs_tags" "all" {}

output "tags" {
  value = { for t in data.pirs_tags.all.tags : t.tag => t.servers }
}
