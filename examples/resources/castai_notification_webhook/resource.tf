# Send CRITICAL and ERROR notifications of a cluster to PagerDuty.
# The routing key goes through a write-only argument, so it is not stored in the state.
resource "castai_notification_webhook" "pagerduty" {
  name         = "pagerduty-${castai_gke_cluster.this.name}"
  callback_url = "https://events.pagerduty.com/v2/enqueue"

  severity_triggers   = ["CRITICAL", "ERROR"]
  cluster_ids         = [castai_gke_cluster.this.id]
  include_clusterless = false

  request_template_wo = templatefile("${path.module}/pagerduty.json.tftpl", {
    routing_key = var.pagerduty_routing_key
  })
  # Increment to send a changed template or routing key.
  request_template_wo_version = 1
}

# Send all notifications to a generic endpoint that authenticates with an HTTP header.
resource "castai_notification_webhook" "generic" {
  name              = "alerts-gateway"
  callback_url      = "https://alerts.example.com/castai"
  severity_triggers = ["CRITICAL", "ERROR", "WARNING", "INFO", "SUCCESS"]

  request_template = jsonencode({
    title    = "{{ .Name }}"
    message  = "{{ .Message }}"
    severity = "{{ .Severity }}"
    cluster  = "{{ .Cluster.Name }}"
  })

  auth_keys_wo = {
    "Content-Type" = "application/json"
    Authorization  = "Bearer ${var.alerts_gateway_token}"
  }
  auth_keys_wo_version = 1
}
