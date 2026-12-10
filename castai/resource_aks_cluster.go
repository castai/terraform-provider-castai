package castai

import (
	"context"
	"encoding/base64"
	"encoding/pem"
	"fmt"
	"log"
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
	FieldAKSClusterName              = "name"
	FieldAKSClusterRegion            = "region"
	FieldAKSClusterSubscriptionID    = "subscription_id"
	FieldAKSClusterNodeResourceGroup = "node_resource_group"
	FieldAKSClusterClientID          = "client_id"
	FieldAKSClusterClientSecret      = "client_secret"
	FieldAKSClusterFederationID      = "federation_id"
	FieldAKSClusterTenantID          = "tenant_id"
	FieldAKSHttpProxyConfig          = "http_proxy_config"
	FieldAKSHttpProxyDestination     = "http_proxy"
	FieldAKSHttpsProxyDestination    = "https_proxy"
	FieldAKSNoProxyDestinations      = "no_proxy"
	FieldAKSCaCertConfig             = "ca_cert_config"
	FieldAKSCaCerts                  = "ca_certs"
)

func resourceAKSCluster() *schema.Resource {
	return &schema.Resource{
		ReadContext:   resourceCastaiAKSClusterRead,
		CreateContext: resourceCastaiAKSClusterCreate,
		UpdateContext: resourceCastaiAKSClusterUpdate,
		DeleteContext: resourceCastaiClusterDelete,
		CustomizeDiff: resourceCastaiAKSClusterDiff,
		Description:   "AKS cluster resource allows connecting an existing AKS cluster to CAST AI.",

		Timeouts: &schema.ResourceTimeout{
			Create: schema.DefaultTimeout(5 * time.Minute),
			Update: schema.DefaultTimeout(1 * time.Minute),
			Delete: schema.DefaultTimeout(15 * time.Minute),
		},

		Schema: map[string]*schema.Schema{
			FieldAKSClusterName: {
				Type:             schema.TypeString,
				Required:         true,
				ForceNew:         true,
				ValidateDiagFunc: validation.ToDiagFunc(validation.StringIsNotWhiteSpace),
				Description:      "AKS cluster name.",
			},
			FieldAKSClusterRegion: {
				Type:             schema.TypeString,
				Required:         true,
				ForceNew:         true,
				ValidateDiagFunc: validation.ToDiagFunc(validation.StringIsNotWhiteSpace),
				Description:      "AKS cluster region.",
			},
			FieldAKSClusterSubscriptionID: {
				Type:             schema.TypeString,
				Required:         true,
				ValidateDiagFunc: validation.ToDiagFunc(validation.StringIsNotWhiteSpace),
				Description:      "ID of the Azure subscription. Changing it on a cluster without credentials, or together with adding credentials, forces replacement.",
			},
			FieldAKSClusterNodeResourceGroup: {
				Type:             schema.TypeString,
				Required:         true,
				ValidateDiagFunc: validation.ToDiagFunc(validation.StringIsNotWhiteSpace),
				Description:      "Azure resource group in which nodes are and will be created. Changing it (other than its letter case) on a cluster without credentials, or together with adding credentials, forces replacement.",
			},
			FieldAKSClusterTenantID: {
				Type:             schema.TypeString,
				Optional:         true,
				RequiredWith:     []string{FieldAKSClusterClientID},
				ValidateDiagFunc: validation.ToDiagFunc(validation.StringIsNotWhiteSpace),
				Description:      "Azure AD tenant ID from the used subscription. Omit together with all other credentials (including a variable resolving to null) to connect the cluster without credentials (e.g. for KENT); credentials can't be removed later without re-creating the resource.",
			},
			FieldAKSClusterClientID: {
				Type:             schema.TypeString,
				Optional:         true,
				RequiredWith:     []string{FieldAKSClusterTenantID},
				ValidateDiagFunc: validation.ToDiagFunc(validation.StringIsNotWhiteSpace),
				Description:      "Azure AD application ID that is created and used by CAST AI. Omit together with all other credentials (including a variable resolving to null) to connect the cluster without credentials (e.g. for KENT); credentials can't be removed later without re-creating the resource.",
			},
			FieldAKSClusterClientSecret: {
				Type:             schema.TypeString,
				Optional:         true,
				Sensitive:        true,
				ValidateDiagFunc: validation.ToDiagFunc(validation.StringIsNotWhiteSpace),
				Description:      "Azure AD application password that will be used by CAST AI.",
				RequiredWith:     []string{FieldAKSClusterClientID},
				ConflictsWith:    []string{FieldAKSClusterFederationID},
			},
			FieldAKSClusterFederationID: {
				Type:             schema.TypeString,
				Optional:         true,
				ValidateDiagFunc: validation.ToDiagFunc(validation.StringIsNotWhiteSpace),
				Description:      "Azure federation used by CAST AI for secretless auth via impersonation.",
				RequiredWith:     []string{FieldAKSClusterClientID},
				ConflictsWith:    []string{FieldAKSClusterClientSecret},
			},
			FieldClusterToken: {
				Type:        schema.TypeString,
				Computed:    true,
				Sensitive:   true,
				Description: "CAST AI cluster token.",
			},
			FieldDeleteNodesOnDisconnect: {
				Type:        schema.TypeBool,
				Optional:    true,
				Description: "Should CAST AI remove nodes managed by CAST.AI on disconnect.",
			},
			FieldClusterCredentialsId: {
				Type:        schema.TypeString,
				Computed:    true,
				Description: "CAST AI internal credentials ID",
			},
			FieldAKSHttpProxyConfig: {
				Type:        schema.TypeList,
				Optional:    true,
				MaxItems:    1,
				Description: "HTTP proxy configuration for CAST AI nodes and node components.",
				Elem: &schema.Resource{
					Schema: map[string]*schema.Schema{
						FieldAKSHttpProxyDestination: {
							Type:             schema.TypeString,
							Optional:         true,
							Description:      "Address to use for proxying HTTP requests.",
							ValidateDiagFunc: validation.ToDiagFunc(validation.StringIsNotWhiteSpace),
						},
						FieldAKSHttpsProxyDestination: {
							Type:             schema.TypeString,
							Optional:         true,
							Description:      "Address to use for proxying HTTPS/TLS requests.",
							ValidateDiagFunc: validation.ToDiagFunc(validation.StringIsNotWhiteSpace),
						},
						FieldAKSNoProxyDestinations: {
							Type:        schema.TypeList,
							Optional:    true,
							Description: "List of destinations that should not go through proxy.",
							Elem: &schema.Schema{
								Type:             schema.TypeString,
								ValidateDiagFunc: validation.ToDiagFunc(validation.StringIsNotWhiteSpace),
							},
						},
					},
				},
			},
			FieldAKSCaCertConfig: {
				Type:        schema.TypeList,
				Optional:    true,
				MaxItems:    1,
				Description: "CA certificates to add to the node's trust store.",
				Elem: &schema.Resource{
					Schema: map[string]*schema.Schema{
						FieldAKSCaCerts: {
							Type:        schema.TypeList,
							Optional:    true,
							Description: "List of base64-encoded CA certificates.",
							Elem: &schema.Schema{
								Type:      schema.TypeString,
								Sensitive: true,
							},
						},
					},
				},
			},
			FieldClusterOrganizationId: {
				Type:        schema.TypeString,
				Computed:    true,
				Description: "CAST AI organization ID",
			},
			FieldClusterKent: clusterKentSchema(),
		},
	}
}

