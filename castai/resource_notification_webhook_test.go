package castai

import (
	"context"
	"net/http"
	"testing"

	"github.com/golang/mock/gomock"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/samber/lo"
	"github.com/stretchr/testify/require"

	"github.com/castai/terraform-provider-castai/castai/sdk/notifications"
	mock "github.com/castai/terraform-provider-castai/castai/sdk/notifications/mock"
)

const (
	notificationWebhookTestID        = "4e2b1c0a-3f5d-4c1e-9f7a-0d6b8e2a1c3f"
	notificationWebhookTestClusterID = "b6bfc074-a267-400f-b8f1-db0850c369b1"
)

func newNotificationWebhookResourceWithMock(mockClient *mock.MockClientWithResponsesInterface) *notificationWebhookResource {
	return &notificationWebhookResource{
		client: &ProviderConfig{notificationsClient: mockClient},
	}
}

func notificationWebhookTestSchema(t *testing.T) *resource.SchemaResponse {
	t.Helper()

	schemaResp := &resource.SchemaResponse{}
	(&notificationWebhookResource{}).Schema(context.Background(), resource.SchemaRequest{}, schemaResp)
	require.False(t, schemaResp.Diagnostics.HasError(), "schema diagnostics: %v", schemaResp.Diagnostics)

	return schemaResp
}

func notificationWebhookRaw(t *testing.T, schemaResp *resource.SchemaResponse, model notificationWebhookModel) tftypes.Value {
	t.Helper()

	plan := tfsdk.Plan{Schema: schemaResp.Schema}
	diags := plan.Set(context.Background(), model)
	require.False(t, diags.HasError(), "encoding model: %v", diags)

	return plan.Raw
}

func notificationWebhookNullRaw(schemaResp *resource.SchemaResponse) tftypes.Value {
	return tftypes.NewValue(schemaResp.Schema.Type().TerraformType(context.Background()), nil)
}

func notificationWebhookTestModel() notificationWebhookModel {
	return notificationWebhookModel{
		ID:                       types.StringUnknown(),
		Name:                     types.StringValue("pagerduty"),
		CallbackURL:              types.StringValue("https://events.pagerduty.com/v2/enqueue"),
		SeverityTriggers:         types.SetValueMust(types.StringType, []attr.Value{types.StringValue("CRITICAL"), types.StringValue("ERROR")}),
		ClusterIDs:               types.SetValueMust(types.StringType, []attr.Value{types.StringValue(notificationWebhookTestClusterID)}),
		IncludeClusterless:       types.BoolValue(false),
		RequestTemplate:          types.StringValue(`{"routing_key":"secret"}`),
		RequestTemplateWO:        types.StringNull(),
		RequestTemplateWOVersion: types.Int64Null(),
		AuthKeys:                 types.MapNull(types.StringType),
		AuthKeysWO:               types.MapNull(types.StringType),
		AuthKeysWOVersion:        types.Int64Null(),
		Category:                 types.StringUnknown(),
		Subcategory:              types.StringUnknown(),
		Status:                   types.StringUnknown(),
	}
}

func notificationWebhookTestAPIConfig() *notifications.CastaiNotificationsV1beta1WebhookConfig {
	return &notifications.CastaiNotificationsV1beta1WebhookConfig{
		Id:                 lo.ToPtr(notificationWebhookTestID),
		Name:               lo.ToPtr("pagerduty"),
		CallbackUrl:        lo.ToPtr("https://events.pagerduty.com/v2/enqueue"),
		SeverityTriggers:   &[]notifications.CastaiNotificationsV1beta1Severity{"ERROR", "CRITICAL"},
		ClusterTriggers:    &notifications.CastaiNotificationsV1beta1ClusterTriggers{ClusterIds: &[]string{notificationWebhookTestClusterID}},
		IncludeClusterless: lo.ToPtr(false),
		RequestTemplate:    lo.ToPtr(`{"routing_key":"secret"}`),
		AuthKeys:           &map[string]string{"Authorization": "Bearer secret"},
		Status:             lo.ToPtr("CanConnect"),
	}
}

func notificationWebhookHTTPResponse(status int) *http.Response {
	return &http.Response{StatusCode: status, Header: map[string][]string{"Content-Type": {"application/json"}}}
}

