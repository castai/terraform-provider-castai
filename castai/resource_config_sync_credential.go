package castai

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/hashicorp/terraform-plugin-log/tflog"
	"github.com/hashicorp/terraform-plugin-sdk/v2/diag"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/validation"
	"github.com/samber/lo"

	"github.com/castai/terraform-provider-castai/castai/sdk"
)

const (
	FieldConfigSyncCredentialClusterID         = "cluster_id"
	FieldConfigSyncCredentialOrganizationID    = "organization_id"
	FieldConfigSyncCredentialName              = "name"
	FieldConfigSyncCredentialActive            = "active"
	FieldConfigSyncCredentialExpiresAt         = "expires_at"
	FieldConfigSyncCredentialServiceAccountID  = "service_account_id"
	FieldConfigSyncCredentialRoleBindingID     = "role_binding_id"
	FieldConfigSyncCredentialKeyID             = "key_id"
	FieldConfigSyncCredentialRoleID            = "role_id"
	FieldConfigSyncCredentialToken             = "token"
	configSyncCredentialDefaultNamePrefix      = "config-sync-"
	configSyncCredentialServiceAccountDescFmt  = "castai-config-sync operator credential for cluster %s. Managed by Terraform."
	configSyncCredentialRoleBindingDescription = "Grants the Config Sync Operator role to the castai-config-sync operator service account on a single cluster. Managed by Terraform."

	// ConfigSyncOperatorRoleName is the name of the predefined role the operator's service account is bound to.
	ConfigSyncOperatorRoleName = "Config Sync Operator"
)

func resourceConfigSyncCredential() *schema.Resource {
	return &schema.Resource{
		Description: "Creates the credential the castai-config-sync operator uses to talk to the CAST AI API: a service account " +
			"bound to the predefined `Config Sync Operator` role on a single cluster, and an API key for it. " +
			"The key is returned as `token` and is only available when the resource is created; it is stored in the Terraform state. " +
			"Destroying the resource deletes the key, the role binding and the service account, which revokes the credential. " +
			"To rotate the credential, replace the resource (`terraform apply -replace=<address>`). " +
			"The operator reads the key only when it starts, so after a rotation its Secret must be updated and the operator restarted.",
		CreateContext: resourceConfigSyncCredentialCreate,
		ReadContext:   resourceConfigSyncCredentialRead,
		UpdateContext: resourceConfigSyncCredentialUpdate,
		DeleteContext: resourceConfigSyncCredentialDelete,
		Timeouts: &schema.ResourceTimeout{
			Create: schema.DefaultTimeout(3 * time.Minute),
			Read:   schema.DefaultTimeout(3 * time.Minute),
			Update: schema.DefaultTimeout(3 * time.Minute),
			Delete: schema.DefaultTimeout(3 * time.Minute),
		},
		Schema: map[string]*schema.Schema{
			FieldConfigSyncCredentialClusterID: {
				Type:             schema.TypeString,
				Required:         true,
				ForceNew:         true,
				Description:      "ID of the cluster the operator manages. The role binding is scoped to this cluster only.",
				ValidateDiagFunc: validation.ToDiagFunc(validation.IsUUID),
			},
			FieldConfigSyncCredentialOrganizationID: {
				Type:             schema.TypeString,
				Optional:         true,
				Computed:         true,
				ForceNew:         true,
				Description:      "ID of the organization. Defaults to the organization of the provider's API token.",
				ValidateDiagFunc: validation.ToDiagFunc(validation.IsUUID),
			},
			FieldConfigSyncCredentialName: {
				Type:             schema.TypeString,
				Optional:         true,
				Computed:         true,
				ForceNew:         true,
				Description:      "Name used for the service account, the role binding and the API key. Defaults to `config-sync-<cluster_id>`.",
				ValidateDiagFunc: validation.ToDiagFunc(validation.StringIsNotWhiteSpace),
			},
			FieldConfigSyncCredentialActive: {
				Type:        schema.TypeBool,
				Optional:    true,
				Default:     true,
				Description: "Whether the API key is active. Setting it to false disables the credential without deleting it. Defaults to true.",
			},
			FieldConfigSyncCredentialExpiresAt: {
				Type:             schema.TypeString,
				Optional:         true,
				Computed:         true,
				ForceNew:         true,
				Description:      "Expiration time of the API key in RFC3339 format. When not set, no expiration is sent to the API.",
				ValidateDiagFunc: validateRFC3339TimeOrEmpty,
			},
			FieldConfigSyncCredentialServiceAccountID: {
				Type:        schema.TypeString,
				Computed:    true,
				Description: "ID of the created service account.",
			},
			FieldConfigSyncCredentialRoleBindingID: {
				Type:        schema.TypeString,
				Computed:    true,
				Description: "ID of the created role binding.",
			},
			FieldConfigSyncCredentialKeyID: {
				Type:        schema.TypeString,
				Computed:    true,
				Description: "ID of the created API key.",
			},
			FieldConfigSyncCredentialRoleID: {
				Type:        schema.TypeString,
				Computed:    true,
				Description: "ID of the `Config Sync Operator` role the binding grants.",
			},
			FieldConfigSyncCredentialToken: {
				Type:        schema.TypeString,
				Computed:    true,
				Sensitive:   true,
				Description: "The API key the castai-config-sync operator authenticates with. Store it in the Secret the operator reads (`API_KEY`).",
			},
		},
	}
}

