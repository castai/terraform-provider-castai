package castai

import (
	"context"
	"fmt"
	"net/http"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/mapvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/resourcevalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-log/tflog"
	"github.com/samber/lo"

	"github.com/castai/terraform-provider-castai/castai/sdk/notifications"
)

var (
	_ resource.Resource                     = (*notificationWebhookResource)(nil)
	_ resource.ResourceWithConfigure        = (*notificationWebhookResource)(nil)
	_ resource.ResourceWithImportState      = (*notificationWebhookResource)(nil)
	_ resource.ResourceWithConfigValidators = (*notificationWebhookResource)(nil)
)

// notificationWebhookSeverities lists the severities a webhook can trigger on.
// UNSPECIFIED is a protobuf zero value and is not a valid trigger.
var notificationWebhookSeverities = []string{
	string(notifications.CastaiNotificationsV1beta1SeverityCRITICAL),
	string(notifications.CastaiNotificationsV1beta1SeverityERROR),
	string(notifications.CastaiNotificationsV1beta1SeverityWARNING),
	string(notifications.CastaiNotificationsV1beta1SeverityINFO),
	string(notifications.CastaiNotificationsV1beta1SeveritySUCCESS),
}

type notificationWebhookResource struct {
	client *ProviderConfig
}

type notificationWebhookModel struct {
	ID                       types.String `tfsdk:"id"`
	Name                     types.String `tfsdk:"name"`
	CallbackURL              types.String `tfsdk:"callback_url"`
	SeverityTriggers         types.Set    `tfsdk:"severity_triggers"`
	ClusterIDs               types.Set    `tfsdk:"cluster_ids"`
	IncludeClusterless       types.Bool   `tfsdk:"include_clusterless"`
	RequestTemplate          types.String `tfsdk:"request_template"`
	RequestTemplateWO        types.String `tfsdk:"request_template_wo"`
	RequestTemplateWOVersion types.Int64  `tfsdk:"request_template_wo_version"`
	AuthKeys                 types.Map    `tfsdk:"auth_keys"`
	AuthKeysWO               types.Map    `tfsdk:"auth_keys_wo"`
	AuthKeysWOVersion        types.Int64  `tfsdk:"auth_keys_wo_version"`
	Category                 types.String `tfsdk:"category"`
	Subcategory              types.String `tfsdk:"subcategory"`
	Status                   types.String `tfsdk:"status"`
}

func newNotificationWebhookResource() resource.Resource {
	return &notificationWebhookResource{}
}

func (r *notificationWebhookResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_notification_webhook"
}