func TestResourceNotificationWebhook_Create(t *testing.T) {
	t.Parallel()

	mockClient := mock.NewMockClientWithResponsesInterface(gomock.NewController(t))
	var captured notifications.CastaiNotificationsV1beta1AddWebhookConfig
	mockClient.EXPECT().
		NotificationAPICreateWebhookConfigWithResponse(gomock.Any(), gomock.Any()).
		DoAndReturn(func(_ context.Context, body notifications.CastaiNotificationsV1beta1AddWebhookConfig) (*notifications.NotificationAPICreateWebhookConfigResponse, error) {
			captured = body
			return &notifications.NotificationAPICreateWebhookConfigResponse{
				HTTPResponse: notificationWebhookHTTPResponse(http.StatusOK),
				JSON200:      notificationWebhookTestAPIConfig(),
			}, nil
		})

	r := newNotificationWebhookResourceWithMock(mockClient)
	schemaResp := notificationWebhookTestSchema(t)
	planModel := notificationWebhookTestModel()
	raw := notificationWebhookRaw(t, schemaResp, planModel)

	req := resource.CreateRequest{
		Plan:   tfsdk.Plan{Raw: raw, Schema: schemaResp.Schema},
		Config: tfsdk.Config{Raw: raw, Schema: schemaResp.Schema},
	}
	resp := resource.CreateResponse{State: tfsdk.State{Raw: notificationWebhookNullRaw(schemaResp), Schema: schemaResp.Schema}}

	r.Create(context.Background(), req, &resp)
	require.False(t, resp.Diagnostics.HasError(), "create diagnostics: %v", resp.Diagnostics)

	require.Equal(t, "pagerduty", captured.Name)
	require.Equal(t, `{"routing_key":"secret"}`, captured.RequestTemplate)
	require.ElementsMatch(t, []notifications.CastaiNotificationsV1beta1Severity{"CRITICAL", "ERROR"}, captured.SeverityTriggers)
	require.Equal(t, []string{notificationWebhookTestClusterID}, *captured.ClusterTriggers.ClusterIds)
	require.Empty(t, *captured.AuthKeys)
	require.Nil(t, captured.Category)

	var state notificationWebhookModel
	require.False(t, resp.State.Get(context.Background(), &state).HasError())
	require.Equal(t, notificationWebhookTestID, state.ID.ValueString())
	require.Equal(t, `{"routing_key":"secret"}`, state.RequestTemplate.ValueString())
	require.Equal(t, "CanConnect", state.Status.ValueString())
	require.Equal(t, "", state.Category.ValueString())
	// auth_keys is not configured, so the API value stays out of the state.
	require.True(t, state.AuthKeys.IsNull())
}

func TestResourceNotificationWebhook_Create_WriteOnly(t *testing.T) {
	t.Parallel()

	mockClient := mock.NewMockClientWithResponsesInterface(gomock.NewController(t))
	var captured notifications.CastaiNotificationsV1beta1AddWebhookConfig
	mockClient.EXPECT().
		NotificationAPICreateWebhookConfigWithResponse(gomock.Any(), gomock.Any()).
		DoAndReturn(func(_ context.Context, body notifications.CastaiNotificationsV1beta1AddWebhookConfig) (*notifications.NotificationAPICreateWebhookConfigResponse, error) {
			captured = body
			return &notifications.NotificationAPICreateWebhookConfigResponse{
				HTTPResponse: notificationWebhookHTTPResponse(http.StatusOK),
				JSON200:      notificationWebhookTestAPIConfig(),
			}, nil
		})

	r := newNotificationWebhookResourceWithMock(mockClient)
	schemaResp := notificationWebhookTestSchema(t)

	planModel := notificationWebhookTestModel()
	planModel.RequestTemplate = types.StringNull()
	planModel.RequestTemplateWOVersion = types.Int64Value(1)
	planModel.AuthKeysWOVersion = types.Int64Value(1)

	configModel := planModel
	configModel.RequestTemplateWO = types.StringValue(`{"routing_key":"wo-secret"}`)
	configModel.AuthKeysWO = types.MapValueMust(types.StringType, map[string]attr.Value{"Authorization": types.StringValue("Bearer wo")})

	req := resource.CreateRequest{
		Plan:   tfsdk.Plan{Raw: notificationWebhookRaw(t, schemaResp, planModel), Schema: schemaResp.Schema},
		Config: tfsdk.Config{Raw: notificationWebhookRaw(t, schemaResp, configModel), Schema: schemaResp.Schema},
	}
	resp := resource.CreateResponse{State: tfsdk.State{Raw: notificationWebhookNullRaw(schemaResp), Schema: schemaResp.Schema}}

	r.Create(context.Background(), req, &resp)
	require.False(t, resp.Diagnostics.HasError(), "create diagnostics: %v", resp.Diagnostics)

	require.Equal(t, `{"routing_key":"wo-secret"}`, captured.RequestTemplate)
	require.Equal(t, map[string]string{"Authorization": "Bearer wo"}, *captured.AuthKeys)

	var state notificationWebhookModel
	require.False(t, resp.State.Get(context.Background(), &state).HasError())
	require.True(t, state.RequestTemplate.IsNull(), "secret leaked into request_template")
	require.True(t, state.RequestTemplateWO.IsNull())
	require.True(t, state.AuthKeys.IsNull(), "secret leaked into auth_keys")
	require.True(t, state.AuthKeysWO.IsNull())
	require.Equal(t, int64(1), state.RequestTemplateWOVersion.ValueInt64())
}

