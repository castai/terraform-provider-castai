package castai

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/hashicorp/terraform-plugin-sdk/v2/diag"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/validation"
	"github.com/samber/lo"

	"github.com/castai/terraform-provider-castai/castai/sdk"
)

const (
	FieldServiceAccountsOrganizationID = "organization_id"
	FieldServiceAccountsList           = "service_accounts"
	FieldServiceAccountManagedBy       = "managed_by"
	FieldServiceAccountAccessModel     = "access_model"
	FieldServiceAccountKeysCount       = "keys_count"
	FieldServiceAccountCreatedAt       = "created_at"

	// serviceAccountsListMaxPages caps pagination.
	serviceAccountsListMaxPages = 500
)

func dataSourceServiceAccounts() *schema.Resource {
	return &schema.Resource{
		ReadContext: dataSourceServiceAccountsRead,
		Description: "Lists service accounts in a Cast AI organization, including ones created through the " +
			"console. To look up a single service account by its exact name, use the castai_service_account " +
			"data source.",
		Schema: map[string]*schema.Schema{
			FieldServiceAccountsOrganizationID: {
				Type:             schema.TypeString,
				Required:         true,
				ValidateDiagFunc: validation.ToDiagFunc(validation.IsUUID),
				Description:      "Cast AI organization ID.",
			},
			FieldServiceAccountsList: {
				Type:        schema.TypeList,
				Computed:    true,
				Description: "List of service accounts in the organization, ordered by ID. Empty when there are none; this is not an error.",
				Elem:        serviceAccountSchemaResource(),
			},
		},
	}
}

// serviceAccountSchemaResource holds the fields describing a single service
// account list element in the castai_service_accounts data source. The
// computed fields are shared with the singular castai_service_account data
// source.
func serviceAccountSchemaResource() *schema.Resource {
	fields := map[string]*schema.Schema{
		"id": {
			Type:        schema.TypeString,
			Computed:    true,
			Description: "Service account UUID, e.g. to reference a subject in castai_role_bindings.",
		},
		"name": {
			Type:        schema.TypeString,
			Computed:    true,
			Description: "Service account name.",
		},
	}
	for name, field := range serviceAccountComputedFields() {
		fields[name] = field
	}
	return &schema.Resource{Schema: fields}
}

// serviceAccountComputedFields returns the service account fields shared
// between the castai_service_account data source output and the
// castai_service_accounts list element.
func serviceAccountComputedFields() map[string]*schema.Schema {
	return map[string]*schema.Schema{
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
	}
}

func serviceAccountAuthorSchemaResource() *schema.Resource {
	return &schema.Resource{
		Schema: map[string]*schema.Schema{
			FieldServiceAccountAuthorID:    {Type: schema.TypeString, Computed: true},
			FieldServiceAccountAuthorEmail: {Type: schema.TypeString, Computed: true},
			FieldServiceAccountAuthorKind:  {Type: schema.TypeString, Computed: true},
		},
	}
}

func dataSourceServiceAccountsRead(ctx context.Context, d *schema.ResourceData, meta any) diag.Diagnostics {
	client := meta.(*ProviderConfig).api
	organizationID := d.Get(FieldServiceAccountsOrganizationID).(string)

	serviceAccounts, err := listServiceAccounts(ctx, client, organizationID, nil)
	if err != nil {
		return diag.FromErr(err)
	}

	mapped := make([]map[string]any, 0, len(serviceAccounts))
	for _, sa := range serviceAccounts {
		mapped = append(mapped, serviceAccountToMap(sa))
	}

	d.SetId(organizationID)
	if err := d.Set(FieldServiceAccountsList, mapped); err != nil {
		return diag.FromErr(fmt.Errorf("setting service_accounts: %w", err))
	}

	return nil
}

