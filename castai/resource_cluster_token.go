package castai

import (
	"context"
	"fmt"
	"net/http"

	"github.com/hashicorp/terraform-plugin-log/tflog"
	"github.com/hashicorp/terraform-plugin-sdk/v2/diag"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/validation"

	"github.com/castai/terraform-provider-castai/castai/sdk"
)

const (
	FieldClusterTokenClusterID = "cluster_id"
	FieldClusterTokenType      = "token_type"
	FieldClusterTokenRotate    = "rotate"
	FieldClusterTokenToken     = "token"
)

const (
	ClusterTokenTypeDefault    = "DEFAULT"
	ClusterTokenTypeConfigSync = "CONFIG_SYNC"
)

func resourceClusterToken() *schema.Resource {
	return &schema.Resource{
		Description:   "EXPERIMENTAL — may change incompatibly or be removed in a future release; not yet covered by the provider's compatibility promises, pending read and revoke endpoints in the CAST AI API (the resource implements a mint/rotate lifecycle only). Cluster token resource allows minting CAST AI cluster tokens with a selectable token type. A CONFIG_SYNC token is the castai-config-sync operator credential; once the operator has presented it, minting again requires rotate = true. Destroying the resource removes it from the Terraform state only: the API offers no revocation, and rotation is the replacement path. Use one resource block per cluster and token type; the resource ID is derived from the pair.",
		CreateContext: resourceClusterTokenCreate,
		ReadContext:   resourceClusterTokenRead,
		DeleteContext: resourceClusterTokenDelete,
		CustomizeDiff: resourceClusterTokenCustomizeDiff,
		Schema: map[string]*schema.Schema{
			FieldClusterTokenClusterID: {
				Type:             schema.TypeString,
				Required:         true,
				ForceNew:         true,
				Description:      "ID of the cluster the token is minted for.",
				ValidateDiagFunc: validation.ToDiagFunc(validation.IsUUID),
			},
			FieldClusterTokenType: {
				Type:             schema.TypeString,
				Optional:         true,
				Default:          ClusterTokenTypeDefault,
				ForceNew:         true,
				Description:      "Type of the token to mint: DEFAULT (the agent and cluster controller install credential, short-lived) or CONFIG_SYNC (the castai-config-sync operator credential). Defaults to `DEFAULT`. A DEFAULT token expires after 4 hours; the resource stores the minted value in state and does not track expiry.",
				ValidateDiagFunc: validation.ToDiagFunc(validation.StringInSlice([]string{ClusterTokenTypeDefault, ClusterTokenTypeConfigSync}, false)),
			},
			FieldClusterTokenRotate: {
				Type:     schema.TypeBool,
				Optional: true,
				Default:  false,
				ForceNew: true,
				DiffSuppressFunc: func(k, old, new string, d *schema.ResourceData) bool {
					return old == "true" && new == "false"
				},
				Description: "Replace the cluster's existing token of the requested type instead of issuing an additional one. " +
					"Applies to CONFIG_SYNC only: once the operator has presented a CONFIG_SYNC token, a plain mint fails and rotation is required. " +
					"A DEFAULT token is short-lived, so rotation is meaningless for it. Defaults to `false`.",
			},
			FieldClusterTokenToken: {
				Type:        schema.TypeString,
				Computed:    true,
				Sensitive:   true,
				Description: "The minted token. A CONFIG_SYNC token authenticates the castai-config-sync operator against the CAST AI API; a DEFAULT token authenticates the agent and cluster controller during component install.",
			},
		},
	}
}

func resourceClusterTokenCustomizeDiff(_ context.Context, d *schema.ResourceDiff, _ interface{}) error {
	// Values resolved at apply time (e.g. from variables or data sources) are
	// unknown during planning: d.Get would surface their zero values, rejecting
	// valid combos or blessing invalid ones. Validate only once both are known.
	if !d.NewValueKnown(FieldClusterTokenType) || !d.NewValueKnown(FieldClusterTokenRotate) {
		return nil
	}

	return validateClusterTokenRotation(
		d.Get(FieldClusterTokenType).(string),
		d.Get(FieldClusterTokenRotate).(bool),
	)
}

