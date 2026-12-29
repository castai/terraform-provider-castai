package castai

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/hashicorp/terraform-plugin-sdk/v2/diag"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/retry"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/validation"
	"github.com/samber/lo"

	"github.com/castai/terraform-provider-castai/castai/sdk"
	"github.com/castai/terraform-provider-castai/castai/sdk/organization_management"
)

// childOrgCreateReadBackTimeout bounds the create read-back retry loop.
//
// It is a constant on purpose: a mutable package-level variable would be shared
// state that parallel tests race on. Tests shorten the loop by cancelling the
// context instead of by overriding this value.
//
// For that to work the loop must honor ctx.Done() rather than sleeping through
// the wait between attempts. ctx.Done() is also the only bound for callers
// that pass a context without a deadline of their own, which is what Terraform
// does, so this constant is the effective upper bound for them.
const childOrgCreateReadBackTimeout = 30 * time.Second

// headerCastaiOrganizationID names the organization a request acts on. The
// organization endpoints reject a child ID (400 "invalid organization id") unless
// the request carries it.
const headerCastaiOrganizationID = "X-castai-organization-id"

func resourceEnterpriseChildOrganization() *schema.Resource {
	return &schema.Resource{
		CreateContext: resourceEnterpriseChildOrganizationCreate,
		ReadContext:   resourceEnterpriseChildOrganizationRead,
		UpdateContext: resourceEnterpriseChildOrganizationUpdate,
		DeleteContext: resourceEnterpriseChildOrganizationDelete,
		Importer: &schema.ResourceImporter{
			StateContext: resourceEnterpriseChildOrganizationImport,
		},
		Description: "CAST AI child organization under an enterprise organization. " +
			"An organization that still has clusters cannot be destroyed until those clusters are removed. " +
			"Users with an enterprise role are added to the new organization automatically. " +
			"Import ID format: `<enterprise_id>/<child_org_id>`.",

		Schema: map[string]*schema.Schema{
			FieldEnterpriseChildOrgEnterpriseID: {
				Type:             schema.TypeString,
				Required:         true,
				ForceNew:         true,
				ValidateDiagFunc: validation.ToDiagFunc(validation.IsUUID),
				Description:      "Enterprise organization ID.",
			},
			FieldEnterpriseChildOrgName: {
				Type:             schema.TypeString,
				Required:         true,
				ValidateDiagFunc: validation.ToDiagFunc(validation.StringIsNotEmpty),
				Description:      "Name of the child organization. Names must be unique within the enterprise; a duplicate name is rejected by the API. Renaming is done in place.",
			},
			FieldEnterpriseChildOrgCreateTime: {
				Type:        schema.TypeString,
				Computed:    true,
				Description: "Time the child organization was created, in RFC3339 format.",
			},
		},
	}
}

func resourceEnterpriseChildOrganizationCreate(ctx context.Context, data *schema.ResourceData, meta any) diag.Diagnostics {
	provider := meta.(*ProviderConfig)
	enterpriseID := data.Get(FieldEnterpriseChildOrgEnterpriseID).(string)
	name := data.Get(FieldEnterpriseChildOrgName).(string)

	resp, err := provider.organizationManagementClient.EnterpriseAPICreateChildOrganizationWithResponse(ctx, enterpriseID, organization_management.CreateChildOrganizationRequestChildOrganization{
		Name: name,
	})
	if err := sdk.CheckOKResponse(resp, err); err != nil {
		return diag.FromErr(fmt.Errorf("creating child organization %q: %w", name, err))
	}
	if resp.JSON200 == nil || resp.JSON200.OrganizationId == nil {
		return diag.FromErr(fmt.Errorf("unexpected empty response from creating child organization %q", name))
	}

	// The ID is set before the read-back so that a failed read still saves the
	// created organization to state; the next apply then re-checks it instead of
	// orphaning it.
	childID := *resp.JSON200.OrganizationId
	data.SetId(childID)

	var org *sdk.CastaiUsersV1beta1Organization
	err = retry.RetryContext(ctx, childOrgCreateReadBackTimeout, func() *retry.RetryError {
		read, found, e := getEnterpriseChildOrganization(ctx, provider.api, enterpriseID, childID)
		if e != nil {
			return retry.NonRetryableError(e)
		}
		if !found {
			return retry.RetryableError(fmt.Errorf("child organization %s not visible yet", childID))
		}
		org = read
		return nil
	})
	if err != nil {
		return diag.FromErr(fmt.Errorf("child organization %s was created but could not be read: %w", childID, err))
	}

	if err := data.Set(FieldEnterpriseChildOrgName, org.Name); err != nil {
		return diag.FromErr(fmt.Errorf("setting name: %w", err))
	}
	if err := data.Set(FieldEnterpriseChildOrgCreateTime, formatChildOrgCreateTime(org.CreatedAt)); err != nil {
		return diag.FromErr(fmt.Errorf("setting create_time: %w", err))
	}

	return nil
}

func resourceEnterpriseChildOrganizationRead(ctx context.Context, data *schema.ResourceData, meta any) diag.Diagnostics {
	provider := meta.(*ProviderConfig)
	enterpriseID := data.Get(FieldEnterpriseChildOrgEnterpriseID).(string)

	org, found, err := getEnterpriseChildOrganization(ctx, provider.api, enterpriseID, data.Id())
	if err != nil {
		return diag.FromErr(err)
	}
	if !found {
		data.SetId("")
		return nil
	}

	if err := data.Set(FieldEnterpriseChildOrgName, org.Name); err != nil {
		return diag.FromErr(fmt.Errorf("setting name: %w", err))
	}
	if err := data.Set(FieldEnterpriseChildOrgCreateTime, formatChildOrgCreateTime(org.CreatedAt)); err != nil {
		return diag.FromErr(fmt.Errorf("setting create_time: %w", err))
	}

	return nil
}

