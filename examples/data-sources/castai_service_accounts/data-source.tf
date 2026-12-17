# List all service accounts of the organization and index them by name,
# including ones created through the console. Backend names are unique per
# organization, so the map has one entry per name.
data "castai_service_accounts" "all" {
  organization_id = var.organization_id
}

locals {
  sa_ids_by_name = { for sa in data.castai_service_accounts.all.service_accounts : sa.name => sa.id }
}

output "ci_deployer_id" {
  value = local.sa_ids_by_name["ci-deployer"]
}
