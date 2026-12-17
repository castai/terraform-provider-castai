resource "castai_enterprise_child_organization" "team_a" {
  enterprise_id = var.enterprise_id
  name          = "team-a"

  lifecycle {
    prevent_destroy = true
  }
}

# Import using <enterprise_id>/<child_org_id>
# terraform import castai_enterprise_child_organization.team_a <enterprise_id>/<child_org_id>