func resourceConfigSyncCredentialCreate(ctx context.Context, data *schema.ResourceData, meta interface{}) diag.Diagnostics {
	client := meta.(*ProviderConfig).api

	organizationID, err := getOrganizationID(ctx, data, meta)
	if err != nil {
		return diag.FromErr(err)
	}

	clusterID := data.Get(FieldConfigSyncCredentialClusterID).(string)
	name := data.Get(FieldConfigSyncCredentialName).(string)
	if name == "" {
		name = configSyncCredentialDefaultNamePrefix + clusterID
	}
	active := data.Get(FieldConfigSyncCredentialActive).(bool)

	var expiresAt *time.Time
	if raw := data.Get(FieldConfigSyncCredentialExpiresAt).(string); raw != "" {
		parsed, err := time.Parse(time.RFC3339, raw)
		if err != nil {
			return diag.Errorf("parsing %s: %v", FieldConfigSyncCredentialExpiresAt, err)
		}
		expiresAt = &parsed
	}

	logKeys := map[string]interface{}{
		"cluster_id":      clusterID,
		"organization_id": organizationID,
		"name":            name,
	}
	tflog.Info(ctx, "creating config sync credential", logKeys)

	// Resolve the role before creating anything, so a missing role leaves nothing behind.
	roleID, err := findConfigSyncOperatorRole(ctx, client, organizationID)
	if err != nil {
		return diag.FromErr(err)
	}

	// From here on every object is recorded in the state as soon as it exists. If a later step fails, the
	// resource is saved as tainted and the next destroy or replace removes what was created.
	description := fmt.Sprintf(configSyncCredentialServiceAccountDescFmt, clusterID)
	serviceAccountResp, err := client.ServiceAccountsAPICreateServiceAccountWithResponse(ctx, organizationID,
		sdk.CastaiServiceaccountsV1beta1CreateServiceAccountRequestServiceAccount{
			Name:        name,
			Description: &description,
		})
	if err := sdk.CheckResponseCreated(serviceAccountResp, err); err != nil {
		return diag.Errorf("creating service account: %v", err)
	}
	if serviceAccountResp.JSON201 == nil || serviceAccountResp.JSON201.Id == nil || *serviceAccountResp.JSON201.Id == "" {
		return diag.Errorf("creating service account: id is missing from the response")
	}
	serviceAccountID := *serviceAccountResp.JSON201.Id
	data.SetId(serviceAccountID)
	logKeys["service_account_id"] = serviceAccountID

	if diags := setConfigSyncCredentialFields(data, map[string]interface{}{
		FieldConfigSyncCredentialOrganizationID:   organizationID,
		FieldConfigSyncCredentialName:             name,
		FieldConfigSyncCredentialServiceAccountID: serviceAccountID,
		FieldConfigSyncCredentialRoleID:           roleID,
	}); diags != nil {
		return diags
	}

	scopes := []sdk.CastaiRbacV1beta1Scope{{Cluster: &sdk.CastaiRbacV1beta1ClusterScope{Id: clusterID}}}
	subjects := []sdk.CastaiRbacV1beta1Subject{{ServiceAccount: &sdk.CastaiRbacV1beta1ServiceAccountSubject{Id: serviceAccountID}}}
	bindingDescription := configSyncCredentialRoleBindingDescription
	bindingResp, err := client.RbacServiceAPICreateRoleBindingsWithResponse(ctx, organizationID, sdk.RbacServiceAPICreateRoleBindingsJSONRequestBody{
		{
			Definition: sdk.CastaiRbacV1beta1RoleBindingDefinition{
				RoleId:   roleID,
				Scopes:   &scopes,
				Subjects: &subjects,
			},
			Description: &bindingDescription,
			Name:        name,
		},
	})
	if err := sdk.CheckOKResponse(bindingResp, err); err != nil {
		return diag.Errorf("creating role binding: %v", err)
	}
	if bindingResp.JSON200 == nil || len(*bindingResp.JSON200) == 0 || (*bindingResp.JSON200)[0].Id == nil {
		return diag.Errorf("creating role binding: id is missing from the response")
	}
	roleBindingID := *(*bindingResp.JSON200)[0].Id
	if diags := setConfigSyncCredentialFields(data, map[string]interface{}{
		FieldConfigSyncCredentialRoleBindingID: roleBindingID,
	}); diags != nil {
		return diags
	}
	logKeys["role_binding_id"] = roleBindingID

	keyResp, err := client.ServiceAccountsAPICreateServiceAccountKeyWithResponse(ctx, organizationID, serviceAccountID,
		sdk.ServiceAccountsAPICreateServiceAccountKeyRequest{
			Key: sdk.CastaiServiceaccountsV1beta1CreateServiceAccountKeyRequestKey{
				Active:    &active,
				ExpiresAt: expiresAt,
				Name:      name,
			},
		})
	if err := sdk.CheckResponseCreated(keyResp, err); err != nil {
		return diag.Errorf("creating service account key: %v", err)
	}
	if keyResp.JSON201 == nil || keyResp.JSON201.Id == nil || *keyResp.JSON201.Id == "" {
		return diag.Errorf("creating service account key: id is missing from the response")
	}
	keyID := *keyResp.JSON201.Id
	logKeys["key_id"] = keyID
	// The key is recorded before the token is validated, so a key without a usable token is still revoked on destroy.
	if diags := setConfigSyncCredentialFields(data, map[string]interface{}{
		FieldConfigSyncCredentialKeyID: keyID,
	}); diags != nil {
		return diags
	}

	if keyResp.JSON201.Token == nil || *keyResp.JSON201.Token == "" {
		return diag.Errorf("creating service account key: token is missing from the response; the key %s was created and will be revoked when the resource is destroyed", keyID)
	}

	fields := map[string]interface{}{
		FieldConfigSyncCredentialToken:  *keyResp.JSON201.Token,
		FieldConfigSyncCredentialActive: lo.FromPtrOr(keyResp.JSON201.Active, active),
	}
	if expiresAt := configSyncCredentialExpiresAt(data, keyResp.JSON201.ExpiresAt); expiresAt != "" {
		fields[FieldConfigSyncCredentialExpiresAt] = expiresAt
	}
	if diags := setConfigSyncCredentialFields(data, fields); diags != nil {
		return diags
	}

	tflog.Info(ctx, "created config sync credential", logKeys)

	return nil
}