func validateClusterTokenRotation(tokenType string, rotate bool) error {
	if rotate && tokenType != ClusterTokenTypeConfigSync {
		return fmt.Errorf("rotate applies to %s tokens only", ClusterTokenTypeConfigSync)
	}

	return nil
}

func resourceClusterTokenCreate(ctx context.Context, data *schema.ResourceData, meta interface{}) diag.Diagnostics {
	client := meta.(*ProviderConfig).api

	clusterID := data.Get(FieldClusterTokenClusterID).(string)
	tokenType := data.Get(FieldClusterTokenType).(string)
	rotate := data.Get(FieldClusterTokenRotate).(bool)

	// The plan-time guard skips unknown values, so re-validate the resolved
	// combination before it reaches the API.
	if err := validateClusterTokenRotation(tokenType, rotate); err != nil {
		return diag.FromErr(err)
	}

	logParams := map[string]interface{}{
		"cluster_id": clusterID,
		"token_type": tokenType,
		"rotate":     rotate,
	}
	tflog.Info(ctx, "creating cluster token", logParams)

	sdkTokenType := sdk.ExternalClusterAPICreateClusterTokenParamsTokenType(tokenType)
	params := &sdk.ExternalClusterAPICreateClusterTokenParams{
		TokenType: &sdkTokenType,
		Rotate:    &rotate,
	}

	resp, err := client.ExternalClusterAPICreateClusterTokenWithResponse(ctx, clusterID, params)
	if err != nil {
		return diag.Errorf("creating cluster token: %v", err)
	}
	if err := sdk.CheckOKResponse(resp, nil); err != nil {
		// The in-use FailedPrecondition reaches the client as 400 or 409
		// depending on the gateway, and only that failure mode is helped by
		// rotation: the hint is meaningless for auth failures, missing
		// clusters and server errors, and for a mint that already rotated.
		if (resp.StatusCode() == http.StatusBadRequest || resp.StatusCode() == http.StatusConflict) &&
			tokenType == ClusterTokenTypeConfigSync && !rotate {
			return diag.Errorf("creating cluster token: %v; if the token is already in use, set rotate = true to replace it", err)
		}
		return diag.Errorf("creating cluster token: %v", err)
	}

	if resp.JSON200 == nil || resp.JSON200.Token == nil || *resp.JSON200.Token == "" {
		return diag.Errorf("creating cluster token: response contained no token; a credential may have been issued server-side and is not stored in state")
	}

	if resp.JSON200.TokenType == nil {
		return diag.Errorf("creating cluster token: response carries no token type, refusing to store an unverified credential")
	}

	if string(*resp.JSON200.TokenType) != tokenType {
		return diag.Errorf("creating cluster token: requested %s but the API issued %s, refusing to store it; a new credential may have been issued server-side", tokenType, *resp.JSON200.TokenType)
	}

	tflog.Info(ctx, "created cluster token", logParams)

	if err := data.Set(FieldClusterTokenToken, *resp.JSON200.Token); err != nil {
		return diag.Errorf("setting field %s: %v", FieldClusterTokenToken, err)
	}

	data.SetId(fmt.Sprintf("%s-%s", clusterID, tokenType))

	return nil
}

func resourceClusterTokenRead(_ context.Context, _ *schema.ResourceData, _ interface{}) diag.Diagnostics {
	// The API offers no read for cluster tokens; the state persists until destroy.
	return nil
}

func resourceClusterTokenDelete(ctx context.Context, data *schema.ResourceData, _ interface{}) diag.Diagnostics {
	clusterID := data.Get(FieldClusterTokenClusterID).(string)
	tflog.Info(ctx, "deleting cluster token resource; the credential stays live until rotated", map[string]interface{}{
		"cluster_id": clusterID,
	})

	data.SetId("")

	return diag.Diagnostics{{
		Severity: diag.Warning,
		Summary:  "castai_cluster_token removed from state; the credential is NOT revoked",
		Detail:   "The CAST AI API offers no revocation for cluster tokens. The credential remains live until it expires (a DEFAULT token expires after 4 hours) or is rotated: set rotate = true and apply on a new castai_cluster_token resource for the same cluster and token type.",
	}}
}