func resourceCastaiAKSClusterRead(ctx context.Context, data *schema.ResourceData, meta interface{}) diag.Diagnostics {
	client := meta.(*ProviderConfig).api

	if data.Id() == "" {
		log.Printf("[INFO] id is null not fetching anything.")
		return nil
	}

	log.Printf("[INFO] Getting cluster information.")

	resp, err := fetchClusterData(ctx, client, data.Id())
	if err != nil {
		return diag.FromErr(err)
	}

	if resp == nil {
		data.SetId("")
		return nil
	}

	// Clusters without credentials (e.g. KENT) have nothing to re-apply, so drift detection only applies when credentials are configured.
	credentialed := hasAKSCredentials(data)
	credentialsID := lo.FromPtr(resp.JSON200.CredentialsId)
	if credentialed && credentialsID != data.Get(FieldClusterCredentialsId) {
		log.Printf("[WARN] Drift in credentials from state (%q) and in API (%q), resetting client ID to force re-applying credentials from configuration",
			data.Get(FieldClusterCredentialsId), credentialsID)
		if err := data.Set(FieldAKSClusterClientID, "credentials-drift-detected-force-apply"); err != nil {
			return diag.FromErr(fmt.Errorf("setting client ID: %w", err))
		}
	}

	if err := data.Set(FieldClusterCredentialsId, credentialsID); err != nil {
		return diag.FromErr(fmt.Errorf("setting credentials: %w", err))
	}
	if err := data.Set(FieldClusterOrganizationId, toString(resp.JSON200.OrganizationId)); err != nil {
		return diag.FromErr(fmt.Errorf("setting organization id: %w", err))
	}
	if err := data.Set(FieldClusterKent, flattenClusterKent(resp.JSON200)); err != nil {
		return diag.FromErr(fmt.Errorf("setting kent: %w", err))
	}

	if aks := resp.JSON200.Aks; aks != nil {
		if err := data.Set(FieldAKSClusterRegion, toString(aks.Region)); err != nil {
			return diag.FromErr(fmt.Errorf("setting region: %w", err))
		}

		// Without credentials these can't be changed, so state follows config instead of the settings the API holds.
		if credentialed {
			if err := setAKSProxyAndCACerts(data, aks); err != nil {
				return diag.FromErr(err)
			}
		}
	}

	return nil
}

