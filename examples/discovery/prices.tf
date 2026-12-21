data "pirs_plans" "available" {
  line     = "regular"
  region   = "de"
  in_stock = true
}

output "monthly_prices" {
  value = {
    currency = data.pirs_plans.available.currency
    units    = data.pirs_plans.available.units
    prices   = { for p in data.pirs_plans.available.plans : p.id => p.regions[0].price_month }
  }
}
