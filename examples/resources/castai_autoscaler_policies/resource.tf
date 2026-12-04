resource "castai_autoscaler_policies" "policies" {
  cluster_id  = castai_eks_cluster.test.id
  enabled     = true
  scoped_mode = false

  # soft_zonal_topology_spreading_enabled = true  # optional; omitted keeps the current server value

  cluster_limits {
    enabled = true

    cpu {
      max_cores = 10
    }
  }

  node_downscaler {
    empty_nodes_enabled = true
    empty_nodes_delay   = "90s"
  }

  unschedulable_pods {
    enabled                           = true
    partial_template_matching_enabled = true

    pod_pinner {
      enabled = true
    }
  }
}
