variable "subscription_id" {
  type        = string
  description = "Azure subscription ID in which the AKS cluster and supporting resources will be created."
}

variable "cluster_name" {
  type        = string
  description = "AKS cluster name. Also used as the resource group name."
}

variable "cluster_region" {
  type        = string
  description = "Azure region in which the AKS cluster and supporting resources will be created."
}

variable "cluster_version" {
  type        = string
  description = "AKS Kubernetes version. Defaults to the latest version AKS recommends."
  default     = null
}

variable "tags" {
  type        = map(string)
  description = "Tags applied to created Azure resources."
  default     = {}
}

variable "karpenter_version" {
  type        = string
  description = "Version of the self-hosted Karpenter for Azure Helm chart (oci://mcr.microsoft.com/aks/karpenter/karpenter)."
  default     = "1.14.3"
}

variable "kentroller_role_definition_name" {
  type        = string
  description = "Azure role assigned to the castai-kentroller managed identity. Kentroller reads VM SKUs and subscription locations."
  default     = "Reader"
}

variable "castai_api_token" {
  type        = string
  description = "CAST AI API token created in console.cast.ai → Settings → API access. Sensitive."
  sensitive   = true
}

variable "castai_api_url" {
  type        = string
  description = "CAST AI API URL."
  default     = "https://api.cast.ai"
}

variable "castai_grpc_url" {
  type        = string
  description = "CAST AI gRPC URL (used by castai-agent and castai-kentroller for the StreamActions connection)."
  default     = "grpc.cast.ai:443"
}

variable "castai_kvisor_grpc_url" {
  type        = string
  description = "CAST AI gRPC address used by castai-kvisor. Set the regional address (for example kvisor.prod-eu.cast.ai:443) when using a non-default region."
  default     = "kvisor.prod-master.cast.ai:443"
}
