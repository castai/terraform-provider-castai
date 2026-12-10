output "castai_cluster_id" {
  description = "CAST AI cluster ID."
  value       = castai_aks_cluster.this.id
}

output "castai_kentroller_client_id" {
  description = "Client ID of the managed identity used by castai-kentroller through workload identity."
  value       = azurerm_user_assigned_identity.castai_kentroller.client_id
}

output "castai_kent" {
  description = "KENT status reported by CAST AI. Empty until the agent reports; run `terraform refresh` to update."
  value       = castai_aks_cluster.this.kent
}
