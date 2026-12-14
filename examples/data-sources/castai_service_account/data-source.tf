# Look up a service account by its exact, case-sensitive name — including ones
# created through the console, which only exist on the CAST AI side. The
# resolved id is the subject id for castai_role_bindings.
data "castai_service_account" "ci" {
  organization_id = var.organization_id
  name            = "ci-deployer"
}

resource "castai_role_bindings" "ci_deployer" {
  organization_id = var.organization_id
  name            = "ci-deployer"
  role_id         = var.deployer_role_id

  scopes {
    kind        = "organization"
    resource_id = var.organization_id
  }

  subjects {
    subject {
      kind               = "service_account"
      service_account_id = data.castai_service_account.ci.id
    }
  }
}