func resourceConfigSyncCredentialRead(ctx context.Context, data *schema.ResourceData, meta interface{}) diag.Diagnostics {
	client := meta.(*ProviderConfig).api

	if data.Id() == "" {
		return diag.Errorf("config sync credential ID is not set")
	}

	organizationID, err := getOrganizationID(ctx, data, meta)
	if err != nil {
		return diag.FromErr(err)
	}

	serviceAccountID := data.Id()
	roleBindingID := data.Get(FieldConfigSyncCredentialRoleBindingID).(string)
	keyID := data.Get(FieldConfigSyncCredentialKeyID).(string)

	logKeys := map[string]interface{}{
		"organization_id":    organizationID,
		"service_account_id": serviceAccountID,
		"role_binding_id":    roleBindingID,
		"key_id":             keyID,
	}
	tflog.Info(ctx, "reading config sync credential", logKeys)

	// The credential is only usable while all three objects exist, so a missing one is drift: the resource is
	// removed from the state and the next apply creates a new credential.
	serviceAccountResp, err := client.ServiceAccountsAPIGetServiceAccountWithResponse(ctx, organizationID, serviceAccountID)
	if err != nil {
		return diag.Errorf("getting service account: %v", err)
	}
	if serviceAccountResp.StatusCode() == http.StatusNotFound {
		tflog.Warn(ctx, "service account not found, removing the config sync credential from state", logKeys)
		data.SetId("")
		return nil
	}
	if err := sdk.CheckOKResponse(serviceAccountResp, nil); err != nil {
		return diag.Errorf("getting service account: %v", err)
	}

	if roleBindingID != "" {
		bindingResp, err := client.RbacServiceAPIGetRoleBindingWithResponse(ctx, organizationID, roleBindingID)
		if err != nil {
			return diag.Errorf("getting role binding: %v", err)
		}
		if bindingResp.StatusCode() == http.StatusNotFound {
			tflog.Warn(ctx, "role binding not found, removing the config sync credential from state", logKeys)
			data.SetId("")
			return nil
		}
		if err := sdk.CheckOKResponse(bindingResp, nil); err != nil {
			return diag.Errorf("getting role binding: %v", err)
		}
	}

	if keyID != "" {
		keyResp, err := client.ServiceAccountsAPIGetServiceAccountKeyWithResponse(ctx, organizationID, serviceAccountID, keyID)
		if err != nil {
			return diag.Errorf("getting service account key: %v", err)
		}
		if keyResp.StatusCode() == http.StatusNotFound {
			tflog.Warn(ctx, "service account key not found, removing the config sync credential from state", logKeys)
			data.SetId("")
			return nil
		}
		if err := sdk.CheckOKResponse(keyResp, nil); err != nil {
			return diag.Errorf("getting service account key: %v", err)
		}

		if keyResp.JSON200 == nil {
			return diag.Errorf("getting service account key: the response could not be read")
		}

		fields := map[string]interface{}{
			FieldConfigSyncCredentialActive: lo.FromPtr(keyResp.JSON200.Key.Active),
		}
		if expiresAt := configSyncCredentialExpiresAt(data, keyResp.JSON200.Key.ExpiresAt); expiresAt != "" {
			fields[FieldConfigSyncCredentialExpiresAt] = expiresAt
		}
		if diags := setConfigSyncCredentialFields(data, fields); diags != nil {
			return diags
		}
	}

	return nil
}

