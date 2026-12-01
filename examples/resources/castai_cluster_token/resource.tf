resource "castai_cluster_token" "config_sync" {
  cluster_id = var.castai_cluster_id
  token_type = "CONFIG_SYNC"
  # Required to re-mint once the operator has presented the token:
  # rotate = true
}

output "config_sync_token" {
  value     = castai_cluster_token.config_sync.token
  sensitive = true
}