func setAKSProxyAndCACerts(data *schema.ResourceData, aks *sdk.ExternalclusterV1AKSClusterParams) error {
	var proxyConfig []any
	if aks.HttpProxyConfig != nil {
		proxyConfig = []any{
			map[string]any{
				FieldAKSHttpProxyDestination:  lo.FromPtr(aks.HttpProxyConfig.HttpProxy),
				FieldAKSHttpsProxyDestination: lo.FromPtr(aks.HttpProxyConfig.HttpsProxy),
				FieldAKSNoProxyDestinations:   lo.FromPtr(aks.HttpProxyConfig.NoProxy),
			},
		}
	}
	if err := data.Set(FieldAKSHttpProxyConfig, proxyConfig); err != nil {
		return fmt.Errorf("setting http proxy config: %w", err)
	}

	if aks.CaCertConfig != nil && aks.CaCertConfig.CaCerts != nil && len(*aks.CaCertConfig.CaCerts) > 0 {
		caCertConfig := []any{
			map[string]any{
				FieldAKSCaCerts: lo.FromPtr(aks.CaCertConfig.CaCerts),
			},
		}
		if err := data.Set(FieldAKSCaCertConfig, caCertConfig); err != nil {
			return fmt.Errorf("setting ca cert config: %w", err)
		}
	}
	return nil
}

func resourceCastaiAKSClusterDiff(_ context.Context, d *schema.ResourceDiff, _ interface{}) error {
	if err := validateAKSCredentialsDiff(d); err != nil {
		return err
	}
	// A replacement is already planned for name or region changes, so nothing below applies.
	if d.Id() == "" || d.HasChange(FieldAKSClusterName) || d.HasChange(FieldAKSClusterRegion) {
		return nil
	}
	return validateAKSCredentiallessChanges(d)
}

func validateAKSCredentialsDiff(d *schema.ResourceDiff) error {
	for _, k := range []string{FieldAKSClusterClientID, FieldAKSClusterClientSecret, FieldAKSClusterFederationID} {
		if !d.NewValueKnown(k) {
			return nil
		}
	}
	if d.Get(FieldAKSClusterClientID).(string) == "" {
		return nil
	}
	if d.Get(FieldAKSClusterClientSecret).(string) == "" && d.Get(FieldAKSClusterFederationID).(string) == "" {
		return fmt.Errorf("one of `%s,%s` must be specified when `%s` is set", FieldAKSClusterClientSecret, FieldAKSClusterFederationID, FieldAKSClusterClientID)
	}
	return nil
}