// resourceConfigSyncCredentialUpdate only handles `active`: every other argument forces a replacement.
func resourceConfigSyncCredentialUpdate(ctx context.Context, data *schema.ResourceData, meta interface{}) diag.Diagnostics {
	client := meta.(*ProviderConfig).api

	organizationID, err := getOrganizationID(ctx, data, meta)
	if err != nil {
		return diag.FromErr(err)
	}

	serviceAccountID := data.Id()
	keyID := data.Get(FieldConfigSyncCredentialKeyID).(string)
	active := data.Get(FieldConfigSyncCredentialActive).(bool)

	logKeys := map[string]interface{}{
		"organization_id":    organizationID,
		"service_account_id": serviceAccountID,
		"key_id":             keyID,
		"active":             active,
	}
	tflog.Info(ctx, "updating config sync credential key", logKeys)

	resp, err := client.ServiceAccountsAPIUpdateServiceAccountKeyWithResponse(ctx, organizationID, serviceAccountID, keyID,
		sdk.KeyIsTheServiceAccountKeyToUpdate{Active: active})
	if err := sdk.CheckOKResponse(resp, err); err != nil {
		return diag.Errorf("updating service account key: %v", err)
	}

	return nil
}

// resourceConfigSyncCredentialDelete removes the key first so the credential is revoked before anything else is
// touched. Objects that are already gone are not an error.
func resourceConfigSyncCredentialDelete(ctx context.Context, data *schema.ResourceData, meta interface{}) diag.Diagnostics {
	client := meta.(*ProviderConfig).api

	organizationID, err := getOrganizationID(ctx, data, meta)
	if err != nil {
		return diag.FromErr(err)
	}

	serviceAccountID := data.Id()
	roleBindingID := data.Get(FieldConfigSyncCredentialRoleBindingID).(string)
	keyID := data.Get(FieldConfigSyncCredentialKeyID).(string)

	logKeys := map[string]interface{}{
		"organization_id":    organizationID,
		"service_account_id": serviceAccountID,
		"role_binding_id":    roleBindingID,
		"key_id":             keyID,
	}
	tflog.Info(ctx, "deleting config sync credential", logKeys)

	if keyID != "" {
		resp, err := client.ServiceAccountsAPIDeleteServiceAccountKey(ctx, organizationID, serviceAccountID, keyID)
		if err := checkDeleteNoContentOrNotFound(resp, err); err != nil {
			return diag.Errorf("deleting service account key: %v", err)
		}
	}

	if roleBindingID != "" {
		resp, err := client.RbacServiceAPIDeleteRoleBindingWithResponse(ctx, organizationID, roleBindingID)
		if err != nil {
			return diag.Errorf("deleting role binding: %v", err)
		}
		if resp.StatusCode() != http.StatusNotFound {
			if err := sdk.CheckOKResponse(resp, nil); err != nil {
				return diag.Errorf("deleting role binding: %v", err)
			}
		}
	}

	resp, err := client.ServiceAccountsAPIDeleteServiceAccount(ctx, organizationID, serviceAccountID)
	if err := checkDeleteNoContentOrNotFound(resp, err); err != nil {
		return diag.Errorf("deleting service account: %v", err)
	}

	tflog.Info(ctx, "deleted config sync credential", logKeys)

	data.SetId("")

	return nil
}