func (r *notificationWebhookResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Manages a CAST AI notification webhook configuration. CAST AI sends a request to the callback URL " +
			"for each notification that matches the severity, cluster and category filters.\n\n" +
			"Import reads `request_template` and `auth_keys` from the API into the state. " +
			"When the configuration uses `request_template_wo` or `auth_keys_wo` instead, " +
			"the first apply after import removes these values from the state.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:    true,
				Description: "Webhook configuration ID.",
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"name": schema.StringAttribute{
				Required:    true,
				Description: "Name of the webhook configuration.",
				Validators: []validator.String{
					stringvalidator.LengthAtLeast(1),
				},
			},
			"callback_url": schema.StringAttribute{
				Required:    true,
				Description: "URL that receives the notification requests.",
				Validators: []validator.String{
					stringvalidator.LengthAtLeast(1),
				},
			},
			"severity_triggers": schema.SetAttribute{
				Required:    true,
				ElementType: types.StringType,
				Description: fmt.Sprintf("Notification severities that trigger the webhook. Supported values: %v.", notificationWebhookSeverities),
				Validators: []validator.Set{
					setvalidator.SizeAtLeast(1),
					setvalidator.ValueStringsAre(stringvalidator.OneOf(notificationWebhookSeverities...)),
				},
			},
			"cluster_ids": schema.SetAttribute{
				Optional:    true,
				ElementType: types.StringType,
				Description: "IDs of the clusters whose notifications trigger the webhook. " +
					"Use `include_clusterless` for notifications that are not bound to a cluster.",
			},
			"include_clusterless": schema.BoolAttribute{
				Optional:    true,
				Computed:    true,
				Default:     booldefault.StaticBool(false),
				Description: "Whether notifications that are not bound to a cluster (organization-level notifications) trigger the webhook. Defaults to `false`.",
			},
			"request_template": schema.StringAttribute{
				Optional:  true,
				Sensitive: true,
				Description: "Go template of the JSON request body sent to the callback URL. See https://docs.cast.ai/docs/setup-notification-webhook for the available variables. " +
					"The value is stored in the Terraform state. Use `request_template_wo` to keep it out of the state. " +
					"Exactly one of `request_template` or `request_template_wo` must be set.",
				Validators: []validator.String{
					stringvalidator.LengthAtLeast(1),
				},
			},
			"request_template_wo": schema.StringAttribute{
				Optional:  true,
				Sensitive: true,
				WriteOnly: true,
				Description: "Write-only variant of `request_template`. The value is not stored in the Terraform state. " +
					"Increment `request_template_wo_version` to send a new value. Requires Terraform 1.11 or later.",
				Validators: []validator.String{
					stringvalidator.LengthAtLeast(1),
				},
			},
			"request_template_wo_version": schema.Int64Attribute{
				Optional:    true,
				Description: "Version of `request_template_wo`. Change it to send a new `request_template_wo` value.",
				Validators: []validator.Int64{
					int64validator.AlsoRequires(path.MatchRoot("request_template_wo")),
				},
			},
			"auth_keys": schema.MapAttribute{
				Optional:    true,
				Sensitive:   true,
				ElementType: types.StringType,
				Description: "HTTP headers sent with each request, keyed by header name. " +
					"The values are stored in the Terraform state. Use `auth_keys_wo` to keep them out of the state.",
			},
			"auth_keys_wo": schema.MapAttribute{
				Optional:    true,
				Sensitive:   true,
				WriteOnly:   true,
				ElementType: types.StringType,
				Description: "Write-only variant of `auth_keys`. The values are not stored in the Terraform state. " +
					"Increment `auth_keys_wo_version` to send new values. Requires Terraform 1.11 or later.",
				Validators: []validator.Map{
					mapvalidator.SizeAtLeast(1),
				},
			},
			"auth_keys_wo_version": schema.Int64Attribute{
				Optional:    true,
				Description: "Version of `auth_keys_wo`. Change it to send new `auth_keys_wo` values.",
				Validators: []validator.Int64{
					int64validator.AlsoRequires(path.MatchRoot("auth_keys_wo")),
				},
			},
			"category": schema.StringAttribute{
				Optional:    true,
				Description: "Notification category that triggers the webhook. When omitted, all categories trigger it.",
				Validators: []validator.String{
					stringvalidator.LengthAtLeast(1),
				},
			},
			"subcategory": schema.StringAttribute{
				Optional:    true,
				Computed:    true,
				Description: "Notification subcategory that triggers the webhook. Requires `category`.",
				Validators: []validator.String{
					stringvalidator.LengthAtLeast(1),
					stringvalidator.AlsoRequires(path.MatchRoot("category")),
				},
			},
			"status": schema.StringAttribute{
				Computed:    true,
				Description: "Connection status reported by CAST AI, for example `CanConnect` or `FailedToConnect`.",
			},
		},
	}
}

func (r *notificationWebhookResource) ConfigValidators(_ context.Context) []resource.ConfigValidator {
	return []resource.ConfigValidator{
		resourcevalidator.ExactlyOneOf(
			path.MatchRoot("request_template"),
			path.MatchRoot("request_template_wo"),
		),
		resourcevalidator.Conflicting(
			path.MatchRoot("auth_keys"),
			path.MatchRoot("auth_keys_wo"),
		),
	}
}

func (r *notificationWebhookResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}

	client, ok := req.ProviderData.(*ProviderConfig)
	if !ok {
		resp.Diagnostics.AddError(
			"Unexpected Resource Configure Type",
			fmt.Sprintf("Expected *ProviderConfig, got: %T", req.ProviderData),
		)
		return
	}

	r.client = client
}

func (r *notificationWebhookResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan notificationWebhookModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	payload, diags := notificationWebhookPayload(ctx, plan, req.Config)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	apiResp, err := r.client.notificationsClient.NotificationAPICreateWebhookConfigWithResponse(ctx, notifications.NotificationAPICreateWebhookConfigJSONRequestBody{
		AuthKeys:           payload.AuthKeys,
		DryRun:             lo.ToPtr(false),
		CallbackUrl:        payload.CallbackUrl,
		Category:           payload.Category,
		ClusterTriggers:    payload.ClusterTriggers,
		IncludeClusterless: payload.IncludeClusterless,
		Name:               payload.Name,
		RequestTemplate:    payload.RequestTemplate,
		SeverityTriggers:   payload.SeverityTriggers,
		Subcategory:        payload.Subcategory,
	})
	if err != nil {
		resp.Diagnostics.AddError("Failed to create notification webhook", err.Error())
		return
	}
	if apiResp.StatusCode() != http.StatusOK || apiResp.JSON200 == nil {
		resp.Diagnostics.AddError(
			"Failed to create notification webhook",
			fmt.Sprintf("unexpected status code: %d, body: %s", apiResp.StatusCode(), string(apiResp.Body)),
		)
		return
	}

	tflog.Info(ctx, "Created notification webhook", map[string]any{"id": lo.FromPtr(apiResp.JSON200.Id)})

	state, diags := notificationWebhookState(ctx, apiResp.JSON200, plan)
	resp.Diagnostics.Append(diags...)
	resp.Diagnostics.Append(resp.State.Set(ctx, state)...)
}