// validateAKSCredentiallessChanges rejects at plan time what the API can't do, so a failed apply never saves planned values to state.
func validateAKSCredentiallessChanges(d *schema.ResourceDiff) error {
	if !d.NewValueKnown(FieldAKSClusterClientID) {
		return nil
	}
	// Adding credentials updates the existing registration, which can't change its natural key either.
	oldClientID, newClientID := d.GetChange(FieldAKSClusterClientID)
	if oldClientID.(string) != "" && newClientID.(string) != "" {
		return nil
	}
	// Both are part of the backend's natural key, so re-registering is the correct way to apply a change.
	known := true
	replacing := false
	for _, k := range []string{FieldAKSClusterSubscriptionID, FieldAKSClusterNodeResourceGroup} {
		if !d.NewValueKnown(k) {
			known = false
		} else if d.HasChange(k) {
			// The backend matches the node resource group case-insensitively.
			if oldVal, newVal := d.GetChange(k); k == FieldAKSClusterNodeResourceGroup && strings.EqualFold(oldVal.(string), newVal.(string)) {
				continue
			}
			if err := d.ForceNew(k); err != nil {
				return err
			}
			replacing = true
		}
	}
	if replacing || newClientID.(string) != "" {
		return nil
	}

	if oldClientID.(string) != "" {
		// Terraform plans -replace with the prior state first, so only a taint (null prior state) gets past this check.
		return fmt.Errorf("`%s` can't be removed from an existing cluster because CAST AI can't clear credentials; "+
			"to connect the cluster without credentials, mark the resource tainted with `terraform taint` (`-replace` is rejected by this check) and apply again", FieldAKSClusterClientID)
	}

	if !known {
		return nil
	}

	keys := []string{
		FieldAKSHttpProxyConfig,
		FieldAKSHttpProxyConfig + ".0." + FieldAKSHttpProxyDestination,
		FieldAKSHttpProxyConfig + ".0." + FieldAKSHttpsProxyDestination,
		FieldAKSHttpProxyConfig + ".0." + FieldAKSNoProxyDestinations,
		FieldAKSCaCertConfig,
		FieldAKSCaCertConfig + ".0." + FieldAKSCaCerts,
	}
	for _, k := range keys {
		if !d.NewValueKnown(k) {
			return nil
		}
	}
	if d.HasChanges(FieldAKSHttpProxyConfig, FieldAKSCaCertConfig) {
		return fmt.Errorf("`%s` and `%s` can't be changed on a cluster registered without credentials because CAST AI rejects updates for it; "+
			"revert the change, since these settings are fixed at registration for clusters without credentials, or configure credentials (clusters with credentials are not eligible for KENT)",
			FieldAKSHttpProxyConfig, FieldAKSCaCertConfig)
	}
	return nil
}

func resourceCastaiAKSClusterCreate(ctx context.Context, data *schema.ResourceData, meta interface{}) diag.Diagnostics {
	client := meta.(*ProviderConfig).api

	req := sdk.ExternalClusterAPIRegisterClusterJSONRequestBody{
		Name: data.Get(FieldAKSClusterName).(string),
	}

	caCertConfig, err := toAKSCACertConfig(data)
	if err != nil {
		return diag.FromErr(err)
	}

	req.Aks = &sdk.ExternalclusterV1AKSClusterParams{
		Region:            toPtr(data.Get(FieldAKSClusterRegion).(string)),
		SubscriptionId:    toPtr(data.Get(FieldAKSClusterSubscriptionID).(string)),
		NodeResourceGroup: toPtr(data.Get(FieldAKSClusterNodeResourceGroup).(string)),
		HttpProxyConfig:   toAKSHttpProxyConfig(data),
		CaCertConfig:      caCertConfig,
	}

	log.Printf("[INFO] Registering new external AKS cluster: %#v", req)

	resp, err := client.ExternalClusterAPIRegisterClusterWithResponse(ctx, req)
	if checkErr := sdk.CheckOKResponse(resp, err); checkErr != nil {
		return diag.FromErr(checkErr)
	}

	clusterID := *resp.JSON200.Id
	tkn, err := createClusterToken(ctx, client, clusterID)
	if err != nil {
		return diag.FromErr(err)
	}
	if err := data.Set(FieldClusterToken, tkn); err != nil {
		return diag.FromErr(fmt.Errorf("setting cluster token: %w", err))
	}
	data.SetId(clusterID)

	// Without credentials the cluster stays connected-only (e.g. KENT), and UpdateCluster would be rejected.
	if hasAKSCredentials(data) {
		if err := updateAKSClusterSettings(ctx, data, client); err != nil {
			return diag.FromErr(err)
		}
	}
	log.Printf("[INFO] Cluster with id %q has been registered, don't forget to install castai-agent helm chart", data.Id())

	var diags diag.Diagnostics
	if !hasAKSCredentials(data) {
		diags = registeredClusterWarnings(resp.JSON200, req.Aks)
	}
	return append(diags, resourceCastaiAKSClusterRead(ctx, data, meta)...)
}

