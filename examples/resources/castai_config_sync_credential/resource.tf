# The credential for the castai-config-sync operator: a service account bound to the Config Sync Operator role
# on this cluster only, and an API key for it. Destroying or replacing it revokes the key.
# By default the key expires 365 days after creation. No time-based rotation is needed: replace the resource
# deliberately before expiry with `terraform apply -replace=castai_config_sync_credential.this`. Terraform then
# creates the replacement credential and updates the dependent Secret in the same apply.
#
# The old key is revoked FIRST, so choose a maintenance window: the operator may fail authentication (and its
# validating webhook may reject CRD changes) until the Secret is updated and the operator restarts. After apply:
#
# kubectl rollout restart -n castai-agent deploy/castai-config-sync
#
# See the optional time-based approach below only if you want Terraform to propose this replacement on a schedule.
resource "castai_config_sync_credential" "this" {
  cluster_id = var.cluster_id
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

# ─────────────────────────────────────────────────────────────────────────────────────────────────────────────
# Optional: if you want automatic rotation
# ─────────────────────────────────────────────────────────────────────────────────────────────────────────────
# If you prefer to rotate the credential yourself, you do not need anything below this line.
#
# This alternative replaces the credential every 300 days. The CAST AI API limits a key to 366 days, so the new
# key expires 365 days after the rotation timestamp. Automatic rotation needs the external `hashicorp/time`
# provider; it is not part of the castai provider. Merge this entry into your existing required_providers
# block (do not declare a second required_providers block):
#
# time = {
#   source  = "hashicorp/time"
#   version = "~> 0.14"
# }

# The rotation only happens when you run Terraform: once 300 days have passed, the plan proposes the replacement,
# so run apply regularly (for example from CI). The operator still needs its Secret updated and a pod restart.
resource "time_rotating" "config_sync" {
  rotation_days = 300
}

# Use this alternative INSTEAD of the basic castai_config_sync_credential resource above, not alongside it.
# In that case, point the Secret's API_KEY value at this resource's token instead.
resource "castai_config_sync_credential" "rotating" {
  cluster_id = var.cluster_id
  name       = "config-sync-rotating-${var.cluster_id}"
  expires_at = timeadd(time_rotating.config_sync.id, "8760h")

  lifecycle {
    replace_triggered_by = [time_rotating.config_sync]
  }
}