func (r *notificationWebhookResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state notificationWebhookModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	apiResp, err := r.client.notificationsClient.NotificationAPIGetWebhookConfigWithResponse(ctx, state.ID.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Failed to read notification webhook", err.Error())
		return
	}
	if apiResp.StatusCode() == http.StatusNotFound {
		tflog.Warn(ctx, "Notification webhook not found, removing from state", map[string]any{"id": state.ID.ValueString()})
		resp.State.RemoveResource(ctx)
		return
	}
	if apiResp.StatusCode() != http.StatusOK || apiResp.JSON200 == nil {
		resp.Diagnostics.AddError(
			"Failed to read notification webhook",
			fmt.Sprintf("unexpected status code: %d, body: %s", apiResp.StatusCode(), string(apiResp.Body)),
		)
		return
	}

	newState, diags := notificationWebhookState(ctx, apiResp.JSON200, state)
	resp.Diagnostics.Append(diags...)
	resp.Diagnostics.Append(resp.State.Set(ctx, newState)...)
}

func (r *notificationWebhookResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan notificationWebhookModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	payload, diags := notificationWebhookPayload(ctx, plan, req.Config)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	apiResp, err := r.client.notificationsClient.NotificationAPIUpdateWebhookConfigWithResponse(ctx, plan.ID.ValueString(), payload)
	if err != nil {
		resp.Diagnostics.AddError("Failed to update notification webhook", err.Error())
		return
	}
	if apiResp.StatusCode() == http.StatusNotFound {
		resp.Diagnostics.AddError(
			"Notification webhook not found",
			fmt.Sprintf("Webhook %q was deleted outside of Terraform. Run a plan with refresh enabled to recreate it.", plan.ID.ValueString()),
		)
		return
	}
	if apiResp.StatusCode() != http.StatusOK || apiResp.JSON200 == nil {
		resp.Diagnostics.AddError(
			"Failed to update notification webhook",
			fmt.Sprintf("unexpected status code: %d, body: %s", apiResp.StatusCode(), string(apiResp.Body)),
		)
		return
	}

	state, diags := notificationWebhookState(ctx, apiResp.JSON200, plan)
	resp.Diagnostics.Append(diags...)
	resp.Diagnostics.Append(resp.State.Set(ctx, state)...)
}

func (r *notificationWebhookResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state notificationWebhookModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	apiResp, err := r.client.notificationsClient.NotificationAPIDeleteWebhookConfigWithResponse(ctx, state.ID.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Failed to delete notification webhook", err.Error())
		return
	}
	if apiResp.StatusCode() == http.StatusNotFound {
		tflog.Info(ctx, "Notification webhook not found, treating as deleted", map[string]any{"id": state.ID.ValueString()})
		return
	}
	if apiResp.StatusCode() != http.StatusOK && apiResp.StatusCode() != http.StatusNoContent {
		resp.Diagnostics.AddError(
			"Failed to delete notification webhook",
			fmt.Sprintf("unexpected status code: %d, body: %s", apiResp.StatusCode(), string(apiResp.Body)),
		)
	}
}