// registeredClusterWarnings reports settings of an already registered cluster that a credentialless create can't change.
func registeredClusterWarnings(registered *sdk.ExternalclusterV1Cluster, requested *sdk.ExternalclusterV1AKSClusterParams) diag.Diagnostics {
	var diags diag.Diagnostics
	if lo.FromPtr(registered.CredentialsId) != "" {
		diags = append(diags, diag.Diagnostic{
			Severity: diag.Warning,
			Summary:  "Cluster already has cloud credentials in CAST AI",
			Detail: "The cluster was registered before with credentials, so it is not eligible for KENT (`kent.eligibility` will be NOT_SUPPORTED). " +
				"Credentials can't be removed from a cluster except by re-creating the resource.",
		})
	}

	var gotProxy *sdk.ExternalclusterV1HttpProxyConfig
	var gotCACerts []string
	if registered.Aks != nil {
		gotProxy = registered.Aks.HttpProxyConfig
		gotCACerts = lo.FromPtr(lo.FromPtr(registered.Aks.CaCertConfig).CaCerts)
	}
	wantCACerts := lo.FromPtr(lo.FromPtr(requested.CaCertConfig).CaCerts)
	if !aksProxyConfigEqual(requested.HttpProxyConfig, gotProxy) || !sortedEqual(wantCACerts, gotCACerts) {
		diags = append(diags, diag.Diagnostic{
			Severity: diag.Warning,
			Summary:  "Cluster was already registered in CAST AI with different proxy or CA settings",
			Detail: "The cluster kept its existing `http_proxy_config` and `ca_cert_config`, which differ from the configuration. " +
				"These settings can't be changed without credentials.",
		})
	}
	return diags
}

func aksProxyConfigEqual(a, b *sdk.ExternalclusterV1HttpProxyConfig) bool {
	a, b = lo.ToPtr(lo.FromPtr(a)), lo.ToPtr(lo.FromPtr(b))
	return lo.FromPtr(a.HttpProxy) == lo.FromPtr(b.HttpProxy) &&
		lo.FromPtr(a.HttpsProxy) == lo.FromPtr(b.HttpsProxy) &&
		sortedEqual(lo.FromPtr(a.NoProxy), lo.FromPtr(b.NoProxy))
}

// sortedEqual compares lists whose order carries no meaning.
func sortedEqual(a, b []string) bool {
	return slices.Equal(slices.Sorted(slices.Values(a)), slices.Sorted(slices.Values(b)))
}

func resourceCastaiAKSClusterUpdate(ctx context.Context, data *schema.ResourceData, meta interface{}) diag.Diagnostics {
	client := meta.(*ProviderConfig).api

	if err := updateAKSClusterSettings(ctx, data, client); err != nil {
		return diag.FromErr(err)
	}

	return resourceCastaiAKSClusterRead(ctx, data, meta)
}