func TestResourceNotificationWebhook_Update(t *testing.T) {
	t.Parallel()

	mockClient := mock.NewMockClientWithResponsesInterface(gomock.NewController(t))
	var captured notifications.CastaiNotificationsV1beta1UpdateWebhookConfig
	mockClient.EXPECT().
		NotificationAPIUpdateWebhookConfigWithResponse(gomock.Any(), notificationWebhookTestID, gomock.Any()).
		DoAndReturn(func(_ context.Context, _ string, body notifications.CastaiNotificationsV1beta1UpdateWebhookConfig) (*notifications.NotificationAPIUpdateWebhookConfigResponse, error) {
			captured = body
			cfg := notificationWebhookTestAPIConfig()
			cfg.Name = lo.ToPtr("renamed")
			cfg.ClusterTriggers = &notifications.CastaiNotificationsV1beta1ClusterTriggers{}
			return &notifications.NotificationAPIUpdateWebhookConfigResponse{
				HTTPResponse: notificationWebhookHTTPResponse(http.StatusOK),
				JSON200:      cfg,
			}, nil
		})

	r := newNotificationWebhookResourceWithMock(mockClient)
	schemaResp := notificationWebhookTestSchema(t)

	planModel := notificationWebhookTestModel()
	planModel.ID = types.StringValue(notificationWebhookTestID)
	planModel.Name = types.StringValue("renamed")
	planModel.ClusterIDs = types.SetNull(types.StringType)
	planModel.Category = types.StringValue("")
	planModel.Subcategory = types.StringValue("")
	raw := notificationWebhookRaw(t, schemaResp, planModel)

	req := resource.UpdateRequest{
		Plan:   tfsdk.Plan{Raw: raw, Schema: schemaResp.Schema},
		Config: tfsdk.Config{Raw: raw, Schema: schemaResp.Schema},
	}
	resp := resource.UpdateResponse{State: tfsdk.State{Raw: notificationWebhookNullRaw(schemaResp), Schema: schemaResp.Schema}}

	r.Update(context.Background(), req, &resp)
	require.False(t, resp.Diagnostics.HasError(), "update diagnostics: %v", resp.Diagnostics)

	require.Equal(t, "renamed", captured.Name)
	// Removing cluster_ids must clear the clusters on the API side.
	require.NotNil(t, captured.ClusterTriggers)
	require.Empty(t, *captured.ClusterTriggers.ClusterIds)

	var state notificationWebhookModel
	require.False(t, resp.State.Get(context.Background(), &state).HasError())
	require.Equal(t, "renamed", state.Name.ValueString())
	require.True(t, state.ClusterIDs.IsNull())
}

func TestResourceNotificationWebhook_Read_NotFound(t *testing.T) {
	t.Parallel()

	mockClient := mock.NewMockClientWithResponsesInterface(gomock.NewController(t))
	mockClient.EXPECT().
		NotificationAPIGetWebhookConfigWithResponse(gomock.Any(), notificationWebhookTestID).
		Return(&notifications.NotificationAPIGetWebhookConfigResponse{
			HTTPResponse: notificationWebhookHTTPResponse(http.StatusNotFound),
		}, nil)

	r := newNotificationWebhookResourceWithMock(mockClient)
	schemaResp := notificationWebhookTestSchema(t)

	stateModel := notificationWebhookTestModel()
	stateModel.ID = types.StringValue(notificationWebhookTestID)
	stateModel.Category = types.StringValue("")
	stateModel.Subcategory = types.StringValue("")
	stateModel.Status = types.StringValue("CanConnect")
	raw := notificationWebhookRaw(t, schemaResp, stateModel)

	resp := resource.ReadResponse{State: tfsdk.State{Raw: raw, Schema: schemaResp.Schema}}
	r.Read(context.Background(), resource.ReadRequest{State: tfsdk.State{Raw: raw, Schema: schemaResp.Schema}}, &resp)

	require.False(t, resp.Diagnostics.HasError(), "read diagnostics: %v", resp.Diagnostics)
	require.True(t, resp.State.Raw.IsNull(), "resource must be removed from state")
}

