terraform {
  required_providers {
    castai = {
      source = "castai/castai"
      # Needs a provider release newer than v9.27.0 (credentialless castai_aks_cluster, kent attribute).
    }
    azurerm = {
      source  = "hashicorp/azurerm"
      version = "~> 5.0"
    }
    helm = {
      source  = "hashicorp/helm"
      version = "~> 3.0"
    }
  }
  required_version = ">= 1.3.2"
}
