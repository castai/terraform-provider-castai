package castai

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-sdk/v2/diag"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/validation"
	"github.com/samber/lo"
)

func dataSourceServiceAccount() *schema.Resource {
	return &schema.Resource{
		ReadContext: dataSourceServiceAccountRead,
		Description: "Looks up a single service account in a Cast AI organization by its exact, case-sensitive " +
			"name, including ones created through the console. The resolved ID is the subject id for " +
			"castai_role_bindings without hardcoding it. The data source errors if no service account with the " +
			"given name exists.",
		Schema: func() map[string]*schema.Schema {
			fields := map[string]*schema.Schema{
				FieldServiceAccountOrganizationID: {
					Type:             schema.TypeString,
					Required:         true,
					ValidateDiagFunc: validation.ToDiagFunc(validation.IsUUID),
					Description:      "Cast AI organization ID.",
				},
				FieldServiceAccountName: {
					Type:             schema.TypeString,
					Required:         true,
					ValidateDiagFunc: validation.ToDiagFunc(validation.StringIsNotWhiteSpace),
					Description:      "Exact, case-sensitive name of the service account to look up.",
				},
			}
			for name, field := range serviceAccountComputedFields() {
				fields[name] = field
			}
			return fields
		}(),
	}
}

func dataSourceServiceAccountRead(ctx context.Context, d *schema.ResourceData, meta any) diag.Diagnostics {
	client := meta.(*ProviderConfig).api
	organizationID := d.Get(FieldServiceAccountOrganizationID).(string)
	name := d.Get(FieldServiceAccountName).(string)

	// The name narrows the payload server-side (serviceAccountName filter);
	// listServiceAccounts additionally enforces an exact match client-side,
	// because the API does not document the filter's matching semantics.
	serviceAccounts, err := listServiceAccounts(ctx, client, organizationID, &name)
	if err != nil {
		return diag.FromErr(err)
	}

	// The backend enforces unique names per organization, so more than one
	// exact match should never happen; if it ever does, fail instead of
	// picking one.
	switch {
	case len(serviceAccounts) == 0:
		return diag.Errorf("no service account with name %q found in organization %s", name, organizationID)
	case len(serviceAccounts) > 1:
		return diag.Errorf("expected a single service account with name %q in organization %s, got %d", name, organizationID, len(serviceAccounts))
	}

	sa := serviceAccounts[0]
	d.SetId(lo.FromPtr(sa.Id))
	mapped := serviceAccountToMap(sa)
	for _, key := range []string{
		FieldServiceAccountDescription,
		FieldServiceAccountEmail,
		FieldServiceAccountManagedBy,
		FieldServiceAccountAccessModel,
		FieldServiceAccountKeysCount,
		FieldServiceAccountCreatedAt,
		FieldServiceAccountAuthor,
	} {
		if err := d.Set(key, mapped[key]); err != nil {
			return diag.FromErr(fmt.Errorf("setting %s: %w", key, err))
		}
	}

	return nil
}
