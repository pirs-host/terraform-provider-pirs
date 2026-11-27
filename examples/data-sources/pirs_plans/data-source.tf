data "pirs_plans" "cloud" {
  line = "regular"
}

output "start_prices" {
  value = [for r in one([for p in data.pirs_plans.cloud.plans : p if p.id == "start"]).regions : "${r.region}: ${r.price_month}"]
}
