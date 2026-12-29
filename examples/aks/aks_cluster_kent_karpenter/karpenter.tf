locals {
  karpenter_namespace       = "kube-system"
  karpenter_service_account = "karpenter-sa"
}

# Workload identity for the Karpenter controller, following
# https://github.com/Azure/karpenter-provider-azure#installation-self-hosted-karpenter
resource "azurerm_user_assigned_identity" "karpenter" {
  name                = "${var.cluster_name}-karpenter-msi"
  resource_group_name = azurerm_resource_group.this.name
  location            = azurerm_resource_group.this.location
  tags                = var.tags
}

resource "azurerm_federated_identity_credential" "karpenter" {
  name                      = "${azurerm_user_assigned_identity.karpenter.name}-fid"
  user_assigned_identity_id = azurerm_user_assigned_identity.karpenter.id
  issuer                    = azurerm_kubernetes_cluster.this.oidc_issuer_url
  subject                   = "system:serviceaccount:${local.karpenter_namespace}:${local.karpenter_service_account}"
  audience                  = ["api://AzureADTokenExchange"]
}

# Karpenter creates VMs and NICs in the node resource group, and joins them to
# the subnet in the cluster resource group.
locals {
  karpenter_role_assignments = {
    node_rg_vm_contributor      = { scope = azurerm_kubernetes_cluster.this.node_resource_group_id, role = "Virtual Machine Contributor" }
    node_rg_network_contributor = { scope = azurerm_kubernetes_cluster.this.node_resource_group_id, role = "Network Contributor" }
    node_rg_identity_operator   = { scope = azurerm_kubernetes_cluster.this.node_resource_group_id, role = "Managed Identity Operator" }
    vnet_rg_network_contributor = { scope = azurerm_resource_group.this.id, role = "Network Contributor" }
  }
}

resource "azurerm_role_assignment" "karpenter" {
  for_each = local.karpenter_role_assignments

  scope                = each.value.scope
  role_definition_name = each.value.role
  principal_id         = azurerm_user_assigned_identity.karpenter.principal_id
  principal_type       = "ServicePrincipal"
}

# New nodes join the cluster with the bootstrap token AKS creates in kube-system.
# Self-hosted Karpenter doesn't rotate it: re-apply after AKS rotates the token.
data "kubernetes_resources" "bootstrap_token" {
  api_version    = "v1"
  kind           = "Secret"
  namespace      = "kube-system"
  field_selector = "type=bootstrap.kubernetes.io/token"

  depends_on = [azurerm_kubernetes_cluster.this]
}

locals {
  bootstrap_token_data = try(data.kubernetes_resources.bootstrap_token.objects[0].data, null)
  bootstrap_token = local.bootstrap_token_data == null ? null : format("%s.%s",
    base64decode(local.bootstrap_token_data["token-id"]),
    base64decode(local.bootstrap_token_data["token-secret"]),
  )
  kubelet_identity = azurerm_kubernetes_cluster.this.kubelet_identity[0]
}

# The token goes in a Secret, not Helm values: the helm provider copies values
# into non-sensitive state and plan output.
resource "kubernetes_secret_v1" "karpenter_bootstrap_token" {
  metadata {
    name      = "karpenter-bootstrap-token"
    namespace = local.karpenter_namespace
  }

  data = {
    KUBELET_BOOTSTRAP_TOKEN = local.bootstrap_token
  }

  lifecycle {
    precondition {
      condition     = local.bootstrap_token != null
      error_message = "No AKS bootstrap token Secret found in kube-system. Re-apply once AKS has created it."
    }
  }
}