func TestResourceNotificationWebhook_Read_Import(t *testing.T) {
	t.Parallel()

	mockClient := mock.NewMockClientWithResponsesInterface(gomock.NewController(t))
	mockClient.EXPECT().
		NotificationAPIGetWebhookConfigWithResponse(gomock.Any(), notificationWebhookTestID).
		Return(&notifications.NotificationAPIGetWebhookConfigResponse{
			HTTPResponse: notificationWebhookHTTPResponse(http.StatusOK),
			JSON200:      notificationWebhookTestAPIConfig(),
		}, nil)

	r := newNotificationWebhookResourceWithMock(mockClient)
	schemaResp := notificationWebhookTestSchema(t)

	// After ImportState, the state holds only the ID.
	state := tfsdk.State{Raw: notificationWebhookNullRaw(schemaResp), Schema: schemaResp.Schema}
	require.False(t, state.SetAttribute(context.Background(), path.Root("id"), notificationWebhookTestID).HasError())

	resp := resource.ReadResponse{State: state}
	r.Read(context.Background(), resource.ReadRequest{State: state}, &resp)
	require.False(t, resp.Diagnostics.HasError(), "read diagnostics: %v", resp.Diagnostics)

	var got notificationWebhookModel
	require.False(t, resp.State.Get(context.Background(), &got).HasError())
	require.Equal(t, "pagerduty", got.Name.ValueString())
	require.Equal(t, `{"routing_key":"secret"}`, got.RequestTemplate.ValueString())
	require.Equal(t, types.MapValueMust(types.StringType, map[string]attr.Value{"Authorization": types.StringValue("Bearer secret")}), got.AuthKeys)
	require.Len(t, got.SeverityTriggers.Elements(), 2)
	require.Len(t, got.ClusterIDs.Elements(), 1)
}

func TestResourceNotificationWebhook_Read_WriteOnlyKeepsSecretsOutOfState(t *testing.T) {
	t.Parallel()

	mockClient := mock.NewMockClientWithResponsesInterface(gomock.NewController(t))
	mockClient.EXPECT().
		NotificationAPIGetWebhookConfigWithResponse(gomock.Any(), notificationWebhookTestID).
		Return(&notifications.NotificationAPIGetWebhookConfigResponse{
			HTTPResponse: notificationWebhookHTTPResponse(http.StatusOK),
			JSON200:      notificationWebhookTestAPIConfig(),
		}, nil)

	r := newNotificationWebhookResourceWithMock(mockClient)
	schemaResp := notificationWebhookTestSchema(t)

	stateModel := notificationWebhookTestModel()
	stateModel.ID = types.StringValue(notificationWebhookTestID)
	stateModel.RequestTemplate = types.StringNull()
	stateModel.RequestTemplateWOVersion = types.Int64Value(1)
	stateModel.Category = types.StringValue("")
	stateModel.Subcategory = types.StringValue("")
	stateModel.Status = types.StringValue("CanConnect")
	raw := notificationWebhookRaw(t, schemaResp, stateModel)

	resp := resource.ReadResponse{State: tfsdk.State{Raw: raw, Schema: schemaResp.Schema}}
	r.Read(context.Background(), resource.ReadRequest{State: tfsdk.State{Raw: raw, Schema: schemaResp.Schema}}, &resp)
	require.False(t, resp.Diagnostics.HasError(), "read diagnostics: %v", resp.Diagnostics)

	var got notificationWebhookModel
	require.False(t, resp.State.Get(context.Background(), &got).HasError())
	require.True(t, got.RequestTemplate.IsNull())
	require.True(t, got.AuthKeys.IsNull())
}

func TestResourceNotificationWebhook_Delete_NotFound(t *testing.T) {
	t.Parallel()

	mockClient := mock.NewMockClientWithResponsesInterface(gomock.NewController(t))
	mockClient.EXPECT().
		NotificationAPIDeleteWebhookConfigWithResponse(gomock.Any(), notificationWebhookTestID).
		Return(&notifications.NotificationAPIDeleteWebhookConfigResponse{
			HTTPResponse: notificationWebhookHTTPResponse(http.StatusNotFound),
		}, nil)

	r := newNotificationWebhookResourceWithMock(mockClient)
	schemaResp := notificationWebhookTestSchema(t)

	stateModel := notificationWebhookTestModel()
	stateModel.ID = types.StringValue(notificationWebhookTestID)
	stateModel.Category = types.StringValue("")
	stateModel.Subcategory = types.StringValue("")
	stateModel.Status = types.StringValue("CanConnect")
	raw := notificationWebhookRaw(t, schemaResp, stateModel)

	resp := resource.DeleteResponse{State: tfsdk.State{Raw: raw, Schema: schemaResp.Schema}}
	r.Delete(context.Background(), resource.DeleteRequest{State: tfsdk.State{Raw: raw, Schema: schemaResp.Schema}}, &resp)

	require.False(t, resp.Diagnostics.HasError(), "delete diagnostics: %v", resp.Diagnostics)
}
