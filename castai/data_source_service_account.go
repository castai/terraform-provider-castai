package castai

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-sdk/v2/diag"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/validation"
	"github.com/samber/lo"
)

const (
	FieldServiceAccountLookupName = "name"
)

func dataSourceServiceAccount() *schema.Resource {
	return &schema.Resource{
		ReadContext: dataSourceServiceAccountRead,
		Description: "Looks up a single service account in a Cast AI organization by its exact, case-sensitive " +
			"name, including ones created through the console. The resolved ID is the subject id for " +
			"castai_role_bindings without hardcoding it. The data source errors if no service account with the " +
			"given name exists.",
		Schema: map[string]*schema.Schema{
			FieldServiceAccountOrganizationID: {
				Type:             schema.TypeString,
				Required:         true,
				ValidateDiagFunc: validation.ToDiagFunc(validation.IsUUID),
				Description:      "Cast AI organization ID.",
			},
			FieldServiceAccountLookupName: {
				Type:             schema.TypeString,
				Required:         true,
				ValidateDiagFunc: validation.ToDiagFunc(validation.StringIsNotWhiteSpace),
				Description:      "Exact, case-sensitive name of the service account to look up.",
			},
			FieldServiceAccountDescription: {
				Type:        schema.TypeString,
				Computed:    true,
				Description: "Service account description.",
			},
			FieldServiceAccountEmail: {
				Type:        schema.TypeString,
				Computed:    true,
				Description: "Email of the service account.",
			},
			FieldServiceAccountManagedBy: {
				Type:        schema.TypeString,
				Computed:    true,
				Description: "How the service account was created, e.g. console or terraform.",
			},
			FieldServiceAccountAccessModel: {
				Type:        schema.TypeString,
				Computed:    true,
				Description: "How the service account gets its permissions: ACCESS_MODEL_ROLE_BASED or ACCESS_MODEL_FINE_GRAINED.",
			},
			FieldServiceAccountKeysCount: {
				Type:        schema.TypeInt,
				Computed:    true,
				Description: "Number of keys associated with the service account.",
			},
			FieldServiceAccountCreatedAt: {
				Type:        schema.TypeString,
				Computed:    true,
				Description: "Creation timestamp (RFC3339), empty when unknown.",
			},
			FieldServiceAccountAuthor: {
				Type:        schema.TypeList,
				Computed:    true,
				Description: "Author of the service account.",
				Elem:        serviceAccountAuthorSchemaResource(),
			},
		},
	}
}

func dataSourceServiceAccountRead(ctx context.Context, d *schema.ResourceData, meta any) diag.Diagnostics {
	client := meta.(*ProviderConfig).api
	organizationID := d.Get(FieldServiceAccountOrganizationID).(string)
	name := d.Get(FieldServiceAccountLookupName).(string)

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
	for name, value := range serviceAccountToMap(sa) {
		if name == "id" || name == "name" {
			continue
		}
		if err := d.Set(name, value); err != nil {
			return diag.FromErr(fmt.Errorf("setting %s: %w", name, err))
		}
	}

	return nil
}
