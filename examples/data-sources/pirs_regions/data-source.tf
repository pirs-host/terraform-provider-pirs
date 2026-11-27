data "pirs_regions" "all" {}

output "region_ids" {
  value = [for r in data.pirs_regions.all.regions : r.id]
}
