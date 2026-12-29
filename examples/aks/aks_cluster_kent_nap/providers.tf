provider "azurerm" {
  features {}
  subscription_id = var.subscription_id
}

# Helm provider 3.x uses a flat config schema (no nested kubernetes {} block).
provider "helm" {
  kubernetes = {
    host                   = azurerm_kubernetes_cluster.this.kube_config[0].host
    client_certificate     = base64decode(azurerm_kubernetes_cluster.this.kube_config[0].client_certificate)
    client_key             = base64decode(azurerm_kubernetes_cluster.this.kube_config[0].client_key)
    cluster_ca_certificate = base64decode(azurerm_kubernetes_cluster.this.kube_config[0].cluster_ca_certificate)
  }
}

provider "castai" {
  api_url   = var.castai_api_url
  api_token = var.castai_api_token
}
