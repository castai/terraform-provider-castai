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
			"The operator reads the key only when it starts, so after a rotation its Secret must be updated and the operator restarted. " +
			"Security: the credential lets the operator manage node configuration (which runs root bootstrap scripts and " +
			"selects cloud IAM roles) on the cluster, and the predefined role includes some endpoints the operator does not call. " +
			"The token is held in the Terraform state and, in the example, in a Kubernetes Secret; protect the state backend " +
			"and restrict who can read both. The token is also present in provider HTTP debug logs (TF_LOG=DEBUG) " +
			"like every other credential this provider creates, so do not publish those logs.",
		CreateContext: resourceConfigSyncCredentialCreate,
		ReadContext:   resourceConfigSyncCredentialRead,
		UpdateContext: resourceConfigSyncCredentialUpdate,
		DeleteContext: resourceConfigSyncCredentialDelete,
		CustomizeDiff: resourceConfigSyncCredentialCustomizeDiff,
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
				Description:      "Expiration time of the API key in RFC3339 format. Defaults to 365 days after creation, because the API requires a key to expire at most 366 days ahead. Rotate the credential before then.",
				ValidateDiagFunc: validateRFC3339TimeOrEmpty,
				DiffSuppressFunc: configSyncCredentialSuppressEquivalentExpiry,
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
		// Apply-time values (e.g. timeadd expressions) are unknown at plan time, so validate them again here
		// before creating anything, not only in CustomizeDiff.
		if err := validateConfigSyncCredentialExpiry(parsed, time.Now()); err != nil {
			return diag.FromErr(err)
		}
		expiresAt = &parsed
	} else {
		// The API requires a key to expire, at most 366 days ahead. A computed default keeps the one-block
		// form working without asking the user to supply and then rotate a hand-written date.
		defaultExpiry := time.Now().UTC().Add(365 * 24 * time.Hour).Truncate(time.Second)
		expiresAt = &defaultExpiry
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
	if bindingResp.JSON200 == nil || len(*bindingResp.JSON200) == 0 || (*bindingResp.JSON200)[0].Id == nil || *(*bindingResp.JSON200)[0].Id == "" {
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
	if err != nil {
		return diag.Errorf("creating service account key: %v", err)
	}
	// This response body contains the newly minted token. sdk.CheckResponseCreated formats the raw body into its
	// error, so including that error would leak the credential into Terraform output and CI logs.
	if keyResp.StatusCode() != http.StatusCreated {
		return diag.Errorf("creating service account key: unexpected HTTP status %d", keyResp.StatusCode())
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
		FieldConfigSyncCredentialToken:     *keyResp.JSON201.Token,
		FieldConfigSyncCredentialActive:    lo.FromPtrOr(keyResp.JSON201.Active, active),
		FieldConfigSyncCredentialExpiresAt: configSyncCredentialExpiresAt(data, keyResp.JSON201.ExpiresAt, expiresAt),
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

	// The credential is only usable while all three objects exist, so a missing one is drift. Surfacing a
	// diagnostic is deliberate: Read runs during refresh as well as apply, and must not delete anything.
	serviceAccountResp, err := client.ServiceAccountsAPIGetServiceAccountWithResponse(ctx, organizationID, serviceAccountID)
	if err != nil {
		return diag.Errorf("getting service account: %v", err)
	}
	if serviceAccountResp.StatusCode() == http.StatusNotFound {
		return configSyncCredentialMissingComponentDiag("service account", roleBindingID, serviceAccountID, keyID)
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
			return configSyncCredentialMissingComponentDiag("role binding", roleBindingID, serviceAccountID, keyID)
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
			return configSyncCredentialMissingComponentDiag("service account key", roleBindingID, serviceAccountID, keyID)
		}
		if err := sdk.CheckOKResponse(keyResp, nil); err != nil {
			return diag.Errorf("getting service account key: %v", err)
		}

		if keyResp.JSON200 == nil {
			return diag.Errorf("getting service account key: the response could not be read")
		}

		// The API's default for an unspecified active flag is true; omitting it cannot turn the key off.
		fields := map[string]interface{}{
			FieldConfigSyncCredentialActive: lo.FromPtrOr(keyResp.JSON200.Key.Active, true),
		}
		expiresAt := configSyncCredentialExpiresAt(data, keyResp.JSON200.Key.ExpiresAt, nil)
		if expiresAt != "" {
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

	// Revoke every key on the service account, not only the one recorded in state. The shared HTTP client
	// retries non-idempotent POSTs, so a key may exist that this resource never recorded.
	keyIDs, err := listConfigSyncCredentialKeyIDs(ctx, client, organizationID, serviceAccountID)
	if err != nil {
		return diag.FromErr(err)
	}
	if keyIDs != nil && keyID != "" && !lo.Contains(keyIDs, keyID) {
		// A partially created or drifted state may name a key that no longer exists: still attempt it, since the
		// idempotent delete treats a 404 as success. keyIDs == nil means the service account is already gone,
		// in which case there is no key to revoke.
		keyIDs = append(keyIDs, keyID)
	}
	for _, id := range keyIDs {
		resp, err := client.ServiceAccountsAPIDeleteServiceAccountKey(ctx, organizationID, serviceAccountID, id)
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
	if err == nil && resp != nil && (resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusOK) {
		return nil
	}

	return sdk.CheckRawResponseNoContent(resp, err)
}

// configSyncCredentialExpiresAt returns the value to store for `expires_at`. The argument forces a replacement when
// it changes, so a server that returns the configured instant in another format (offset, fractional seconds) must
// configSyncCredentialMissingComponentDiag surfaces partial drift. Read is called for refresh as well as for
// each apply's ReadResource, so it must never revoke or delete infrastructure. Silently forgetting the aggregate
// would leave a cluster-scoped binding and service account alive with no Terraform record, and silently deleting
// the survivors would revoke a credential another user or operator may still rely on. Failing loudly keeps the
// state and forces the user to choose an explicit remediation.
func configSyncCredentialMissingComponentDiag(component, roleBindingID, serviceAccountID, keyID string) diag.Diagnostics {
	return diag.Diagnostics{{
		Severity: diag.Error,
		Summary:  fmt.Sprintf("config sync credential is incomplete: %s no longer exists", component),
		Detail: "Terraform cannot repair this safely during a refresh. Revoke and re-create it deliberately, for example with " +
			"`terraform apply -replace=castai_config_sync_credential.this`, or remove it from state and clean up the cluster objects manually.\n\n" +
			fmt.Sprintf("Tracked IDs: service_account=%s, role_binding=%s, key=%s", serviceAccountID, roleBindingID, keyID),
	}}
}

// listConfigSyncCredentialKeyIDs returns every key belonging to a service account, across all pages.
func listConfigSyncCredentialKeyIDs(ctx context.Context, client sdk.ClientWithResponsesInterface, organizationID, serviceAccountID string) ([]string, error) {
	if serviceAccountID == "" {
		return nil, nil
	}

	ids := make([]string, 0)
	var cursor *string
	for page := 0; page < rolesListMaxPages; page++ {
		resp, err := client.ServiceAccountsAPIListServiceAccountKeysWithResponse(ctx, organizationID, serviceAccountID,
			&sdk.ServiceAccountsAPIListServiceAccountKeysParams{PageCursor: cursor})
		if err != nil {
			return nil, fmt.Errorf("listing service account keys: %v", err)
		}
		if resp.StatusCode() == http.StatusNotFound {
			// A deleted service account has nothing left to revoke; binding/SA deletion below tolerates 404.
			return nil, nil
		}
		if err := sdk.CheckOKResponse(resp, nil); err != nil {
			return nil, fmt.Errorf("listing service account keys: %v", err)
		}
		if resp.JSON200 == nil {
			return nil, fmt.Errorf("listing service account keys: the response could not be read")
		}

		for _, key := range lo.FromPtr(resp.JSON200.Keys) {
			if lo.FromPtr(key.Id) != "" {
				ids = append(ids, lo.FromPtr(key.Id))
			}
		}

		next := ""
		if resp.JSON200.NextPage.Cursor != nil {
			next = *resp.JSON200.NextPage.Cursor
		}
		if next == "" {
			return ids, nil
		}
		cursor = &next
	}

	return nil, fmt.Errorf("listing service account keys: exceeded the maximum number of pages")
}

// configSyncCredentialSuppressEquivalentExpiry compares expires_at as an instant, not as a string. The API normalises
// what it stores (offset, fractional seconds), and expires_at is ForceNew: without this suppression a cosmetic
// difference plans a replacement of a live credential.
// resourceConfigSyncCredentialCustomizeDiff validates expires_at at plan time when set. The CAST AI API
// requires a key to expire at a time in the future, at most 366 days ahead; failing at plan time prevents a
// half-created credential (SA + binding) when the key step would be refused.
func resourceConfigSyncCredentialCustomizeDiff(_ context.Context, d *schema.ResourceDiff, _ interface{}) error {
	// Values resolved at apply time (e.g. from time_rotating) are unknown during planning: skip.
	// Validate the CONFIGURED value, not the merged new/state value: a computed expires_at from state can be in
	// the past simply because it has elapsed, and omitted config must keep using the computed value.
	var expiry string
	rawConfig := d.GetRawConfig()
	if rawConfig.IsNull() || !rawConfig.IsKnown() || !rawConfig.Type().IsObjectType() || !rawConfig.Type().HasAttribute(FieldConfigSyncCredentialExpiresAt) {
		// The legacy direct Resource.Diff harness doesn't supply raw config. On a fresh create it's safe to use
		// the merged value as a fallback; on an existing resource we cannot know whether the user configured it,
		// so skip to avoid treating a past computed expiry as a user-supplied one.
		if d.Id() == "" {
			expiry, _ = d.Get(FieldConfigSyncCredentialExpiresAt).(string)
		}
	} else {
		value := rawConfig.GetAttr(FieldConfigSyncCredentialExpiresAt)
		if value.IsKnown() && !value.IsNull() {
			expiry = value.AsString()
		}
	}

	if expiry == "" {
		return nil
	}

	expiresAt, err := time.Parse(time.RFC3339, expiry)
	if err != nil {
		return fmt.Errorf("parsing %s: %v", FieldConfigSyncCredentialExpiresAt, err)
	}

	return validateConfigSyncCredentialExpiry(expiresAt, time.Now())
}

func validateConfigSyncCredentialExpiry(expiresAt, now time.Time) error {
	if !expiresAt.After(now) {
		return fmt.Errorf("%s must be in the future, got %s", FieldConfigSyncCredentialExpiresAt, expiresAt.Format(time.RFC3339))
	}
	if expiresAt.After(now.Add(366 * 24 * time.Hour)) {
		return fmt.Errorf("%s must be at most 366 days ahead, got %s", FieldConfigSyncCredentialExpiresAt, expiresAt.Format(time.RFC3339))
	}
	return nil
}

func configSyncCredentialSuppressEquivalentExpiry(k, oldValue, newValue string, d *schema.ResourceData) bool {
	if oldValue == "" || newValue == "" {
		return oldValue == newValue
	}

	oldTime, oldErr := time.Parse(time.RFC3339, oldValue)
	newTime, newErr := time.Parse(time.RFC3339, newValue)
	if oldErr != nil || newErr != nil {
		return oldValue == newValue
	}

	// Whole seconds: the server may drop sub-second precision that the configuration carried.
	return oldTime.Truncate(time.Second).Equal(newTime.Truncate(time.Second))
}

func configSyncCredentialExpiresAt(data *schema.ResourceData, serverValue *time.Time, created *time.Time) string {
	if serverValue == nil {
		// If the response omits the expiry, keep the value we just sent (which may be the computed default) so
		// the ForceNew attribute stays as it was created instead of becoming unknown.
		if created != nil {
			return created.UTC().Format(time.RFC3339)
		}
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
	roles, err := listRoles(ctx, client, organizationID, ConfigSyncOperatorRoleName, roleTypeDefault)
	if err != nil {
		return "", err
	}

	// Bind only the predefined (built-in) role. listRoles matches by exact name across all role types, so an
	// org-scoped custom role named "Config Sync Operator" must not be bound by accident.
	predefined := make([]sdk.CastaiRbacV1beta1Role, 0, len(roles))
	for _, role := range roles {
		if lo.FromPtrOr(role.Default, false) {
			predefined = append(predefined, role)
		}
	}

	switch len(predefined) {
	case 0:
		if len(roles) > 0 {
			return "", fmt.Errorf("a role named %q exists in organization %s but it is not a predefined role; refusing to bind an org-scoped custom role", ConfigSyncOperatorRoleName, organizationID)
		}
		return "", fmt.Errorf("role %q not found in organization %s; it may not be available in this CAST AI environment", ConfigSyncOperatorRoleName, organizationID)
	case 1:
		roleID := lo.FromPtr(predefined[0].Id)
		if roleID == "" {
			return "", fmt.Errorf("role %q has no ID in the API response", ConfigSyncOperatorRoleName)
		}
		return roleID, nil
	default:
		return "", fmt.Errorf("expected a single predefined role named %q in organization %s, got %d", ConfigSyncOperatorRoleName, organizationID, len(roles))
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
