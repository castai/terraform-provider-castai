data "azurerm_subscription" "current" {}

# Registers the cluster with CAST AI so `terraform destroy` cleanly de-registers it.
#
# No client_id / tenant_id / client_secret / federation_id: with KENT, node
# provisioning is delegated to Karpenter inside the cluster, so CAST AI's
# backend makes no Azure calls. Adding credentials makes the cluster
# permanently ineligible for KENT.
resource "castai_aks_cluster" "this" {
  name                = azurerm_kubernetes_cluster.this.name
  region              = azurerm_resource_group.this.location
  subscription_id     = data.azurerm_subscription.current.subscription_id
  node_resource_group = azurerm_kubernetes_cluster.this.node_resource_group
}

# Workload identity for castai-kentroller's Azure inventory reads (VM SKUs,
# subscription locations). Mirrors what `castctl` creates.
resource "azurerm_user_assigned_identity" "castai_kentroller" {
  name                = "${var.cluster_name}-kentroller-msi"
  resource_group_name = azurerm_resource_group.this.name
  location            = azurerm_resource_group.this.location
  tags                = var.tags
}

resource "azurerm_federated_identity_credential" "castai_kentroller" {
  name                      = "${azurerm_user_assigned_identity.castai_kentroller.name}-fid"
  user_assigned_identity_id = azurerm_user_assigned_identity.castai_kentroller.id
  issuer                    = azurerm_kubernetes_cluster.this.oidc_issuer_url
  subject                   = "system:serviceaccount:castai-agent:castai-kentroller"
  audience                  = ["api://AzureADTokenExchange"]
}

# Kentroller's Azure calls (SKUs, quota usages, locations) are subscription-level,
# so the role must be assigned at subscription scope.
# principal_type avoids PrincipalNotFound errors while the new identity
# replicates through Entra ID.
resource "azurerm_role_assignment" "castai_kentroller" {
  scope                = data.azurerm_subscription.current.id
  role_definition_name = var.kentroller_role_definition_name
  principal_id         = azurerm_user_assigned_identity.castai_kentroller.principal_id
  principal_type       = "ServicePrincipal"
}

# CAST AI umbrella chart with kent.enabled=true.
#
# A kent-preflight pre-install Job hard-fails if the Karpenter NodePool and
# AKSNodeClass CRDs aren't present. The depends_on below guarantees ordering.
#
# Do NOT use the castai/aks/castai module alongside this, since it would
# double-install castai-agent and castai-cluster-controller.
resource "helm_release" "castai" {
  name             = "castai"
  namespace        = "castai-agent"
  create_namespace = true
  repository       = "https://castai.github.io/helm-charts"
  chart            = "castai"

  # Nine subcharts + image pulls take ~5-7 min on first install, which is
  # longer than the default 300s helm timeout.
  timeout = 600

  values = [yamlencode({
    kent = {
      enabled = true
      # The chart doesn't derive the kvisor address from global.castai.grpcURL.
      "castai-kvisor" = {
        castai = { grpcAddr = var.castai_kvisor_grpc_url }
      }
      # Same cloud metadata castctl passes, so the agent matches the registered cluster without IMDS lookups.
      "castai-agent" = {
        additionalEnv = {
          AKS_SUBSCRIPTION_ID     = castai_aks_cluster.this.subscription_id
          AKS_LOCATION            = castai_aks_cluster.this.region
          AKS_NODE_RESOURCE_GROUP = castai_aks_cluster.this.node_resource_group
        }
      }
      "castai-kentroller" = {
        azure = {
          subscriptionID           = data.azurerm_subscription.current.subscription_id
          workloadIdentityClientID = azurerm_user_assigned_identity.castai_kentroller.client_id
        }
      }
    }
    global = {
      castai = {
        apiURL   = var.castai_api_url
        grpcURL  = var.castai_grpc_url
        provider = "aks"
      }
    }
  })]

  set_sensitive = [
    {
      name  = "global.castai.apiKey"
      value = castai_aks_cluster.this.cluster_token
    },
  ]

  depends_on = [
    # Uninstall the chart before Karpenter and the cluster go away on destroy.
    azurerm_kubernetes_cluster.this,
    helm_release.karpenter,
    kubectl_manifest.karpenter_default_nodeclass,
    kubectl_manifest.karpenter_default_nodepool,
    azurerm_federated_identity_credential.castai_kentroller,
    azurerm_role_assignment.castai_kentroller,
  ]
}
