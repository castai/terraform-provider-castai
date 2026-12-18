resource "castai_workload_scaling_policy" "services" {
  name              = "services"
  cluster_id        = castai_gke_cluster.dev.id
  apply_type        = "IMMEDIATE"
  management_option = "MANAGED"
  assignment_rules {
    rules {
      namespace {
        names = ["default", "kube-system"]
      }
    }
    rules {
      workload {
        gvk = ["Deployment", "StatefulSet"]
        labels_expressions {
          key      = "region"
          operator = "NotIn"
          values   = ["eu-west-1", "eu-west-2"]
        }
        labels_expressions {
          key      = "helm.sh/chart"
          operator = "Exists"
        }
      }
    }
  }

  hpa_converters {
    type = "AVERAGE_VALUE_FROM_ORIGINAL_REQUESTS"
  }

  hpa_settings {
    management_option = "MANAGED"
    take_ownership    = false

    native_hpa_spec {
      min_replicas = 2
      max_replicas = 20

      metrics {
        type = "RESOURCE"
        resource {
          name = "cpu"
          target {
            type  = "UTILIZATION"
            value = "80"
          }
        }
      }

      behavior {
        scale_down {
          stabilization_window_seconds = 300
          select_policy                = "MAX_CHANGE_POLICY_SELECT"
          policies {
            type           = "PODS_SCALING_POLICY"
            value          = 1
            period_seconds = 60
          }
        }
      }
    }
  }

  cpu {
    function = "QUANTILE"
    overhead = 0.15
    apply_threshold_strategy {
      type       = "PERCENTAGE"
      percentage = 0.1
    }
    args                     = ["0.9"]
    look_back_period_seconds = 172800
    min                      = 0.1
    max                      = 1
  }
  memory {
    function = "MAX"
    overhead = 0.35
    apply_threshold_strategy {
      type = "DEFAULT_ADAPTIVE"
    }
    limit {
      type       = "MULTIPLIER"
      multiplier = 1.5
    }
    management_option = "READ_ONLY"
  }
  predictive_scaling {
    cpu {
      enabled = true
    }
  }
  startup {
    period_seconds = 240
    two_phase_recommendations {
      enabled = true
      requests_on_startup {
        cpu_cores  = 0.5
        memory_gib = 1.5
      }
    }
  }
  downscaling {
    apply_type = "DEFERRED"
  }
  memory_event {
    apply_type = "IMMEDIATE"
  }
  anti_affinity {
    consider_anti_affinity = false
  }
  confidence {
    threshold = 0.9
  }
  rollout_behavior {
    type = "NO_DISRUPTION"
  }
  anomaly_detection {
    cpu_pressure {
      cpu_stall_threshold_percentage = 50
      min_pressured_pod_percentage   = 30
    }
  }
  jvm {
    memory {
      optimization = true
    }
  }
  scope {
    preset = "SCOPE_PRESET_INSTANCE_TYPE"
  }
  excluded_containers = ["container-1", "container-2"]
}