// listServiceAccounts fetches all service accounts of an organization,
// following the pagination cursor until every page is retrieved. When
// nameFilter is set, it is passed to the API as the server-side
// serviceAccountName filter to reduce the payload, and the fully collected
// result is additionally narrowed to an exact name match client-side: the
// server-side matching semantics are not part of the API contract, and the
// singular lookup must return exact matches only. Filtering happens after the
// full collection, so the outcome never depends on per-page response shapes.
//
// Termination is driven purely by the empty next cursor; a repeated cursor is
// cut off by the seen-cursors guard, and the page cap bounds the loop
// regardless. Entries are deduplicated by ID (entries with a missing ID are
// always kept), and the result is sorted by ID to keep output stable across
// reads.
func listServiceAccounts(ctx context.Context, client sdk.ClientWithResponsesInterface, organizationID string, nameFilter *string) ([]sdk.CastaiServiceaccountsV1beta1ServiceAccount, error) {
	serviceAccounts := make([]sdk.CastaiServiceaccountsV1beta1ServiceAccount, 0)
	seenServiceAccountIDs := make(map[string]bool)
	seenCursors := make(map[string]bool)
	var cursor *string
	pages := 0
	for {
		pages++
		if pages > serviceAccountsListMaxPages {
			return nil, fmt.Errorf("listing service accounts: exceeded maximum of %d pages", serviceAccountsListMaxPages)
		}
		params := &sdk.ServiceAccountsAPIListServiceAccountsParams{
			PageCursor: cursor,
		}
		if nameFilter != nil {
			params.ServiceAccountName = nameFilter
		}
		resp, err := client.ServiceAccountsAPIListServiceAccountsWithResponse(ctx, organizationID, params)
		if e := sdk.CheckOKResponse(resp, err); e != nil {
			return nil, fmt.Errorf("listing service accounts: %w", e)
		}
		if resp == nil {
			return nil, fmt.Errorf("unexpected nil response from listing service accounts (status check returned OK)")
		}
		if resp.JSON200 == nil {
			return nil, fmt.Errorf("unexpected empty response from listing service accounts")
		}

		// Deduplicate by id: overlapping pages at cursor boundaries must not
		// yield the same service account twice. Entries without an id are
		// always kept so a malformed payload cannot silently drop accounts.
		for _, sa := range lo.FromPtr(resp.JSON200.ServiceAccounts) {
			saID := lo.FromPtr(sa.Id)
			if saID != "" {
				if seenServiceAccountIDs[saID] {
					continue
				}
				seenServiceAccountIDs[saID] = true
			}
			serviceAccounts = append(serviceAccounts, sa)
		}

		next := lo.FromPtr(resp.JSON200.NextPage.Cursor)
		if next == "" || seenCursors[next] {
			break
		}
		seenCursors[next] = true
		cursor = &next
	}

	// The API does not promise an order, so sort by service account ID to keep
	// ids and indexes stable across reads. The sort is stable, so entries with
	// a missing id keep their API order.
	slices.SortStableFunc(serviceAccounts, func(a, b sdk.CastaiServiceaccountsV1beta1ServiceAccount) int {
		return strings.Compare(lo.FromPtr(a.Id), lo.FromPtr(b.Id))
	})

	if nameFilter != nil {
		serviceAccounts = lo.Filter(serviceAccounts, func(sa sdk.CastaiServiceaccountsV1beta1ServiceAccount, _ int) bool {
			return lo.FromPtr(sa.Name) == *nameFilter
		})
	}

	return serviceAccounts, nil
}

func serviceAccountToMap(sa sdk.CastaiServiceaccountsV1beta1ServiceAccount) map[string]any {
	var createdAt string
	if sa.CreatedAt != nil {
		createdAt = sa.CreatedAt.Format(time.RFC3339)
	}

	return map[string]any{
		"id":           lo.FromPtr(sa.Id),
		"name":         lo.FromPtr(sa.Name),
		"description":  lo.FromPtr(sa.Description),
		"email":        lo.FromPtr(sa.Email),
		"managed_by":   lo.FromPtr(sa.ManagedBy),
		"access_model": string(lo.FromPtr(sa.AccessModel)),
		"keys_count":   int(lo.FromPtr(sa.KeysCount)),
		"created_at":   createdAt,
		"author":       serviceAccountAuthorToMap(sa.Author),
	}
}

func serviceAccountAuthorToMap(author *sdk.CastaiServiceaccountsV1beta1ServiceAccountAuthor) []map[string]any {
	if author == nil {
		return []map[string]any{}
	}
	return []map[string]any{
		{
			FieldServiceAccountAuthorID:    lo.FromPtr(author.Id),
			FieldServiceAccountAuthorEmail: lo.FromPtr(author.Email),
			FieldServiceAccountAuthorKind:  lo.FromPtr(author.Kind),
		},
	}
}