func updateAKSClusterSettings(ctx context.Context, data *schema.ResourceData, client sdk.ClientWithResponsesInterface) error {
	// The API rejects updates for clusters without credentials and has no way to remove credentials once set.
	if !hasAKSCredentials(data) {
		// Partial keeps the SDK from saving the planned values to state when the update is refused.
		if oldClientID, _ := data.GetChange(FieldAKSClusterClientID); oldClientID.(string) != "" {
			data.Partial(true)
			return fmt.Errorf("credentials can't be removed from a cluster once set, taint and re-create the resource (`terraform taint`) to connect it without credentials")
		}
		oldRG, newRG := data.GetChange(FieldAKSClusterNodeResourceGroup)
		rgChanged := !strings.EqualFold(oldRG.(string), newRG.(string))
		if rgChanged || data.HasChanges(FieldAKSClusterSubscriptionID, FieldAKSHttpProxyConfig, FieldAKSCaCertConfig) {
			data.Partial(true)
			return fmt.Errorf("`%s`, `%s`, `%s` and `%s` can't be changed on a cluster without credentials because CAST AI rejects updates for it",
				FieldAKSClusterSubscriptionID, FieldAKSClusterNodeResourceGroup, FieldAKSHttpProxyConfig, FieldAKSCaCertConfig)
		}
		return nil
	}

	if !data.HasChanges(
		FieldAKSClusterClientID,
		FieldAKSClusterClientSecret,
		FieldAKSClusterFederationID,
		FieldAKSClusterSubscriptionID,
		FieldAKSClusterTenantID,
		FieldAKSHttpProxyConfig,
		FieldAKSHttpProxyDestination,
		FieldAKSHttpsProxyDestination,
		FieldAKSNoProxyDestinations,
		FieldAKSCaCertConfig,
		FieldAKSCaCerts,
		FieldClusterCredentialsId,
	) {
		log.Printf("[INFO] Nothing to update in cluster setttings.")
		return nil
	}

	log.Printf("[INFO] Updating cluster settings.")

	req := sdk.ExternalClusterAPIUpdateClusterJSONRequestBody{}

	clientID := data.Get(FieldAKSClusterClientID).(string)
	tenantID := data.Get(FieldAKSClusterTenantID).(string)
	clientSecret := data.Get(FieldAKSClusterClientSecret).(string)
	federationId := data.Get(FieldAKSClusterFederationID).(string)
	subscriptionID := data.Get(FieldAKSClusterSubscriptionID).(string)

	credentials, err := sdk.ToCloudCredentialsAzure(clientID, clientSecret, federationId, tenantID, subscriptionID)
	if err != nil {
		return err
	}

	caCertConfig, err := toAKSCACertConfig(data)
	if err != nil {
		return err
	}
	if len(data.Get(FieldAKSCaCertConfig).([]any)) == 0 {
		// Block removed, so send an empty config to clear existing CA certs.
		caCertConfig = &sdk.ExternalclusterV1CACertConfig{}
	}

	req.Credentials = &credentials
	req.Aks = &sdk.ExternalclusterV1UpdateAKSClusterParams{
		HttpProxyConfig: toAKSHttpProxyConfig(data),
		CaCertConfig:    caCertConfig,
	}

	return resourceCastaiClusterUpdate(ctx, client, data, &req)
}

func hasAKSCredentials(data *schema.ResourceData) bool {
	return data.Get(FieldAKSClusterClientID).(string) != ""
}

func toAKSHttpProxyConfig(data *schema.ResourceData) *sdk.ExternalclusterV1HttpProxyConfig {
	httpProxyConfigBlocks := data.Get(FieldAKSHttpProxyConfig).([]any)
	if len(httpProxyConfigBlocks) == 0 {
		return nil
	}
	proxyConfig := httpProxyConfigBlocks[0].(map[string]any)
	noProxy := make([]string, 0)
	for _, r := range proxyConfig[FieldAKSNoProxyDestinations].([]any) {
		noProxy = append(noProxy, r.(string))
	}
	return &sdk.ExternalclusterV1HttpProxyConfig{
		HttpProxy:  lo.ToPtr(proxyConfig[FieldAKSHttpProxyDestination].(string)),
		HttpsProxy: lo.ToPtr(proxyConfig[FieldAKSHttpsProxyDestination].(string)),
		NoProxy:    lo.ToPtr(noProxy),
	}
}

// toAKSCACertConfig returns nil when the ca_cert_config block has no certificates.
func toAKSCACertConfig(data *schema.ResourceData) (*sdk.ExternalclusterV1CACertConfig, error) {
	caCertConfigBlocks := data.Get(FieldAKSCaCertConfig).([]any)
	if len(caCertConfigBlocks) == 0 {
		return nil, nil
	}
	caCertConfig := caCertConfigBlocks[0].(map[string]any)
	caCerts := make([]string, 0)
	for _, c := range caCertConfig[FieldAKSCaCerts].([]any) {
		cert := c.(string)
		// Validate base64 and PEM certificate content.
		decoded, err := base64.StdEncoding.DecodeString(cert)
		if err != nil {
			return nil, fmt.Errorf("invalid base64-encoded CA certificate: %w", err)
		}
		block, _ := pem.Decode(decoded)
		if block == nil {
			return nil, fmt.Errorf("decoded CA certificate is not a valid PEM certificate")
		}
		caCerts = append(caCerts, cert)
	}
	if len(caCerts) == 0 {
		return nil, nil
	}
	return &sdk.ExternalclusterV1CACertConfig{
		CaCerts: lo.ToPtr(caCerts),
	}, nil
}