func (r *notificationWebhookResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

// notificationWebhookPayload builds the API request from the plan. Write-only
// values are absent from the plan, so they are read from the configuration.
func notificationWebhookPayload(ctx context.Context, plan notificationWebhookModel, config tfsdk.Config) (notifications.CastaiNotificationsV1beta1UpdateWebhookConfig, diag.Diagnostics) {
	var diags diag.Diagnostics

	payload := notifications.CastaiNotificationsV1beta1UpdateWebhookConfig{
		Name:               plan.Name.ValueString(),
		CallbackUrl:        plan.CallbackURL.ValueString(),
		IncludeClusterless: plan.IncludeClusterless.ValueBool(),
		Category:           knownStringPointer(plan.Category),
		Subcategory:        knownStringPointer(plan.Subcategory),
	}

	var severities []string
	diags.Append(plan.SeverityTriggers.ElementsAs(ctx, &severities, false)...)
	payload.SeverityTriggers = lo.Map(severities, func(s string, _ int) notifications.CastaiNotificationsV1beta1Severity {
		return notifications.CastaiNotificationsV1beta1Severity(s)
	})

	clusterIDs := []string{}
	if !plan.ClusterIDs.IsNull() && !plan.ClusterIDs.IsUnknown() {
		diags.Append(plan.ClusterIDs.ElementsAs(ctx, &clusterIDs, false)...)
	}
	payload.ClusterTriggers = &notifications.CastaiNotificationsV1beta1ClusterTriggers{ClusterIds: &clusterIDs}

	requestTemplate := plan.RequestTemplate
	if requestTemplate.IsNull() {
		diags.Append(config.GetAttribute(ctx, path.Root("request_template_wo"), &requestTemplate)...)
	}
	payload.RequestTemplate = requestTemplate.ValueString()

	authKeys := plan.AuthKeys
	if authKeys.IsNull() {
		diags.Append(config.GetAttribute(ctx, path.Root("auth_keys_wo"), &authKeys)...)
	}
	keys := map[string]string{}
	if !authKeys.IsNull() && !authKeys.IsUnknown() {
		diags.Append(authKeys.ElementsAs(ctx, &keys, false)...)
	}
	payload.AuthKeys = &keys

	return payload, diags
}

// notificationWebhookState maps the API response onto the Terraform model.
// prior is the plan or the previous state. It decides which of the secret
// attributes the configuration uses.
func notificationWebhookState(ctx context.Context, cfg *notifications.CastaiNotificationsV1beta1WebhookConfig, prior notificationWebhookModel) (notificationWebhookModel, diag.Diagnostics) {
	var diags, d diag.Diagnostics

	state := prior
	// Write-only values never reach the state.
	state.RequestTemplateWO = types.StringNull()
	state.AuthKeysWO = types.MapNull(types.StringType)

	// An imported resource has only the ID in its prior state. Secrets are
	// then read from the API into the attributes that the state stores.
	imported := prior.Name.IsNull()

	state.ID = types.StringPointerValue(cfg.Id)
	state.Name = types.StringPointerValue(cfg.Name)
	state.CallbackURL = types.StringPointerValue(cfg.CallbackUrl)
	state.IncludeClusterless = types.BoolValue(lo.FromPtr(cfg.IncludeClusterless))
	// An omitted category or subcategory comes back empty and stays null.
	state.Category = nullIfEmpty(cfg.Category)
	state.Subcategory = nullIfEmpty(cfg.Subcategory)
	state.Status = types.StringValue(lo.FromPtr(cfg.Status))

	severities := lo.Map(lo.FromPtr(cfg.SeverityTriggers), func(s notifications.CastaiNotificationsV1beta1Severity, _ int) string {
		return string(s)
	})
	state.SeverityTriggers, d = types.SetValueFrom(ctx, types.StringType, severities)
	diags.Append(d...)

	clusterIDs := []string{}
	if cfg.ClusterTriggers != nil && len(lo.FromPtr(cfg.ClusterTriggers.ClusterIds)) > 0 {
		clusterIDs = *cfg.ClusterTriggers.ClusterIds
	}
	// Keep an omitted cluster_ids null when the API returns no clusters.
	if len(clusterIDs) == 0 && (prior.ClusterIDs.IsNull() || prior.ClusterIDs.IsUnknown()) {
		state.ClusterIDs = types.SetNull(types.StringType)
	} else {
		state.ClusterIDs, d = types.SetValueFrom(ctx, types.StringType, clusterIDs)
		diags.Append(d...)
	}

	if imported || !prior.RequestTemplate.IsNull() {
		state.RequestTemplate = types.StringPointerValue(cfg.RequestTemplate)
	}

	authKeys := map[string]string{}
	if len(lo.FromPtr(cfg.AuthKeys)) > 0 {
		authKeys = *cfg.AuthKeys
	}
	if (imported && len(authKeys) > 0) || !prior.AuthKeys.IsNull() {
		state.AuthKeys, d = types.MapValueFrom(ctx, types.StringType, authKeys)
		diags.Append(d...)
	}

	return state, diags
}

// nullIfEmpty maps a missing or empty API string to a null value.
func nullIfEmpty(v *string) types.String {
	if lo.FromPtr(v) == "" {
		return types.StringNull()
	}
	return types.StringValue(*v)
}

// knownStringPointer returns nil for a null or unknown value, so that an
// unconfigured Optional+Computed attribute is left out of the request.
func knownStringPointer(v types.String) *string {
	if v.IsNull() || v.IsUnknown() {
		return nil
	}
	return v.ValueStringPointer()
}