// childOrgContextEditor names the child organization in headerCastaiOrganizationID.
func childOrgContextEditor(childID string) sdk.RequestEditorFn {
	return func(_ context.Context, req *http.Request) error {
		req.Header.Set(headerCastaiOrganizationID, childID)
		return nil
	}
}

// getEnterpriseChildOrganization fetches an organization by ID and verifies that its
// parent is the enterprise. found is false when the API reports 404, so callers can
// drop the resource from state.
func getEnterpriseChildOrganization(ctx context.Context, client sdk.ClientWithResponsesInterface, enterpriseID, id string) (org *sdk.CastaiUsersV1beta1Organization, found bool, err error) {
	rsp, err := client.UsersAPIGetOrganization(ctx, id, childOrgContextEditor(id))
	if err != nil {
		return nil, false, fmt.Errorf("reading child organization %s: %w", id, err)
	}
	resp, err := sdk.ParseUsersAPIGetOrganizationResponse(rsp)
	if err != nil {
		return nil, false, fmt.Errorf("reading child organization %s: %w", id, err)
	}
	if resp.StatusCode() == http.StatusNotFound {
		return nil, false, nil
	}
	if err := sdk.CheckOKResponse(resp, nil); err != nil {
		return nil, false, fmt.Errorf("reading child organization %s: %w", id, err)
	}
	if resp.JSON200 == nil {
		return nil, false, fmt.Errorf("unexpected empty response from reading child organization %s", id)
	}
	if lo.FromPtr(resp.JSON200.ParentId) != enterpriseID {
		return nil, false, fmt.Errorf(
			"organization %s is not a child of enterprise %s (parent is %q); wrong ID or the organization was moved",
			id, enterpriseID, lo.FromPtr(resp.JSON200.ParentId),
		)
	}
	return resp.JSON200, true, nil
}

func resourceEnterpriseChildOrganizationUpdate(ctx context.Context, data *schema.ResourceData, meta any) diag.Diagnostics {
	client := meta.(*ProviderConfig).api
	enterpriseID := data.Get(FieldEnterpriseChildOrgEnterpriseID).(string)
	name := data.Get(FieldEnterpriseChildOrgName).(string)

	org, found, err := getEnterpriseChildOrganization(ctx, client, enterpriseID, data.Id())
	if err != nil {
		return diag.FromErr(err)
	}
	if !found {
		return diag.FromErr(fmt.Errorf("child organization %s no longer exists; remove it from state and recreate", data.Id()))
	}

	// The edit endpoint replaces the organization, so the object read here is sent
	// back in full with only the name changed. A change made between this read and
	// the edit is overwritten; the API offers no partial update to avoid that.
	org.Name = name

	rsp, err := client.UsersAPIEditOrganization(ctx, data.Id(), *org, childOrgContextEditor(data.Id()))
	if err != nil {
		return diag.FromErr(fmt.Errorf("renaming child organization %s to %q: %w", data.Id(), name, err))
	}
	resp, err := sdk.ParseUsersAPIEditOrganizationResponse(rsp)
	if err := sdk.CheckOKResponse(resp, err); err != nil {
		return diag.FromErr(fmt.Errorf("renaming child organization %s to %q: %w", data.Id(), name, err))
	}

	return resourceEnterpriseChildOrganizationRead(ctx, data, meta)
}

func resourceEnterpriseChildOrganizationDelete(ctx context.Context, data *schema.ResourceData, meta any) diag.Diagnostics {
	client := meta.(*ProviderConfig).organizationManagementClient
	enterpriseID := data.Get(FieldEnterpriseChildOrgEnterpriseID).(string)
	name := data.Get(FieldEnterpriseChildOrgName).(string)

	resp, err := client.EnterpriseAPIDeleteChildOrganizationWithResponse(ctx, enterpriseID, data.Id())
	if err != nil {
		return diag.FromErr(fmt.Errorf("deleting child organization %q: %w", name, err))
	}
	if resp == nil {
		return diag.FromErr(fmt.Errorf("unexpected nil response deleting child organization %q", name))
	}
	status := resp.StatusCode()
	if status == http.StatusNotFound || (status >= http.StatusOK && status < http.StatusMultipleChoices) {
		return nil
	}

	msg := fmt.Sprintf("child organization %q could not be deleted (status %d): %s", name, status, strings.TrimSpace(string(resp.Body)))
	if status == http.StatusBadRequest || status == http.StatusConflict || status == http.StatusPreconditionFailed {
		msg += "; an organization that still has clusters must have them removed before it can be destroyed"
	}
	return diag.FromErr(errors.New(msg))
}

func resourceEnterpriseChildOrganizationImport(ctx context.Context, data *schema.ResourceData, _ any) ([]*schema.ResourceData, error) {
	parts := strings.Split(data.Id(), "/")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return nil, errors.New("invalid import ID: expected <enterprise_id>/<child_org_id>")
	}

	if err := data.Set(FieldEnterpriseChildOrgEnterpriseID, parts[0]); err != nil {
		return nil, fmt.Errorf("setting enterprise_id: %w", err)
	}
	data.SetId(parts[1])

	return []*schema.ResourceData{data}, nil
}

func formatChildOrgCreateTime(t *time.Time) string {
	if t == nil {
		return ""
	}
	return t.Format(time.RFC3339)
}
