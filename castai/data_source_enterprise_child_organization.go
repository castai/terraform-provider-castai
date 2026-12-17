package castai

import (
	"context"
	"fmt"
	"time"

	"github.com/hashicorp/terraform-plugin-sdk/v2/diag"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/validation"
	"github.com/samber/lo"

	"github.com/castai/terraform-provider-castai/castai/sdk/organization_management"
)

const (
	FieldEnterpriseChildOrgEnterpriseID = "enterprise_id"
	FieldEnterpriseChildOrgName         = "name"
	FieldEnterpriseChildOrgCreateTime   = "create_time"
	FieldEnterpriseChildOrgCounters     = "counters"

	FieldEnterpriseChildOrgCountersClusters     = "clusters"
	FieldEnterpriseChildOrgCountersUsers        = "users"
	FieldEnterpriseChildOrgCountersGroups       = "groups"
	FieldEnterpriseChildOrgCountersRoleBindings = "role_bindings"
)

func dataSourceEnterpriseChildOrganization() *schema.Resource {
	return &schema.Resource{
		ReadContext: dataSourceEnterpriseChildOrganizationRead,
		Description: "Looks up a child organization of a CAST AI enterprise organization by its exact name.",
		Schema: map[string]*schema.Schema{
			FieldEnterpriseChildOrgEnterpriseID: {
				Type:             schema.TypeString,
				Required:         true,
				ValidateDiagFunc: validation.ToDiagFunc(validation.IsUUID),
				Description:      "Enterprise organization ID.",
			},
			FieldEnterpriseChildOrgName: {
				Type:             schema.TypeString,
				Required:         true,
				ValidateDiagFunc: validation.ToDiagFunc(validation.StringIsNotEmpty),
				Description:      "Exact name of the child organization. Names are unique within an enterprise.",
			},
			FieldEnterpriseChildOrgCreateTime: {
				Type:        schema.TypeString,
				Computed:    true,
				Description: "Time the child organization was created, in RFC3339 format.",
			},
			FieldEnterpriseChildOrgCounters: {
				Type:        schema.TypeList,
				Computed:    true,
				Description: "Number of objects associated with the child organization.",
				Elem: &schema.Resource{
					Schema: map[string]*schema.Schema{
						FieldEnterpriseChildOrgCountersClusters: {
							Type:        schema.TypeInt,
							Computed:    true,
							Description: "Number of clusters in the organization.",
						},
						FieldEnterpriseChildOrgCountersUsers: {
							Type:        schema.TypeInt,
							Computed:    true,
							Description: "Number of users in the organization.",
						},
						FieldEnterpriseChildOrgCountersGroups: {
							Type:        schema.TypeInt,
							Computed:    true,
							Description: "Number of groups in the organization.",
						},
						FieldEnterpriseChildOrgCountersRoleBindings: {
							Type:        schema.TypeInt,
							Computed:    true,
							Description: "Number of role bindings in the organization.",
						},
					},
				},
			},
		},
	}
}

func dataSourceEnterpriseChildOrganizationRead(ctx context.Context, d *schema.ResourceData, meta any) diag.Diagnostics {
	client := meta.(*ProviderConfig).organizationManagementClient
	enterpriseID := d.Get(FieldEnterpriseChildOrgEnterpriseID).(string)
	name := d.Get(FieldEnterpriseChildOrgName).(string)

	children, err := listChildOrganizations(ctx, client, enterpriseID, name)
	if err != nil {
		return diag.FromErr(err)
	}

	switch len(children) {
	case 0:
		return diag.FromErr(fmt.Errorf("child organization %q not found in enterprise %s", name, enterpriseID))
	case 1:
	default:
		return diag.FromErr(fmt.Errorf("expected a single child organization named %q in enterprise %s, API returned %d duplicates", name, enterpriseID, len(children)))
	}

	child := children[0]
	d.SetId(lo.FromPtr(child.Id))

	createTime := ""
	if child.CreateTime != nil {
		createTime = child.CreateTime.Format(time.RFC3339)
	}
	if err := d.Set(FieldEnterpriseChildOrgCreateTime, createTime); err != nil {
		return diag.FromErr(fmt.Errorf("setting create_time: %w", err))
	}
	if err := d.Set(FieldEnterpriseChildOrgCounters, enterpriseChildOrgCountersToList(child.Counters)); err != nil {
		return diag.FromErr(fmt.Errorf("setting counters: %w", err))
	}

	return nil
}

func enterpriseChildOrgCountersToList(counters *organization_management.ChildOrganizationOrganizationCounters) []map[string]any {
	if counters == nil {
		return []map[string]any{}
	}
	return []map[string]any{{
		FieldEnterpriseChildOrgCountersClusters:     int(lo.FromPtr(counters.Clusters)),
		FieldEnterpriseChildOrgCountersUsers:        int(lo.FromPtr(counters.Users)),
		FieldEnterpriseChildOrgCountersGroups:       int(lo.FromPtr(counters.Groups)),
		FieldEnterpriseChildOrgCountersRoleBindings: int(lo.FromPtr(counters.RoleBindings)),
	}}
}
