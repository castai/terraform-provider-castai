# Replaces the credential every 300 days. The CAST AI API limits an API key's lifetime to 366 days, so the key
# below is set to expire 365 days after the rotation timestamp. Drop this resource, the `expires_at` argument and
# the `lifecycle` block if you rotate the credential another way.
#
# The rotation only happens when Terraform runs: the plan proposes the replacement once the 300 days have passed,
# so apply regularly (for example from CI). Requires the hashicorp/time provider.
resource "time_rotating" "config_sync" {
  rotation_days = 300
}

# The credential for the castai-config-sync operator: a service account bound to the Config Sync Operator role
# on this cluster only, and an API key for it. Destroying or replacing it revokes the key.
resource "castai_config_sync_credential" "this" {
  cluster_id = var.cluster_id
  expires_at = timeadd(time_rotating.config_sync.id, "8760h")

  lifecycle {
    replace_triggered_by = [time_rotating.config_sync]
  }
}

# The operator reads its API key from a Secret in its own namespace. Install the castai-config-sync chart from
# https://castai.github.io/helm-charts with `apiKeySecret.name` set to this Secret. The key is read only when the
# operator starts, so restart the operator after the credential is replaced.
resource "kubernetes_secret_v1" "config_sync_api_key" {
  metadata {
    name      = "castai-config-sync-operator-token"
    namespace = "castai-agent"
  }

  data = {
    API_KEY = castai_config_sync_credential.this.token
  }
}
