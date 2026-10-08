resource "azurerm_resource_group" "this" {
  name     = var.cluster_name
  location = var.cluster_region
  tags     = var.tags
}

# A custom VNet, so the Karpenter controller knows which subnet to place nodes in.
resource "azurerm_virtual_network" "this" {
  name                = "${var.cluster_name}-network"
  location            = azurerm_resource_group.this.location
  resource_group_name = azurerm_resource_group.this.name
  address_space       = ["10.1.0.0/16"]
  tags                = var.tags
}

resource "azurerm_subnet" "nodes" {
  name                 = "nodes"
  virtual_network_name = azurerm_virtual_network.this.name
  resource_group_name  = azurerm_resource_group.this.name
  address_prefixes     = ["10.1.0.0/20"]
}

# SSH key for the Linux nodes. Karpenter passes the same key to the nodes it creates.
resource "tls_private_key" "nodes" {
  algorithm = "RSA"
  rsa_bits  = 4096
}

# AKS ready for self-hosted Karpenter for Azure.
#
# - Azure CNI overlay with the Cilium dataplane, as recommended by
#   karpenter-provider-azure.
# - The OIDC issuer and workload identity let both the Karpenter controller and
#   castai-kentroller authenticate to Azure with their own managed identities.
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
    name           = "system"
    node_count     = 2
    vm_size        = "Standard_D2s_v5"
    vnet_subnet_id = azurerm_subnet.nodes.id
  }

  linux_profile {
    admin_username = "azureuser"
    ssh_key {
      key_data = tls_private_key.nodes.public_key_openssh
    }
  }

  network_profile {
    network_plugin      = "azure"
    network_plugin_mode = "overlay"
    network_data_plane  = "cilium"
    network_policy      = "cilium"
  }

  # Karpenter is self-hosted, so AKS Node Auto Provisioning stays off.
  node_provisioning_profile {
    mode = "Manual"
  }

  identity {
    type = "SystemAssigned"
  }

  tags = var.tags
}