# Values follow karpenter-values-template.yaml for the pinned chart version.
resource "helm_release" "karpenter" {
  name       = "karpenter"
  namespace  = local.karpenter_namespace
  repository = "oci://mcr.microsoft.com/aks/karpenter"
  chart      = "karpenter"
  version    = var.karpenter_version

  # See the EKS KENT example: not waiting for readiness keeps destroy ordering predictable.
  wait = false

  values = [yamlencode({
    # One replica fits the two-node system pool, which also hosts the CAST AI pods.
    replicas = 1
    controller = {
      env = [for k, v in {
        CLUSTER_NAME               = azurerm_kubernetes_cluster.this.name
        CLUSTER_ENDPOINT           = local.kube_config.host
        SSH_PUBLIC_KEY             = "${trimspace(tls_private_key.nodes.public_key_openssh)} azureuser"
        NETWORK_PLUGIN             = "azure"
        NETWORK_PLUGIN_MODE        = "overlay"
        NETWORK_POLICY             = "cilium"
        NETWORK_DATAPLANE          = "cilium"
        VNET_SUBNET_ID             = azurerm_subnet.nodes.id
        VNET_GUID                  = azurerm_virtual_network.this.guid
        NODE_IDENTITIES            = local.kubelet_identity.user_assigned_identity_id
        AZURE_SUBSCRIPTION_ID      = var.subscription_id
        LOCATION                   = azurerm_resource_group.this.location
        KUBELET_IDENTITY_CLIENT_ID = local.kubelet_identity.client_id
        AZURE_NODE_RESOURCE_GROUP  = azurerm_kubernetes_cluster.this.node_resource_group
        ARM_RESOURCE_GROUP         = azurerm_resource_group.this.name
        PROVISION_MODE             = "aksscriptless"
        USE_SIG                    = "false"
      } : { name = k, value = v }]
      envFrom = [{ secretRef = { name = kubernetes_secret_v1.karpenter_bootstrap_token.metadata[0].name } }]
      resources = {
        requests = { cpu = "1", memory = "1Gi" }
        limits   = { cpu = "1", memory = "1Gi" }
      }
    }
    serviceAccount = {
      name = local.karpenter_service_account
      annotations = {
        "azure.workload.identity/client-id" = azurerm_user_assigned_identity.karpenter.client_id
      }
    }
    podLabels = {
      "azure.workload.identity/use" = "true"
    }
  })]

  depends_on = [
    azurerm_federated_identity_credential.karpenter,
    azurerm_role_assignment.karpenter,
  ]
}

# Default AKSNodeClass and NodePool, based on examples/v1/general-purpose.yaml.
resource "kubectl_manifest" "karpenter_default_nodeclass" {
  yaml_body = yamlencode({
    apiVersion = "karpenter.azure.com/v1beta1"
    kind       = "AKSNodeClass"
    metadata   = { name = "default" }
    spec       = { imageFamily = "Ubuntu" }
  })

  depends_on = [helm_release.karpenter]
}

resource "kubectl_manifest" "karpenter_default_nodepool" {
  yaml_body = yamlencode({
    apiVersion = "karpenter.sh/v1"
    kind       = "NodePool"
    metadata   = { name = "default" }
    spec = {
      disruption = {
        consolidationPolicy = "WhenEmptyOrUnderutilized"
        consolidateAfter    = "30s"
      }
      template = {
        metadata = {
          # Lets Karpenter account for the Cilium DaemonSet overhead.
          labels = { "kubernetes.azure.com/ebpf-dataplane" = "cilium" }
        }
        spec = {
          nodeClassRef = {
            group = "karpenter.azure.com"
            kind  = "AKSNodeClass"
            name  = "default"
          }
          startupTaints = [{
            key    = "node.cilium.io/agent-not-ready"
            effect = "NoExecute"
            value  = "true"
          }]
          expireAfter = "Never"
          requirements = [
            { key = "kubernetes.io/arch", operator = "In", values = ["amd64"] },
            { key = "kubernetes.io/os", operator = "In", values = ["linux"] },
            { key = "karpenter.sh/capacity-type", operator = "In", values = ["on-demand", "spot"] },
            { key = "karpenter.azure.com/sku-family", operator = "In", values = ["D"] },
          ]
        }
      }
    }
  })

  depends_on = [kubectl_manifest.karpenter_default_nodeclass]
}
