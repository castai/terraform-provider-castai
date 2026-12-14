data "castai_enterprise_child_organization" "team_b" {
  enterprise_id = var.enterprise_id
  name          = "team-b"
}

# use data.castai_enterprise_child_organization.team_b.id wherever a child org ID is needed
