resource "azurerm_resource_group" "this" {
  name     = var.cluster_name
  location = var.cluster_region
  tags     = var.tags
}

# AKS with Node Auto Provisioning (NAP, AKS-managed Karpenter).
#
# - Azure CNI overlay with the Cilium dataplane is a networking setup NAP supports.
# - The OIDC issuer and workload identity let castai-kentroller authenticate
#   to Azure with the managed identity in castai.tf.
# - default_node_pools = "Auto" makes AKS create the default Karpenter
#   NodePool and AKSNodeClass. KENT needs a Ready NodePool, otherwise the
#   cluster is reported as NOT_SUPPORTED.
resource "azurerm_kubernetes_cluster" "this" {
  name                = var.cluster_name
  resource_group_name = azurerm_resource_group.this.name
  location            = azurerm_resource_group.this.location
  dns_prefix          = var.cluster_name
  node_resource_group = "${var.cluster_name}-ng"
  kubernetes_version  = var.cluster_version

  oidc_issuer_enabled       = true
  workload_identity_enabled = true

  default_node_pool {
    name       = "system"
    node_count = 2
    vm_size    = "Standard_D2s_v5"
  }

  network_profile {
    network_plugin      = "azure"
    network_plugin_mode = "overlay"
    network_data_plane  = "cilium"
    network_policy      = "cilium"
  }

  node_provisioning_profile {
    mode               = "Auto"
    default_node_pools = "Auto"
  }

  identity {
    type = "SystemAssigned"
  }

  tags = var.tags
}