func checkDeleteNoContentOrNotFound(resp *http.Response, err error) error {
	if resp != nil && resp.Body != nil {
		defer func() { _ = resp.Body.Close() }()
	}
	if err == nil && resp != nil && resp.StatusCode == http.StatusNotFound {
		return nil
	}

	return sdk.CheckRawResponseNoContent(resp, err)
}

// configSyncCredentialExpiresAt returns the value to store for `expires_at`. The argument forces a replacement when
// it changes, so a server that returns the configured instant in another format (offset, fractional seconds) must
// not change it: when both denote the same instant, the configured value is kept as written.
func configSyncCredentialExpiresAt(data *schema.ResourceData, serverValue *time.Time) string {
	if serverValue == nil {
		return ""
	}

	if configured, ok := data.Get(FieldConfigSyncCredentialExpiresAt).(string); ok && configured != "" {
		if parsed, err := time.Parse(time.RFC3339, configured); err == nil && parsed.Equal(*serverValue) {
			return configured
		}
	}

	return serverValue.UTC().Format(time.RFC3339)
}

// findConfigSyncOperatorRole resolves the predefined role by its exact name, so the ID is never hardcoded.
func findConfigSyncOperatorRole(ctx context.Context, client sdk.ClientWithResponsesInterface, organizationID string) (string, error) {
	roles, err := listRoles(ctx, client, organizationID, ConfigSyncOperatorRoleName, roleTypeAll)
	if err != nil {
		return "", err
	}

	switch len(roles) {
	case 0:
		return "", fmt.Errorf("role %q not found in organization %s; it may not be available in this CAST AI environment", ConfigSyncOperatorRoleName, organizationID)
	case 1:
		roleID := lo.FromPtr(roles[0].Id)
		if roleID == "" {
			return "", fmt.Errorf("role %q has no ID in the API response", ConfigSyncOperatorRoleName)
		}
		return roleID, nil
	default:
		return "", fmt.Errorf("expected a single role named %q in organization %s, got %d", ConfigSyncOperatorRoleName, organizationID, len(roles))
	}
}

func setConfigSyncCredentialFields(data *schema.ResourceData, fields map[string]interface{}) diag.Diagnostics {
	for field, value := range fields {
		if err := data.Set(field, value); err != nil {
			return diag.Errorf("setting field %s: %v", field, err)
		}
	}

	return nil
}
