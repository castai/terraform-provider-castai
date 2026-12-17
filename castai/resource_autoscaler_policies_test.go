package castai

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/golang/mock/gomock"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/hashicorp/terraform-plugin-testing/helper/acctest"
	tfresource "github.com/hashicorp/terraform-plugin-testing/helper/resource"
	testingterraform "github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/samber/lo"
	"github.com/stretchr/testify/require"

	"github.com/castai/terraform-provider-castai/castai/sdk/cluster_autoscaler_v2"
	mock "github.com/castai/terraform-provider-castai/castai/sdk/cluster_autoscaler_v2/mock"
)

const autoscalerPoliciesTestClusterID = "b6bfc074-a267-400f-b8f1-db0850c369b1"

func newAutoscalerPoliciesResourceWithMock(mockClient *mock.MockClientWithResponsesInterface) *autoscalerPoliciesResource {
	return &autoscalerPoliciesResource{
		client: &ProviderConfig{
			clusterAutoscalerV2Client: mockClient,
		},
	}
}

func autoscalerPoliciesTestSchema(t *testing.T, r resource.Resource) *resource.SchemaResponse {
	t.Helper()

	schemaResp := &resource.SchemaResponse{}
	r.Schema(context.Background(), resource.SchemaRequest{}, schemaResp)
	require.False(t, schemaResp.Diagnostics.HasError(), "resource schema returned diagnostics: %v", schemaResp.Diagnostics)

	return schemaResp
}

func okHTTPResponse() *http.Response {
	return &http.Response{StatusCode: http.StatusOK, Header: map[string][]string{"Content-Type": {"application/json"}}}
}

func notFoundHTTPResponse() *http.Response {
	return &http.Response{StatusCode: http.StatusNotFound, Header: map[string][]string{"Content-Type": {"application/json"}}}
}

// expectUpdateCapture stubs the policies update call to return stored and
// returns the captured request body.
func expectUpdateCapture(t *testing.T, mockClient *mock.MockClientWithResponsesInterface, stored *cluster_autoscaler_v2.PoliciesV2) *cluster_autoscaler_v2.PoliciesV2 {
	t.Helper()

	captured := &cluster_autoscaler_v2.PoliciesV2{}
	mockClient.EXPECT().
		PoliciesV2APIUpdateClusterPoliciesWithResponse(gomock.Any(), gomock.Any(), gomock.Any()).
		DoAndReturn(func(_ context.Context, _ string, body cluster_autoscaler_v2.PoliciesV2) (*cluster_autoscaler_v2.PoliciesV2APIUpdateClusterPoliciesResponse, error) {
			*captured = body
			return &cluster_autoscaler_v2.PoliciesV2APIUpdateClusterPoliciesResponse{
				HTTPResponse: okHTTPResponse(),
				JSON200:      stored,
			}, nil
		})
	return captured
}

func testAutoscalerPoliciesV2() *cluster_autoscaler_v2.PoliciesV2 {
	return &cluster_autoscaler_v2.PoliciesV2{
		Enabled:                           lo.ToPtr(true),
		ScopedMode:                        lo.ToPtr(true),
		SoftZonalTopologySpreadingEnabled: lo.ToPtr(false),
		Version:                           lo.ToPtr("v5"),
		ClusterLimits: &cluster_autoscaler_v2.ClusterLimitsPolicy{
			Enabled: lo.ToPtr(true),
			Cpu: &cluster_autoscaler_v2.ClusterLimitsCpu{
				MaxCores: 16,
				MinCores: lo.ToPtr(int32(2)),
			},
		},
		NodeDownscaler: &cluster_autoscaler_v2.NodeDownscalerPolicy{
			EmptyNodesDelay:   lo.ToPtr("3m"),
			EmptyNodesEnabled: lo.ToPtr(true),
		},
		UnschedulablePods: &cluster_autoscaler_v2.UnschedulablePodsPolicy{
			Enabled:                        lo.ToPtr(true),
			PartialTemplateMatchingEnabled: lo.ToPtr(true),
			PodPinner:                      &cluster_autoscaler_v2.PodPinner{Enabled: lo.ToPtr(true)},
		},
	}
}

// testClusterLimits / testNodeDownscaler / testUnschedulablePods build
// one-element section slices for tests, mirroring what Terraform core would
// plan when every inner field is declared.

func testClusterLimits(enabled bool, maxCores, minCores int64) []clusterLimitsModel {
	return []clusterLimitsModel{{
		Enabled: types.BoolValue(enabled),
		Cpu: []cpuModel{{
			MaxCores: types.Int64Value(maxCores),
			MinCores: types.Int64Value(minCores),
		}},
	}}
}

func testNodeDownscaler(enabled bool, delay string) []nodeDownscalerModel {
	return []nodeDownscalerModel{{
		EmptyNodesEnabled: types.BoolValue(enabled),
		EmptyNodesDelay:   types.StringValue(delay),
	}}
}

func testUnschedulablePods(enabled, partial bool, podPinnerEnabled bool) []unschedulablePodsModel {
	return []unschedulablePodsModel{{
		Enabled:                        types.BoolValue(enabled),
		PartialTemplateMatchingEnabled: types.BoolValue(partial),
		PodPinner:                      []podPinnerModel{{Enabled: types.BoolValue(podPinnerEnabled)}},
	}}
}

// testAutoscalerPoliciesPlanModel returns a full model covering every section,
// mirroring what Terraform core would plan. ID and version are unknown until
// the resource has been applied (the version changes on every write).
func testAutoscalerPoliciesPlanModel(clusterID string) autoscalerPoliciesModel {
	return autoscalerPoliciesModel{
		ID:                types.StringUnknown(),
		ClusterID:         types.StringValue(clusterID),
		Enabled:           types.BoolValue(true),
		ScopedMode:        types.BoolValue(true),
		Version:           types.StringUnknown(),
		ClusterLimits:     testClusterLimits(true, 16, 2),
		NodeDownscaler:    testNodeDownscaler(true, "3m"),
		UnschedulablePods: testUnschedulablePods(true, true, true),
	}
}

// autoscalerPoliciesPlanValue converts a typed model into the raw tftypes
// value the framework expects in requests, by round-tripping through
// tfsdk.Plan.Set: the framework knows how to encode typed nested structs via
// the schema, which types.ObjectValueFrom does not.
func autoscalerPoliciesPlanValue(t *testing.T, schemaResp *resource.SchemaResponse, model autoscalerPoliciesModel) tftypes.Value {
	t.Helper()

	plan := tfsdk.Plan{Schema: schemaResp.Schema}
	diags := plan.Set(context.Background(), model)
	require.False(t, diags.HasError(), "encoding plan: %v", diags)

	return plan.Raw
}

// autoscalerPoliciesNullValue returns the null raw value for the resource schema,
// the starting point for response states.
func autoscalerPoliciesNullValue(t *testing.T, schemaResp *resource.SchemaResponse) tftypes.Value {
	t.Helper()

	return tftypes.NewValue(schemaResp.Schema.Type().TerraformType(context.Background()), nil)
}

func TestResourceAutoscalerPolicies_Create(t *testing.T) {
	t.Parallel()

	clusterID := autoscalerPoliciesTestClusterID
	apiPolicies := testAutoscalerPoliciesV2()

	mockClient := mock.NewMockClientWithResponsesInterface(gomock.NewController(t))
	capturedBody := expectUpdateCapture(t, mockClient, apiPolicies)
	mockClient.EXPECT().
		PoliciesV2APIGetClusterPoliciesWithResponse(gomock.Any(), clusterID).
		Return(&cluster_autoscaler_v2.PoliciesV2APIGetClusterPoliciesResponse{
			HTTPResponse: okHTTPResponse(),
			JSON200:      apiPolicies,
		}, nil)

	r := newAutoscalerPoliciesResourceWithMock(mockClient)
	schemaResp := autoscalerPoliciesTestSchema(t, r)

	// Mirrors the framework's create-time plan value for an Optional+Computed
	// attribute without a default: unknown, not null.
	planModel := testAutoscalerPoliciesPlanModel(clusterID)
	planModel.SoftZonalTopologySpreadingEnabled = types.BoolUnknown()

	req := resource.CreateRequest{
		Plan: tfsdk.Plan{
			Raw:    autoscalerPoliciesPlanValue(t, schemaResp, planModel),
			Schema: schemaResp.Schema,
		},
	}
	resp := resource.CreateResponse{
		State: tfsdk.State{
			Raw:    autoscalerPoliciesNullValue(t, schemaResp),
			Schema: schemaResp.Schema,
		},
	}

	r.Create(context.Background(), req, &resp)

	require.False(t, resp.Diagnostics.HasError(), "create diagnostics: %v", resp.Diagnostics)

	// The version is fetched from the API on create since the policies
	// already exist, and is included in the PUT for optimistic locking.
	require.NotNil(t, capturedBody.Version)
	require.Equal(t, "v5", *capturedBody.Version)

	// soft_zonal_topology_spreading_enabled is unconfigured; it must stay out of the payload.
	require.Nil(t, capturedBody.SoftZonalTopologySpreadingEnabled)

	// Field-level expand and flatten coverage lives in the policiesFromModel
	// and Read tests; this asserts the create plumbing.
	var state autoscalerPoliciesModel
	stateDiags := resp.State.Get(context.Background(), &state)
	require.False(t, stateDiags.HasError(), "state decode diagnostics: %v", stateDiags)

	require.Equal(t, clusterID, state.ID.ValueString())
	require.Equal(t, clusterID, state.ClusterID.ValueString())
	require.Equal(t, "v5", state.Version.ValueString())
	require.Len(t, state.ClusterLimits, 1)
	require.Len(t, state.NodeDownscaler, 1)
	require.Len(t, state.UnschedulablePods, 1)

	// The server materializes its default (false) even though the payload
	// omitted the field.
	require.False(t, state.SoftZonalTopologySpreadingEnabled.IsNull())
	require.False(t, state.SoftZonalTopologySpreadingEnabled.ValueBool())
}

func TestResourceAutoscalerPolicies_Create_NoExistingPolicies(t *testing.T) {
	t.Parallel()

	clusterID := autoscalerPoliciesTestClusterID

	mockClient := mock.NewMockClientWithResponsesInterface(gomock.NewController(t))
	mockClient.EXPECT().
		PoliciesV2APIGetClusterPoliciesWithResponse(gomock.Any(), clusterID).
		Times(1).
		Return(&cluster_autoscaler_v2.PoliciesV2APIGetClusterPoliciesResponse{
			HTTPResponse: notFoundHTTPResponse(),
		}, nil)
	capturedBody := expectUpdateCapture(t, mockClient, testAutoscalerPoliciesV2())

	r := newAutoscalerPoliciesResourceWithMock(mockClient)

	plan := &autoscalerPoliciesModel{
		ClusterID: types.StringValue(clusterID),
		Enabled:   types.BoolValue(true),
	}
	policies, diags := r.upsert(context.Background(), clusterID, plan)

	require.New(t).False(diags.HasError())
	// No existing policies: no version to lock on, the PUT omits it.
	require.Nil(t, capturedBody.Version)
	require.NotNil(t, policies)
	require.Equal(t, "v5", *policies.Version)
}

func TestResourceAutoscalerPolicies_Update(t *testing.T) {
	t.Parallel()

	clusterID := autoscalerPoliciesTestClusterID

	mockClient := mock.NewMockClientWithResponsesInterface(gomock.NewController(t))
	capturedBody := expectUpdateCapture(t, mockClient, testAutoscalerPoliciesV2())

	r := newAutoscalerPoliciesResourceWithMock(mockClient)

	plan := autoscalerPoliciesModel{
		ClusterID:  types.StringValue(clusterID),
		Enabled:    types.BoolValue(true),
		ScopedMode: types.BoolValue(false),
		Version:    types.StringValue("v5"),
	}
	policies, diags := r.upsert(context.Background(), clusterID, &plan)

	require.New(t).False(diags.HasError())
	// The version from the plan must be sent for optimistic locking on updates.
	require.NotNil(t, capturedBody.Version)
	require.Equal(t, "v5", *capturedBody.Version)
	require.NotNil(t, policies)
	require.NotNil(t, policies.Version)
	require.Equal(t, "v5", *policies.Version)
}

func TestResourceAutoscalerPolicies_Update_UsesStateVersion(t *testing.T) {
	t.Parallel()

	clusterID := autoscalerPoliciesTestClusterID

	mockClient := mock.NewMockClientWithResponsesInterface(gomock.NewController(t))
	capturedBody := expectUpdateCapture(t, mockClient, testAutoscalerPoliciesV2())

	r := newAutoscalerPoliciesResourceWithMock(mockClient)
	schemaResp := autoscalerPoliciesTestSchema(t, r)

	// Plan carries an unknown version (it changes on every write); the prior
	// state holds "v5", which must be used for optimistic locking.
	planModel := testAutoscalerPoliciesPlanModel(clusterID)
	planModel.ID = types.StringValue(clusterID)

	stateModel := testAutoscalerPoliciesPlanModel(clusterID)
	stateModel.ID = types.StringValue(clusterID)
	stateModel.Version = types.StringValue("v5")

	req := resource.UpdateRequest{
		Plan: tfsdk.Plan{
			Raw:    autoscalerPoliciesPlanValue(t, schemaResp, planModel),
			Schema: schemaResp.Schema,
		},
		State: tfsdk.State{
			Raw:    autoscalerPoliciesPlanValue(t, schemaResp, stateModel),
			Schema: schemaResp.Schema,
		},
	}
	resp := resource.UpdateResponse{
		State: tfsdk.State{
			Raw:    autoscalerPoliciesNullValue(t, schemaResp),
			Schema: schemaResp.Schema,
		},
	}

	r.Update(context.Background(), req, &resp)

	require.False(t, resp.Diagnostics.HasError(), "update diagnostics: %v", resp.Diagnostics)
	require.NotNil(t, capturedBody.Version)
	require.Equal(t, "v5", *capturedBody.Version)

	var state autoscalerPoliciesModel
	stateDiags := resp.State.Get(context.Background(), &state)
	require.False(t, stateDiags.HasError(), "state decode diagnostics: %v", stateDiags)
	require.Equal(t, "v5", state.Version.ValueString())
}

func TestResourceAutoscalerPolicies_Read(t *testing.T) {
	t.Parallel()

	clusterID := autoscalerPoliciesTestClusterID

	mockClient := mock.NewMockClientWithResponsesInterface(gomock.NewController(t))
	mockClient.EXPECT().
		PoliciesV2APIGetClusterPoliciesWithResponse(gomock.Any(), clusterID).
		Return(&cluster_autoscaler_v2.PoliciesV2APIGetClusterPoliciesResponse{
			HTTPResponse: okHTTPResponse(),
			JSON200:      testAutoscalerPoliciesV2(),
		}, nil)

	r := newAutoscalerPoliciesResourceWithMock(mockClient)

	policies, found, diags := r.readPolicies(context.Background(), clusterID)
	require.New(t).False(diags.HasError())
	require.True(t, found)

	prior := autoscalerPoliciesModel{
		ID:                types.StringValue(clusterID),
		ClusterID:         types.StringValue(clusterID),
		Enabled:           types.BoolValue(true),
		ScopedMode:        types.BoolValue(true),
		ClusterLimits:     testClusterLimits(true, 100, 50), // declared with placeholder values
		NodeDownscaler:    testNodeDownscaler(true, "placeholder"),
		UnschedulablePods: testUnschedulablePods(true, true, true),
	}
	state := refreshedState(clusterID, policies, prior)
	require.Equal(t, clusterID, state.ID.ValueString())
	require.Equal(t, clusterID, state.ClusterID.ValueString())
	require.True(t, state.Enabled.ValueBool())
	require.True(t, state.ScopedMode.ValueBool())
	require.Equal(t, "v5", state.Version.ValueString())

	require.Len(t, state.ClusterLimits, 1)
	require.True(t, state.ClusterLimits[0].Enabled.ValueBool())
	require.Len(t, state.ClusterLimits[0].Cpu, 1)
	require.Equal(t, int64(16), state.ClusterLimits[0].Cpu[0].MaxCores.ValueInt64())
	require.Equal(t, int64(2), state.ClusterLimits[0].Cpu[0].MinCores.ValueInt64())

	require.Len(t, state.NodeDownscaler, 1)
	require.True(t, state.NodeDownscaler[0].EmptyNodesEnabled.ValueBool())
	require.Equal(t, "3m", state.NodeDownscaler[0].EmptyNodesDelay.ValueString())

	require.Len(t, state.UnschedulablePods, 1)
	require.True(t, state.UnschedulablePods[0].Enabled.ValueBool())
	require.True(t, state.UnschedulablePods[0].PartialTemplateMatchingEnabled.ValueBool())
	require.Len(t, state.UnschedulablePods[0].PodPinner, 1)
	require.True(t, state.UnschedulablePods[0].PodPinner[0].Enabled.ValueBool())
}

func TestResourceAutoscalerPolicies_Read_NotFound(t *testing.T) {
	t.Parallel()

	clusterID := autoscalerPoliciesTestClusterID

	mockClient := mock.NewMockClientWithResponsesInterface(gomock.NewController(t))
	mockClient.EXPECT().
		PoliciesV2APIGetClusterPoliciesWithResponse(gomock.Any(), clusterID).
		Return(&cluster_autoscaler_v2.PoliciesV2APIGetClusterPoliciesResponse{
			HTTPResponse: notFoundHTTPResponse(),
		}, nil)

	r := newAutoscalerPoliciesResourceWithMock(mockClient)

	_, found, diags := r.readPolicies(context.Background(), clusterID)

	require.New(t).False(diags.HasError())
	require.False(t, found)
}

func TestResourceAutoscalerPolicies_Read_NilNestedFields(t *testing.T) {
	t.Parallel()

	// Sections the API omits or returns empty flatten to nil slices; a
	// section serialized without its fields decodes all-nil.
	tests := map[string]*cluster_autoscaler_v2.PoliciesV2{
		"no sections": {},
		"all-nil section fields": {
			ClusterLimits:     &cluster_autoscaler_v2.ClusterLimitsPolicy{},
			NodeDownscaler:    &cluster_autoscaler_v2.NodeDownscalerPolicy{},
			UnschedulablePods: &cluster_autoscaler_v2.UnschedulablePodsPolicy{},
		},
	}

	var emptySection cluster_autoscaler_v2.PoliciesV2
	require.NoError(t, json.Unmarshal([]byte(`{"unschedulablePods":{}}`), &emptySection))
	tests["empty serialized section"] = &emptySection

	r := newAutoscalerPoliciesResourceWithMock(nil)

	for name, policies := range tests {
		t.Run(name, func(t *testing.T) {
			state := r.policiesToModel(autoscalerPoliciesTestClusterID, policies)

			// Top-level bools are concrete values, not null, to prevent drift.
			require.False(t, state.Enabled.ValueBool())
			require.False(t, state.ScopedMode.ValueBool())
			require.Empty(t, state.ClusterLimits)
			require.Empty(t, state.NodeDownscaler)
			require.Empty(t, state.UnschedulablePods)
		})
	}
}

func TestResourceAutoscalerPolicies_Read_MissingClusterID(t *testing.T) {
	t.Parallel()

	r := newAutoscalerPoliciesResourceWithMock(nil)
	schemaResp := autoscalerPoliciesTestSchema(t, r)

	// A state with neither cluster_id nor id is corrupt: the read must
	// surface an error instead of silently doing nothing.
	req := resource.ReadRequest{
		State: tfsdk.State{
			Raw:    autoscalerPoliciesNullValue(t, schemaResp),
			Schema: schemaResp.Schema,
		},
	}
	resp := resource.ReadResponse{
		State: tfsdk.State{
			Raw:    autoscalerPoliciesNullValue(t, schemaResp),
			Schema: schemaResp.Schema,
		},
	}

	r.Read(context.Background(), req, &resp)

	require.True(t, resp.Diagnostics.HasError())
}

func TestResourceAutoscalerPolicies_Read_UnschedulablePodsPartialMatchingOmitted(t *testing.T) {
	t.Parallel()

	// Server returns unschedulable_pods with only `enabled` set; the prior
	// state declared the section but left `partial_template_matching_enabled`
	// and `pod_pinner` unset. The refresh filters per-field, so the unset
	// fields stay at their declared null values (which the framework then
	// plans as the schema default on the next apply).
	policies := &cluster_autoscaler_v2.PoliciesV2{
		UnschedulablePods: &cluster_autoscaler_v2.UnschedulablePodsPolicy{
			Enabled: lo.ToPtr(true),
		},
	}
	prior := autoscalerPoliciesModel{
		ID: types.StringValue(autoscalerPoliciesTestClusterID),
		UnschedulablePods: []unschedulablePodsModel{{
			Enabled:                        types.BoolValue(true),
			PartialTemplateMatchingEnabled: types.BoolNull(),
			PodPinner:                      nil, // omitted in prior — should not appear
		}},
	}

	state := refreshedState(autoscalerPoliciesTestClusterID, policies, prior)

	require.Len(t, state.UnschedulablePods, 1)
	require.True(t, state.UnschedulablePods[0].Enabled.ValueBool())
	// API omitted the field: state stays null so an omitted configuration
	// adopts the stored value without drift.
	require.True(t, state.UnschedulablePods[0].PartialTemplateMatchingEnabled.IsNull())
	// pod_pinner was not in the prior either: should stay absent.
	require.Empty(t, state.UnschedulablePods[0].PodPinner)
}

func TestResourceAutoscalerPolicies_Read_MaterializedDefaults(t *testing.T) {
	t.Parallel()

	policies := &cluster_autoscaler_v2.PoliciesV2{
		Enabled:    lo.ToPtr(true),
		ScopedMode: lo.ToPtr(false),
		Version:    lo.ToPtr("v7"),
		ClusterLimits: &cluster_autoscaler_v2.ClusterLimitsPolicy{
			Enabled: lo.ToPtr(false),
			Cpu: &cluster_autoscaler_v2.ClusterLimitsCpu{
				MinCores: lo.ToPtr(int32(1)),
				MaxCores: 100,
			},
		},
		NodeDownscaler: &cluster_autoscaler_v2.NodeDownscalerPolicy{
			EmptyNodesEnabled: lo.ToPtr(false),
			EmptyNodesDelay:   lo.ToPtr("5m0s"),
		},
		UnschedulablePods: &cluster_autoscaler_v2.UnschedulablePodsPolicy{
			Enabled:                        lo.ToPtr(false),
			PartialTemplateMatchingEnabled: lo.ToPtr(false),
			PodPinner:                      &cluster_autoscaler_v2.PodPinner{Enabled: lo.ToPtr(false)},
		},
	}
	prior := autoscalerPoliciesModel{
		ID: types.StringValue(autoscalerPoliciesTestClusterID),
		// Declare every section so the refresh adopts the response values
		// for the fields the user is managing.
		ClusterLimits:     testClusterLimits(true, 0, 0),
		NodeDownscaler:    testNodeDownscaler(true, ""),
		UnschedulablePods: testUnschedulablePods(true, true, true),
	}

	state := refreshedState(autoscalerPoliciesTestClusterID, policies, prior)

	require.True(t, state.Enabled.ValueBool())

	require.Len(t, state.ClusterLimits, 1)
	require.False(t, state.ClusterLimits[0].Enabled.ValueBool())
	require.Len(t, state.ClusterLimits[0].Cpu, 1)
	require.Equal(t, int64(1), state.ClusterLimits[0].Cpu[0].MinCores.ValueInt64())
	require.Equal(t, int64(100), state.ClusterLimits[0].Cpu[0].MaxCores.ValueInt64())

	require.Len(t, state.NodeDownscaler, 1)
	require.Equal(t, "5m0s", state.NodeDownscaler[0].EmptyNodesDelay.ValueString())

	require.Len(t, state.UnschedulablePods, 1)
	require.False(t, state.UnschedulablePods[0].Enabled.ValueBool())
	require.Len(t, state.UnschedulablePods[0].PodPinner, 1)
}

func TestResourceAutoscalerPolicies_Delete(t *testing.T) {
	t.Parallel()

	r := newAutoscalerPoliciesResourceWithMock(nil)
	schemaResp := autoscalerPoliciesTestSchema(t, r)

	resp := resource.DeleteResponse{
		State: tfsdk.State{
			Raw:    autoscalerPoliciesNullValue(t, schemaResp),
			Schema: schemaResp.Schema,
		},
	}

	r.Delete(context.Background(), resource.DeleteRequest{}, &resp)

	require.New(t).False(resp.Diagnostics.HasError())
}

func TestResourceAutoscalerPolicies_Import(t *testing.T) {
	t.Parallel()

	clusterID := autoscalerPoliciesTestClusterID

	r := newAutoscalerPoliciesResourceWithMock(nil)
	schemaResp := autoscalerPoliciesTestSchema(t, r)

	req := resource.ImportStateRequest{ID: clusterID}
	resp := resource.ImportStateResponse{
		State: tfsdk.State{
			Raw:    autoscalerPoliciesNullValue(t, schemaResp),
			Schema: schemaResp.Schema,
		},
	}

	r.ImportState(context.Background(), req, &resp)

	require.False(t, resp.Diagnostics.HasError(), "import diagnostics: %v", resp.Diagnostics)

	var state autoscalerPoliciesModel
	stateDiags := resp.State.Get(context.Background(), &state)
	require.False(t, stateDiags.HasError(), "state decode diagnostics: %v", stateDiags)
	require.Equal(t, clusterID, state.ID.ValueString())
}

func TestResourceAutoscalerPolicies_policiesFromModel(t *testing.T) {
	t.Parallel()

	model := &autoscalerPoliciesModel{
		ClusterID:         types.StringValue(autoscalerPoliciesTestClusterID),
		Enabled:           types.BoolValue(true),
		ScopedMode:        types.BoolValue(false),
		Version:           types.StringValue("v5"),
		ClusterLimits:     testClusterLimits(true, 16, 2),
		NodeDownscaler:    testNodeDownscaler(true, "3m"),
		UnschedulablePods: testUnschedulablePods(true, true, true),
	}

	policies := policiesFromModel(model)

	r := require.New(t)
	r.NotNil(policies)
	r.NotNil(policies.Enabled)
	r.True(*policies.Enabled)
	r.NotNil(policies.ScopedMode)
	r.False(*policies.ScopedMode)
	r.NotNil(policies.Version)
	r.Equal("v5", *policies.Version)
	r.NotNil(policies.ClusterLimits)
	r.NotNil(policies.ClusterLimits.Enabled)
	r.True(*policies.ClusterLimits.Enabled)
	r.NotNil(policies.ClusterLimits.Cpu)
	r.EqualValues(16, policies.ClusterLimits.Cpu.MaxCores)
	r.NotNil(policies.ClusterLimits.Cpu.MinCores)
	r.EqualValues(2, *policies.ClusterLimits.Cpu.MinCores)
	r.NotNil(policies.NodeDownscaler)
	r.NotNil(policies.NodeDownscaler.EmptyNodesDelay)
	r.Equal("3m", *policies.NodeDownscaler.EmptyNodesDelay)
	r.True(*policies.NodeDownscaler.EmptyNodesEnabled)
	r.NotNil(policies.UnschedulablePods)
	r.True(*policies.UnschedulablePods.Enabled)
	r.True(*policies.UnschedulablePods.PartialTemplateMatchingEnabled)
	r.NotNil(policies.UnschedulablePods.PodPinner)
	r.True(*policies.UnschedulablePods.PodPinner.Enabled)
}

func TestResourceAutoscalerPolicies_policiesFromModel_NilSections(t *testing.T) {
	t.Parallel()

	// A model with no sections omits them from the payload: the server
	// merge keeps the stored value.
	model := &autoscalerPoliciesModel{
		ClusterID: types.StringValue(autoscalerPoliciesTestClusterID),
	}

	policies := policiesFromModel(model)

	r := require.New(t)
	r.NotNil(policies)
	r.Nil(policies.Enabled)
	r.Nil(policies.ScopedMode)
	r.Nil(policies.Version)
	r.Nil(policies.ClusterLimits)
	r.Nil(policies.NodeDownscaler)
	r.Nil(policies.UnschedulablePods)
}

func TestResourceAutoscalerPolicies_policiesFromModel_SectionWithNullFields(t *testing.T) {
	t.Parallel()

	// Fields the configuration omits are not sent: the server merge keeps
	// the stored value.
	model := &autoscalerPoliciesModel{
		ClusterID: types.StringValue(autoscalerPoliciesTestClusterID),
		NodeDownscaler: []nodeDownscalerModel{{
			EmptyNodesEnabled: types.BoolValue(true),
			EmptyNodesDelay:   types.StringNull(),
		}},
	}

	policies := policiesFromModel(model)

	r := require.New(t)
	r.NotNil(policies.NodeDownscaler)
	r.NotNil(policies.NodeDownscaler.EmptyNodesEnabled)
	r.True(*policies.NodeDownscaler.EmptyNodesEnabled)
	r.Nil(policies.NodeDownscaler.EmptyNodesDelay)
}

// Omitted API values default to false on refresh and post-apply paths so
// the Optional+Computed attribute does not recur as an unknown plan value.
func TestResourceAutoscalerPolicies_Read_SoftZonalTopologySpreadingOmitted(t *testing.T) {
	t.Parallel()

	clusterID := autoscalerPoliciesTestClusterID

	tests := []struct {
		name       string
		inResponse *bool
	}{
		{name: "omitted in response", inResponse: nil},
		{name: "true in response", inResponse: lo.ToPtr(true)},
		{name: "false in response", inResponse: lo.ToPtr(false)},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			policies := &cluster_autoscaler_v2.PoliciesV2{
				Enabled:                           lo.ToPtr(true),
				SoftZonalTopologySpreadingEnabled: tt.inResponse,
				Version:                           lo.ToPtr("v5"),
			}

			prior := autoscalerPoliciesModel{
				ID:        types.StringValue(clusterID),
				ClusterID: types.StringValue(clusterID),
				Enabled:   types.BoolValue(true),
			}
			refreshed := refreshedState(clusterID, policies, prior)
			stateAfterWrite := stateFromResponse(clusterID, policies, autoscalerPoliciesModel{})

			r := require.New(t)
			if tt.inResponse == nil {
				r.False(refreshed.SoftZonalTopologySpreadingEnabled.IsNull())
				r.False(refreshed.SoftZonalTopologySpreadingEnabled.ValueBool())
				r.False(stateAfterWrite.SoftZonalTopologySpreadingEnabled.IsNull())
				r.False(stateAfterWrite.SoftZonalTopologySpreadingEnabled.ValueBool())
				return
			}
			r.False(refreshed.SoftZonalTopologySpreadingEnabled.IsNull())
			r.Equal(*tt.inResponse, refreshed.SoftZonalTopologySpreadingEnabled.ValueBool())
			r.False(stateAfterWrite.SoftZonalTopologySpreadingEnabled.IsNull())
			r.Equal(*tt.inResponse, stateAfterWrite.SoftZonalTopologySpreadingEnabled.ValueBool())
		})
	}
}

// Soft zonal topology spreading update behaviors: the configured value
// lands in the payload and state, and the persistence guard holds.
func TestResourceAutoscalerPolicies_Update_SoftZonalTopologySpreading(t *testing.T) {
	t.Parallel()

	clusterID := autoscalerPoliciesTestClusterID

	t.Run("persistence guard", func(t *testing.T) {
		tests := []struct {
			name         string
			updateResp   *cluster_autoscaler_v2.PoliciesV2
			readBackResp *cluster_autoscaler_v2.PoliciesV2
			expectErr    bool
		}{
			{
				// The update response omits the field; the read-back confirms
				// the sent value while deliberately differing in the
				// PATCH-authoritative fields so whole-response substitution
				// fails the assertions below.
				name: "read-back confirms an omitted response",
				updateResp: func() *cluster_autoscaler_v2.PoliciesV2 {
					resp := testAutoscalerPoliciesV2()
					resp.SoftZonalTopologySpreadingEnabled = nil // pre-deploy backends omit the field
					return resp
				}(),
				readBackResp: func() *cluster_autoscaler_v2.PoliciesV2 {
					resp := testAutoscalerPoliciesV2()
					resp.Enabled = lo.ToPtr(false)
					resp.Version = lo.ToPtr("v99")
					resp.SoftZonalTopologySpreadingEnabled = lo.ToPtr(true)
					return resp
				}(),
			},
			{
				// The update response disagrees (false vs the sent true) and
				// the read-back omits the field entirely.
				name:       "read-back that omits or disagrees fails the apply",
				updateResp: testAutoscalerPoliciesV2(),
				readBackResp: func() *cluster_autoscaler_v2.PoliciesV2 {
					resp := testAutoscalerPoliciesV2()
					resp.SoftZonalTopologySpreadingEnabled = nil
					return resp
				}(),
				expectErr: true,
			},
		}

		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				mockClient := mock.NewMockClientWithResponsesInterface(gomock.NewController(t))
				capturedBody := expectUpdateCapture(t, mockClient, tt.updateResp)
				mockClient.EXPECT().
					PoliciesV2APIGetClusterPoliciesWithResponse(gomock.Any(), clusterID).
					Return(&cluster_autoscaler_v2.PoliciesV2APIGetClusterPoliciesResponse{
						HTTPResponse: okHTTPResponse(),
						JSON200:      tt.readBackResp,
					}, nil)

				r := newAutoscalerPoliciesResourceWithMock(mockClient)

				plan := autoscalerPoliciesModel{
					ClusterID:                         types.StringValue(clusterID),
					Enabled:                           types.BoolValue(true),
					SoftZonalTopologySpreadingEnabled: types.BoolValue(true),
					Version:                           types.StringValue("v5"),
				}
				policies, diags := r.upsert(context.Background(), clusterID, &plan)

				req := require.New(t)
				req.NotNil(capturedBody.SoftZonalTopologySpreadingEnabled)

				if !tt.expectErr {
					req.False(diags.HasError())
					req.NotNil(policies.SoftZonalTopologySpreadingEnabled)
					req.True(*policies.SoftZonalTopologySpreadingEnabled)
					// Only the guarded field is adopted from the read-back.
					req.True(*policies.Enabled)
					req.Equal("v5", *policies.Version)
					return
				}

				req.True(diags.HasError())
				persisted := false
				for _, d := range diags.Errors() {
					if d.Summary() == "Failed to update autoscaler policies" && strings.Contains(d.Detail(), "soft_zonal_topology_spreading_enabled") {
						persisted = true
					}
				}
				req.True(persisted, "expected a diagnostic naming soft_zonal_topology_spreading_enabled, got: %v", diags.Errors())
			})
		}
	})

	t.Run("config omits the attribute", func(t *testing.T) {
		mockClient := mock.NewMockClientWithResponsesInterface(gomock.NewController(t))
		stored := testAutoscalerPoliciesV2()
		stored.SoftZonalTopologySpreadingEnabled = lo.ToPtr(true)
		capturedBody := expectUpdateCapture(t, mockClient, stored)

		r := newAutoscalerPoliciesResourceWithMock(mockClient)
		schemaResp := autoscalerPoliciesTestSchema(t, r)

		// UseStateForUnknown mirrors the real update plan shape: the config
		// omits the attribute, the prior state holds the stored value.
		planModel := testAutoscalerPoliciesPlanModel(clusterID)
		planModel.ID = types.StringValue(clusterID)
		planModel.Version = types.StringValue("v5")
		planModel.SoftZonalTopologySpreadingEnabled = types.BoolValue(true)

		configModel := testAutoscalerPoliciesPlanModel(clusterID)
		configModel.ID = types.StringValue(clusterID)
		configModel.Version = types.StringValue("v5")
		configModel.SoftZonalTopologySpreadingEnabled = types.BoolNull()

		updateReq := resource.UpdateRequest{
			Config: tfsdk.Config{Raw: autoscalerPoliciesPlanValue(t, schemaResp, configModel), Schema: schemaResp.Schema},
			Plan:   tfsdk.Plan{Raw: autoscalerPoliciesPlanValue(t, schemaResp, planModel), Schema: schemaResp.Schema},
			State:  tfsdk.State{Raw: autoscalerPoliciesPlanValue(t, schemaResp, planModel), Schema: schemaResp.Schema},
		}
		resp := resource.UpdateResponse{
			State: tfsdk.State{Raw: autoscalerPoliciesNullValue(t, schemaResp), Schema: schemaResp.Schema},
		}

		r.Update(context.Background(), updateReq, &resp)

		req := require.New(t)
		req.False(resp.Diagnostics.HasError(), "update diagnostics: %v", resp.Diagnostics)
		req.Nil(capturedBody.SoftZonalTopologySpreadingEnabled)
	})

	t.Run("config sets the attribute", func(t *testing.T) {
		mockClient := mock.NewMockClientWithResponsesInterface(gomock.NewController(t))
		stored := testAutoscalerPoliciesV2()
		stored.SoftZonalTopologySpreadingEnabled = lo.ToPtr(true)
		capturedBody := expectUpdateCapture(t, mockClient, stored)

		r := newAutoscalerPoliciesResourceWithMock(mockClient)
		schemaResp := autoscalerPoliciesTestSchema(t, r)

		planModel := testAutoscalerPoliciesPlanModel(clusterID)
		planModel.ID = types.StringValue(clusterID)
		planModel.Version = types.StringValue("v5")
		planModel.SoftZonalTopologySpreadingEnabled = types.BoolValue(true)

		configModel := testAutoscalerPoliciesPlanModel(clusterID)
		configModel.ID = types.StringValue(clusterID)
		configModel.Version = types.StringValue("v5")
		configModel.SoftZonalTopologySpreadingEnabled = types.BoolValue(true)

		updateReq := resource.UpdateRequest{
			Config: tfsdk.Config{Raw: autoscalerPoliciesPlanValue(t, schemaResp, configModel), Schema: schemaResp.Schema},
			Plan:   tfsdk.Plan{Raw: autoscalerPoliciesPlanValue(t, schemaResp, planModel), Schema: schemaResp.Schema},
			State:  tfsdk.State{Raw: autoscalerPoliciesPlanValue(t, schemaResp, planModel), Schema: schemaResp.Schema},
		}
		resp := resource.UpdateResponse{
			State: tfsdk.State{Raw: autoscalerPoliciesNullValue(t, schemaResp), Schema: schemaResp.Schema},
		}

		r.Update(context.Background(), updateReq, &resp)

		req := require.New(t)
		req.False(resp.Diagnostics.HasError(), "update diagnostics: %v", resp.Diagnostics)
		req.NotNil(capturedBody.SoftZonalTopologySpreadingEnabled)
		req.True(*capturedBody.SoftZonalTopologySpreadingEnabled)

		var state autoscalerPoliciesModel
		stateDiags := resp.State.Get(context.Background(), &state)
		req.False(stateDiags.HasError(), "state decode diagnostics: %v", stateDiags)
		// The configured value lands in state.
		req.False(state.SoftZonalTopologySpreadingEnabled.IsNull())
		req.True(state.SoftZonalTopologySpreadingEnabled.ValueBool())
	})
}

// Hand-patched pending regeneration; pin the wire key so a regen that
// renames or drops the field fails here first.
func TestPoliciesV2_SoftZonalTopologySpreadingWireKey(t *testing.T) {
	tests := []struct {
		name     string
		value    *bool
		expected string
	}{
		{name: "true marshals under the wire key", value: lo.ToPtr(true), expected: `{"softZonalTopologySpreadingEnabled":true}`},
		{name: "false marshals under the wire key", value: lo.ToPtr(false), expected: `{"softZonalTopologySpreadingEnabled":false}`},
		{name: "absent stays out of the payload", value: nil},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			payload, err := json.Marshal(cluster_autoscaler_v2.PoliciesV2{SoftZonalTopologySpreadingEnabled: tt.value})

			r := require.New(t)
			r.NoError(err)
			if tt.expected == "" {
				r.NotContains(string(payload), "softZonalTopologySpreadingEnabled")
				return
			}
			r.JSONEq(tt.expected, string(payload))
		})
	}
}

// autoscalerPoliciesNestedAttr returns the attribute at blocks.../attr.
func autoscalerPoliciesNestedAttr(t *testing.T, path ...string) schema.Attribute {
	t.Helper()

	schemaResp := autoscalerPoliciesTestSchema(t, newAutoscalerPoliciesResource())
	blocks := schemaResp.Schema.Blocks
	var obj schema.NestedBlockObject
	for _, name := range path[:len(path)-1] {
		block, ok := blocks[name].(schema.ListNestedBlock)
		require.True(t, ok, "%s must be a list nested block", name)
		obj = block.NestedObject
		blocks = obj.Blocks
	}
	attr, ok := obj.Attributes[path[len(path)-1]]
	require.True(t, ok, "%v must be declared", path)
	return attr
}

// The API requires max_cores; without it the provider sends 0 and the apply fails.
func TestResourceAutoscalerPolicies_Schema_CPUMaxCoresRequired(t *testing.T) {
	t.Parallel()

	maxCores := autoscalerPoliciesNestedAttr(t, FieldAutoscalerPoliciesClusterLimits, FieldClusterLimitsCPU, FieldClusterLimitsCPUMaxCores)

	r := require.New(t)
	r.True(maxCores.IsRequired())
	r.False(maxCores.IsComputed())
}

// Values the API rejects or cannot store must fail at plan time.
func TestResourceAutoscalerPolicies_Schema_InnerFieldValidators(t *testing.T) {
	t.Parallel()

	ctx := context.Background()

	minCores := autoscalerPoliciesNestedAttr(t, FieldAutoscalerPoliciesClusterLimits, FieldClusterLimitsCPU, FieldClusterLimitsCPUMinCores).(schema.Int64Attribute)
	for value, wantErr := range map[int64]bool{-1: true, 0: false, 1: false} {
		resp := &validator.Int64Response{}
		for _, v := range minCores.Validators {
			v.ValidateInt64(ctx, validator.Int64Request{ConfigValue: types.Int64Value(value)}, resp)
		}
		require.Equal(t, wantErr, resp.Diagnostics.HasError(), "min_cores = %d", value)
	}

	delay := autoscalerPoliciesNestedAttr(t, FieldAutoscalerPoliciesNodeDownscaler, FieldNodeDownscalerEmptyNodesDelay).(schema.StringAttribute)
	for value, wantErr := range map[string]bool{"300s": false, "0s": false, "5m": true, "300": true, "90.5s": true, "-5s": true} {
		resp := &validator.StringResponse{}
		for _, v := range delay.Validators {
			v.ValidateString(ctx, validator.StringRequest{ConfigValue: types.StringValue(value)}, resp)
		}
		require.Equal(t, wantErr, resp.Diagnostics.HasError(), "empty_nodes_delay = %q", value)
	}
}

// TestResourceAutoscalerPolicies_refreshedState_ObservedAPIResponse pins the
// refresh against a payload observed from the V2 policies endpoint. Prior
// state declares every section so the refresh adopts the response values.
func TestResourceAutoscalerPolicies_refreshedState_ObservedAPIResponse(t *testing.T) {
	t.Parallel()

	// Payload captured from GET /cluster-autoscaler/v2/clusters/{id}/policies.
	body := `{"enabled":true,"unschedulablePods":{"enabled":false,"podPinner":{"enabled":false,"status":"POD_PINNER_STATUS_COMPATIBLE"},"partialTemplateMatchingEnabled":false},"clusterLimits":{"enabled":true,"cpu":{"minCores":0,"maxCores":20}},"nodeDownscaler":{"emptyNodesEnabled":true,"emptyNodesDelay":"300s"},"scopedMode":false,"version":"3"}`

	var policies cluster_autoscaler_v2.PoliciesV2
	require.NoError(t, json.Unmarshal([]byte(body), &policies))

	prior := autoscalerPoliciesModel{
		ID:                types.StringValue(autoscalerPoliciesTestClusterID),
		ClusterLimits:     testClusterLimits(true, 0, 0),
		NodeDownscaler:    testNodeDownscaler(true, ""),
		UnschedulablePods: testUnschedulablePods(true, true, true),
	}
	state := refreshedState(autoscalerPoliciesTestClusterID, &policies, prior)

	require.True(t, state.Enabled.ValueBool())
	require.False(t, state.ScopedMode.ValueBool())
	require.Equal(t, "3", state.Version.ValueString())

	require.Len(t, state.ClusterLimits, 1)
	require.True(t, state.ClusterLimits[0].Enabled.ValueBool())
	require.Len(t, state.ClusterLimits[0].Cpu, 1)
	require.Equal(t, int64(20), state.ClusterLimits[0].Cpu[0].MaxCores.ValueInt64())
	require.Equal(t, int64(0), state.ClusterLimits[0].Cpu[0].MinCores.ValueInt64())

	require.Len(t, state.NodeDownscaler, 1)
	require.True(t, state.NodeDownscaler[0].EmptyNodesEnabled.ValueBool())
	require.Equal(t, "300s", state.NodeDownscaler[0].EmptyNodesDelay.ValueString())

	require.Len(t, state.UnschedulablePods, 1)
	require.False(t, state.UnschedulablePods[0].Enabled.ValueBool())
	require.False(t, state.UnschedulablePods[0].PartialTemplateMatchingEnabled.ValueBool())
	require.Len(t, state.UnschedulablePods[0].PodPinner, 1)
	require.False(t, state.UnschedulablePods[0].PodPinner[0].Enabled.ValueBool())
}

// TestResourceAutoscalerPolicies_ModifyPlan_SettlesVersionWhenConverged: when
// everything but the version matches the state, the version must stay known
// so a converged configuration plans to no changes; when anything else
// changes, the version stays unknown for the apply to report the new value.
func TestResourceAutoscalerPolicies_ModifyPlan_SettlesVersionWhenConverged(t *testing.T) {
	t.Parallel()

	clusterID := autoscalerPoliciesTestClusterID

	r := newAutoscalerPoliciesResourceWithMock(nil)
	schemaResp := autoscalerPoliciesTestSchema(t, r)

	state := testAutoscalerPoliciesPlanModel(clusterID)
	state.ID = types.StringValue(clusterID)
	state.Version = types.StringValue("v5")

	t.Run("settles the version when converged", func(t *testing.T) {
		plan := state
		plan.Version = types.StringUnknown()

		req := resource.ModifyPlanRequest{
			Plan:  tfsdk.Plan{Raw: autoscalerPoliciesPlanValue(t, schemaResp, plan), Schema: schemaResp.Schema},
			State: tfsdk.State{Raw: autoscalerPoliciesPlanValue(t, schemaResp, state), Schema: schemaResp.Schema},
		}
		resp := resource.ModifyPlanResponse{Plan: req.Plan}

		r.ModifyPlan(context.Background(), req, &resp)

		require.False(t, resp.Diagnostics.HasError(), "modify plan diagnostics: %v", resp.Diagnostics)

		var modified autoscalerPoliciesModel
		diags := resp.Plan.Get(context.Background(), &modified)
		require.False(t, diags.HasError(), "plan decode diagnostics: %v", diags)
		require.Equal(t, types.StringValue("v5"), modified.Version)
	})

	t.Run("keeps the version unknown when something changed", func(t *testing.T) {
		plan := state
		plan.Version = types.StringUnknown()
		plan.Enabled = types.BoolValue(false)

		req := resource.ModifyPlanRequest{
			Plan:  tfsdk.Plan{Raw: autoscalerPoliciesPlanValue(t, schemaResp, plan), Schema: schemaResp.Schema},
			State: tfsdk.State{Raw: autoscalerPoliciesPlanValue(t, schemaResp, state), Schema: schemaResp.Schema},
		}
		resp := resource.ModifyPlanResponse{Plan: req.Plan}

		r.ModifyPlan(context.Background(), req, &resp)

		require.False(t, resp.Diagnostics.HasError(), "modify plan diagnostics: %v", resp.Diagnostics)

		var modified autoscalerPoliciesModel
		diags := resp.Plan.Get(context.Background(), &modified)
		require.False(t, diags.HasError(), "plan decode diagnostics: %v", diags)
		require.True(t, modified.Version.IsUnknown())
	})

	t.Run("keeps the version unknown when soft_zonal_topology_spreading_enabled changed", func(t *testing.T) {
		plan := state
		plan.Version = types.StringUnknown()
		plan.SoftZonalTopologySpreadingEnabled = types.BoolValue(true)

		prior := state
		prior.SoftZonalTopologySpreadingEnabled = types.BoolNull()

		req := resource.ModifyPlanRequest{
			Plan:  tfsdk.Plan{Raw: autoscalerPoliciesPlanValue(t, schemaResp, plan), Schema: schemaResp.Schema},
			State: tfsdk.State{Raw: autoscalerPoliciesPlanValue(t, schemaResp, prior), Schema: schemaResp.Schema},
		}
		resp := resource.ModifyPlanResponse{Plan: req.Plan}

		r.ModifyPlan(context.Background(), req, &resp)

		require.False(t, resp.Diagnostics.HasError(), "modify plan diagnostics: %v", resp.Diagnostics)

		var modified autoscalerPoliciesModel
		diags := resp.Plan.Get(context.Background(), &modified)
		require.False(t, diags.HasError(), "plan decode diagnostics: %v", diags)
		require.True(t, modified.Version.IsUnknown())
	})
}

// TestResourceAutoscalerPolicies_PreservesBlocksMissingFromResponse: the API
// response lacks the unschedulable_pods section the configuration declares;
// the section must survive in state on every entry point.
func TestResourceAutoscalerPolicies_PreservesBlocksMissingFromResponse(t *testing.T) {
	t.Parallel()

	clusterID := autoscalerPoliciesTestClusterID

	// Response lacks the unschedulable_pods section.
	responseWithoutSection := &cluster_autoscaler_v2.PoliciesV2{
		Enabled:    lo.ToPtr(true),
		ScopedMode: lo.ToPtr(false),
		Version:    lo.ToPtr("v6"),
		ClusterLimits: &cluster_autoscaler_v2.ClusterLimitsPolicy{
			Enabled: lo.ToPtr(true),
			Cpu:     &cluster_autoscaler_v2.ClusterLimitsCpu{MaxCores: 20, MinCores: lo.ToPtr(int32(0))},
		},
		NodeDownscaler: &cluster_autoscaler_v2.NodeDownscalerPolicy{
			EmptyNodesDelay:   lo.ToPtr("300s"),
			EmptyNodesEnabled: lo.ToPtr(true),
		},
	}

	configuredModel := autoscalerPoliciesModel{
		ClusterID:         types.StringValue(clusterID),
		Enabled:           types.BoolValue(true),
		ScopedMode:        types.BoolValue(false),
		ClusterLimits:     testClusterLimits(true, 20, 0),
		NodeDownscaler:    testNodeDownscaler(true, "300s"),
		UnschedulablePods: []unschedulablePodsModel{{Enabled: types.BoolValue(false), PartialTemplateMatchingEnabled: types.BoolValue(false), PodPinner: nil}},
	}

	assertState := func(t *testing.T, state tfsdk.State) {
		t.Helper()

		var m autoscalerPoliciesModel
		diags := state.Get(context.Background(), &m)
		require.False(t, diags.HasError(), "state decode diagnostics: %v", diags)

		require.Equal(t, "v6", m.Version.ValueString())
		require.Len(t, m.ClusterLimits, 1)
		require.Len(t, m.NodeDownscaler, 1)
		// The unschedulable_pods section survives, carried over verbatim.
		require.Len(t, m.UnschedulablePods, 1)
		require.False(t, m.UnschedulablePods[0].Enabled.ValueBool())
		require.False(t, m.UnschedulablePods[0].PartialTemplateMatchingEnabled.ValueBool())
	}

	t.Run("update", func(t *testing.T) {
		t.Parallel()

		mockClient := mock.NewMockClientWithResponsesInterface(gomock.NewController(t))
		mockClient.EXPECT().
			PoliciesV2APIUpdateClusterPoliciesWithResponse(gomock.Any(), clusterID, gomock.Any()).
			Return(&cluster_autoscaler_v2.PoliciesV2APIUpdateClusterPoliciesResponse{
				HTTPResponse: okHTTPResponse(),
				JSON200:      responseWithoutSection,
			}, nil)

		r := newAutoscalerPoliciesResourceWithMock(mockClient)
		schemaResp := autoscalerPoliciesTestSchema(t, r)

		stateModel := configuredModel
		stateModel.ID = types.StringValue(clusterID)
		stateModel.Version = types.StringValue("v5")

		req := resource.UpdateRequest{
			Plan:  tfsdk.Plan{Raw: autoscalerPoliciesPlanValue(t, schemaResp, configuredModel), Schema: schemaResp.Schema},
			State: tfsdk.State{Raw: autoscalerPoliciesPlanValue(t, schemaResp, stateModel), Schema: schemaResp.Schema},
		}
		resp := resource.UpdateResponse{
			State: tfsdk.State{Raw: autoscalerPoliciesNullValue(t, schemaResp), Schema: schemaResp.Schema},
		}

		r.Update(context.Background(), req, &resp)

		require.False(t, resp.Diagnostics.HasError(), "update diagnostics: %v", resp.Diagnostics)
		assertState(t, resp.State)
	})

	t.Run("create", func(t *testing.T) {
		t.Parallel()

		mockClient := mock.NewMockClientWithResponsesInterface(gomock.NewController(t))
		mockClient.EXPECT().
			PoliciesV2APIGetClusterPoliciesWithResponse(gomock.Any(), clusterID).
			Times(1).
			Return(&cluster_autoscaler_v2.PoliciesV2APIGetClusterPoliciesResponse{
				HTTPResponse: okHTTPResponse(),
				JSON200:      responseWithoutSection,
			}, nil)
		mockClient.EXPECT().
			PoliciesV2APIUpdateClusterPoliciesWithResponse(gomock.Any(), clusterID, gomock.Any()).
			Return(&cluster_autoscaler_v2.PoliciesV2APIUpdateClusterPoliciesResponse{
				HTTPResponse: okHTTPResponse(),
				JSON200:      responseWithoutSection,
			}, nil)

		r := newAutoscalerPoliciesResourceWithMock(mockClient)
		schemaResp := autoscalerPoliciesTestSchema(t, r)

		planModel := configuredModel
		planModel.ID = types.StringNull()

		req := resource.CreateRequest{
			Plan: tfsdk.Plan{Raw: autoscalerPoliciesPlanValue(t, schemaResp, planModel), Schema: schemaResp.Schema},
		}
		resp := resource.CreateResponse{
			State: tfsdk.State{Raw: autoscalerPoliciesNullValue(t, schemaResp), Schema: schemaResp.Schema},
		}

		r.Create(context.Background(), req, &resp)

		require.False(t, resp.Diagnostics.HasError(), "create diagnostics: %v", resp.Diagnostics)
		assertState(t, resp.State)
	})

	t.Run("read", func(t *testing.T) {
		t.Parallel()

		mockClient := mock.NewMockClientWithResponsesInterface(gomock.NewController(t))
		mockClient.EXPECT().
			PoliciesV2APIGetClusterPoliciesWithResponse(gomock.Any(), clusterID).
			Return(&cluster_autoscaler_v2.PoliciesV2APIGetClusterPoliciesResponse{
				HTTPResponse: okHTTPResponse(),
				JSON200:      responseWithoutSection,
			}, nil)

		r := newAutoscalerPoliciesResourceWithMock(mockClient)
		schemaResp := autoscalerPoliciesTestSchema(t, r)

		priorState := configuredModel
		priorState.ID = types.StringValue(clusterID)
		priorState.Version = types.StringValue("v5")

		req := resource.ReadRequest{
			State: tfsdk.State{Raw: autoscalerPoliciesPlanValue(t, schemaResp, priorState), Schema: schemaResp.Schema},
		}
		resp := resource.ReadResponse{
			State: tfsdk.State{Raw: autoscalerPoliciesNullValue(t, schemaResp), Schema: schemaResp.Schema},
		}

		r.Read(context.Background(), req, &resp)

		require.False(t, resp.Diagnostics.HasError(), "read diagnostics: %v", resp.Diagnostics)
		assertState(t, resp.State)
	})
}

// TestResourceAutoscalerPolicies_stateFromResponse pins the post-apply
// state shape: sections come from the plan verbatim (Terraform core enforces
// plan block count == apply result block count), computed attributes come
// from the server response.
func TestResourceAutoscalerPolicies_stateFromResponse(t *testing.T) {
	t.Parallel()

	t.Run("sections mirror the plan verbatim", func(t *testing.T) {
		plan := autoscalerPoliciesModel{
			Enabled:           types.BoolValue(true),
			ScopedMode:        types.BoolValue(false),
			ClusterLimits:     testClusterLimits(true, 100, 0),
			NodeDownscaler:    testNodeDownscaler(true, "120s"),
			UnschedulablePods: testUnschedulablePods(true, false, false),
		}
		response := testAutoscalerPoliciesV2()

		got := stateFromResponse(autoscalerPoliciesTestClusterID, response, plan)

		require.Equal(t, plan.ClusterLimits, got.ClusterLimits)
		require.Equal(t, plan.NodeDownscaler, got.NodeDownscaler)
		require.Equal(t, plan.UnschedulablePods, got.UnschedulablePods)
		// Computed attributes come from the response.
		require.Equal(t, autoscalerPoliciesTestClusterID, got.ID.ValueString())
		require.Equal(t, autoscalerPoliciesTestClusterID, got.ClusterID.ValueString())
		require.Equal(t, "v5", got.Version.ValueString())
		require.True(t, got.Enabled.ValueBool())
	})

	t.Run("omitted sections stay absent regardless of response", func(t *testing.T) {
		plan := autoscalerPoliciesModel{Enabled: types.BoolValue(true)}
		response := testAutoscalerPoliciesV2() // server materializes every section

		got := stateFromResponse(autoscalerPoliciesTestClusterID, response, plan)

		require.Empty(t, got.ClusterLimits)
		require.Empty(t, got.NodeDownscaler)
		require.Empty(t, got.UnschedulablePods)
	})
}

// TestResourceAutoscalerPolicies_refreshedState pins the post-Read state
// shape: the always-materialized server response is filtered against the
// prior state's declared shape so server defaults don't leak in for
// unmanaged sections.
func TestResourceAutoscalerPolicies_refreshedState(t *testing.T) {
	t.Parallel()

	t.Run("undeclared sections are dropped from the materialized response", func(t *testing.T) {
		prior := autoscalerPoliciesModel{
			Enabled: types.BoolValue(true),
		}
		response := testAutoscalerPoliciesV2() // materializes all three

		got := refreshedState(autoscalerPoliciesTestClusterID, response, prior)

		require.Empty(t, got.ClusterLimits)
		require.Empty(t, got.NodeDownscaler)
		require.Empty(t, got.UnschedulablePods)
	})

	t.Run("declared section adopts response values", func(t *testing.T) {
		prior := autoscalerPoliciesModel{
			ClusterLimits: testClusterLimits(true, 100, 5), // declared with min_cores=5
		}
		// Server responds with min_cores=10, simulating server-side drift.
		response := &cluster_autoscaler_v2.PoliciesV2{
			Version: lo.ToPtr("v5"),
			ClusterLimits: &cluster_autoscaler_v2.ClusterLimitsPolicy{
				Enabled: lo.ToPtr(true),
				Cpu: &cluster_autoscaler_v2.ClusterLimitsCpu{
					MaxCores: 100,
					MinCores: lo.ToPtr(int32(10)),
				},
			},
		}

		got := refreshedState(autoscalerPoliciesTestClusterID, response, prior)

		require.Len(t, got.ClusterLimits, 1)
		require.Equal(t, int64(10), got.ClusterLimits[0].Cpu[0].MinCores.ValueInt64())
		require.Empty(t, got.NodeDownscaler)
		require.Empty(t, got.UnschedulablePods)
	})

	t.Run("sparse response: declared section missing from response carries over", func(t *testing.T) {
		prior := autoscalerPoliciesModel{
			ClusterLimits: testClusterLimits(true, 100, 5),
		}
		// Server returns only a non-section field.
		response := &cluster_autoscaler_v2.PoliciesV2{
			Version: lo.ToPtr("v5"),
		}

		got := refreshedState(autoscalerPoliciesTestClusterID, response, prior)

		require.Len(t, got.ClusterLimits, 1)
		require.Equal(t, prior.ClusterLimits, got.ClusterLimits)
	})

	t.Run("nested pod_pinner declared, omitted in response: carries over verbatim", func(t *testing.T) {
		prior := autoscalerPoliciesModel{
			UnschedulablePods: testUnschedulablePods(true, true, true),
		}
		// Server returns the section but omits pod_pinner.
		response := &cluster_autoscaler_v2.PoliciesV2{
			Version: lo.ToPtr("v5"),
			UnschedulablePods: &cluster_autoscaler_v2.UnschedulablePodsPolicy{
				Enabled:                        lo.ToPtr(true),
				PartialTemplateMatchingEnabled: lo.ToPtr(true),
				// PodPinner intentionally absent.
			},
		}

		got := refreshedState(autoscalerPoliciesTestClusterID, response, prior)

		require.Len(t, got.UnschedulablePods, 1)
		require.Len(t, got.UnschedulablePods[0].PodPinner, 1)
		require.Equal(t, prior.UnschedulablePods[0].PodPinner, got.UnschedulablePods[0].PodPinner)
	})

	t.Run("import state: id-only prior adopts the full response", func(t *testing.T) {
		prior := autoscalerPoliciesModel{
			ID: types.StringValue(autoscalerPoliciesTestClusterID),
			// ClusterID, sections: all absent (the post-import shape).
		}
		response := testAutoscalerPoliciesV2()

		got := refreshedState(autoscalerPoliciesTestClusterID, response, prior)

		require.Equal(t, autoscalerPoliciesTestClusterID, got.ID.ValueString())
		require.Equal(t, autoscalerPoliciesTestClusterID, got.ClusterID.ValueString())
		require.Len(t, got.ClusterLimits, 1)
		require.Len(t, got.NodeDownscaler, 1)
		require.Len(t, got.UnschedulablePods, 1)
	})
}

// TestResourceAutoscalerPolicies_Read_AfterImport covers the documented
// import-then-plan flow: state has only id (cluster id passthrough), and the
// first Read adopts the server's materialized response so the user can run
// `terraform plan` and see a stable diff against their config.
func TestResourceAutoscalerPolicies_Read_AfterImport(t *testing.T) {
	t.Parallel()

	clusterID := autoscalerPoliciesTestClusterID

	mockClient := mock.NewMockClientWithResponsesInterface(gomock.NewController(t))
	mockClient.EXPECT().
		PoliciesV2APIGetClusterPoliciesWithResponse(gomock.Any(), clusterID).
		Return(&cluster_autoscaler_v2.PoliciesV2APIGetClusterPoliciesResponse{
			HTTPResponse: okHTTPResponse(),
			JSON200:      testAutoscalerPoliciesV2(),
		}, nil)

	r := newAutoscalerPoliciesResourceWithMock(mockClient)
	schemaResp := autoscalerPoliciesTestSchema(t, r)

	// Post-ImportStatePassthroughID: id is set, everything else is null/empty.
	importedState := autoscalerPoliciesModel{
		ID: types.StringValue(clusterID),
	}

	req := resource.ReadRequest{
		State: tfsdk.State{
			Raw:    autoscalerPoliciesPlanValue(t, schemaResp, importedState),
			Schema: schemaResp.Schema,
		},
	}
	resp := resource.ReadResponse{
		State: tfsdk.State{
			Raw:    autoscalerPoliciesNullValue(t, schemaResp),
			Schema: schemaResp.Schema,
		},
	}

	r.Read(context.Background(), req, &resp)

	require.False(t, resp.Diagnostics.HasError(), "read diagnostics: %v", resp.Diagnostics)

	var state autoscalerPoliciesModel
	stateDiags := resp.State.Get(context.Background(), &state)
	require.False(t, stateDiags.HasError(), "state decode diagnostics: %v", stateDiags)
	require.Equal(t, clusterID, state.ID.ValueString())
	require.Equal(t, clusterID, state.ClusterID.ValueString())
	require.Len(t, state.ClusterLimits, 1)
	require.Len(t, state.NodeDownscaler, 1)
	require.Len(t, state.UnschedulablePods, 1)
}

// autoscalerPoliciesAccSettings holds the knobs for the V2 policies acceptance
// test configs.
type autoscalerPoliciesAccSettings struct {
	Enabled                    bool
	ScopedMode                 bool
	SoftZonalTopologySpreading *bool
	ClusterLimitsEnabled       bool
	MinCores                   int
	MaxCores                   int
	EmptyNodesEnabled          bool
	EmptyNodesDelay            string
	UnschedulablePodsEnabled   bool
	PartialTemplateMatching    bool
	PodPinnerEnabled           bool
	SprSection                 bool
	SprDisallowNodeCreation    bool
	SprMaxNodesPerCycle        int
	SprBackoff                 bool
	SprBackoffInitialDelay     string
	SprBackoffMaxDelay         string
	SprBackoffFactor           float64
}

// TestAccEKS_ResourceAutoscalerPolicies_basic covers the V2 autoscaler policies
// resource end-to-end against a real cluster. It registers the same EKS
// cluster as the V1 autoscaler acceptance test ("core-tf-acc-21-08-2025" by default,
// overridable via CLUSTER_NAME), and both resources manage autoscaling policies
// on that cluster, so it must not run in parallel with the V1 test: neither
// test calls t.Parallel(), which keeps them sequential within the package.
func TestAccEKS_ResourceAutoscalerPolicies_basic(t *testing.T) {
	rName := fmt.Sprintf("%v-policies-%v", ResourcePrefix, acctest.RandString(8))
	clusterName, _ := lo.Coalesce(os.Getenv("CLUSTER_NAME"), "core-tf-acc-21-08-2025")

	initial := autoscalerPoliciesAccSettings{
		Enabled:                  true,
		ScopedMode:               false,
		ClusterLimitsEnabled:     true,
		MinCores:                 1,
		MaxCores:                 100,
		EmptyNodesEnabled:        true,
		EmptyNodesDelay:          "120s",
		UnschedulablePodsEnabled: true,
		PartialTemplateMatching:  true,
		PodPinnerEnabled:         false,
		SprSection:               true,
		SprDisallowNodeCreation:  true,
		SprMaxNodesPerCycle:      5,
		SprBackoff:               false,
	}
	updated := autoscalerPoliciesAccSettings{
		Enabled:                  false,
		ScopedMode:               true,
		ClusterLimitsEnabled:     false,
		MinCores:                 2,
		MaxCores:                 200,
		EmptyNodesEnabled:        false,
		EmptyNodesDelay:          "300s",
		UnschedulablePodsEnabled: false,
		PartialTemplateMatching:  false,
		PodPinnerEnabled:         true,
		SprSection:               true,
		SprDisallowNodeCreation:  false,
		SprMaxNodesPerCycle:      0,
		SprBackoff:               true,
		SprBackoffInitialDelay:   "120s",
		SprBackoffMaxDelay:       "1800s",
		SprBackoffFactor:         3,
	}

	tfresource.Test(t, tfresource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		ExternalProviders: map[string]tfresource.ExternalProvider{
			"aws": {
				Source:            "hashicorp/aws",
				VersionConstraint: "~> 5.0",
			},
		},
		Steps: []tfresource.TestStep{
			// Step 1: Apply initial V2 policies.
			{
				Config: testAccAutoscalerPoliciesConfig(rName, clusterName, initial),
				Check:  testAccCheckAutoscalerPolicies(initial),
			},
			// Step 2: Update every policy block.
			{
				Config: testAccAutoscalerPoliciesConfig(rName, clusterName, updated),
				Check:  testAccCheckAutoscalerPolicies(updated),
			},
			// Step 3: Import the resource by cluster id.
			{
				ResourceName: "castai_autoscaler_policies.test",
				ImportStateIdFunc: func(s *testingterraform.State) (string, error) {
					rs, ok := s.RootModule().Resources["castai_eks_cluster.test"]
					if !ok {
						return "", fmt.Errorf("castai_eks_cluster.test not found in state")
					}
					return rs.Primary.ID, nil
				},
				ImportState:       true,
				ImportStateVerify: true,
			},
			// Step 4: Re-apply the initial policies, removing backoff from the
			// config, and assert the server retains the stored backoff.
			{
				Config: testAccAutoscalerPoliciesConfig(rName, clusterName, initial),
				Check: tfresource.ComposeTestCheckFunc(
					testAccCheckAutoscalerPolicies(initial),
					testAccCheckAutoscalerPoliciesBackoffRetained("120s", "1800s", 3),
				),
			},
		},
	})
}

// TestAccEKS_ResourceAutoscalerPolicies_omittedDefaults exercises CSU-6199's
// regression path end-to-end: declare a section while omitting the optional
// inner fields whose server-side defaults the resource must respect. The
// second plan must report no diff on the omitted fields (the framework
// populates them from the schema Defaults and they round-trip through state
// unchanged).
func TestAccEKS_ResourceAutoscalerPolicies_omittedDefaults(t *testing.T) {
	rName := fmt.Sprintf("%v-policies-omitted-%v", ResourcePrefix, acctest.RandString(8))
	clusterName, _ := lo.Coalesce(os.Getenv("CLUSTER_NAME"), "core-tf-acc-21-08-2025")

	tfresource.Test(t, tfresource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		ExternalProviders: map[string]tfresource.ExternalProvider{
			"aws": {
				Source:            "hashicorp/aws",
				VersionConstraint: "~> 5.0",
			},
		},
		Steps: []tfresource.TestStep{
			{
				Config: testAccAutoscalerPoliciesOmittedDefaultsConfig(rName, clusterName),
				Check: tfresource.ComposeTestCheckFunc(
					tfresource.TestCheckResourceAttr("castai_autoscaler_policies.test", "cluster_limits.0.cpu.0.min_cores", "1"),
					tfresource.TestCheckResourceAttr("castai_autoscaler_policies.test", "unschedulable_pods.0.partial_template_matching_enabled", "false"),
					// An entirely omitted nested block stays absent from state; the
					// server response is filtered to the plan shape on Read.
					tfresource.TestCheckResourceAttr("castai_autoscaler_policies.test", "unschedulable_pods.0.pod_pinner.#", "0"),
					tfresource.TestCheckResourceAttr("castai_autoscaler_policies.test", "stuck_pod_resize_reconciliation.0.disallow_node_creation", "false"),
					tfresource.TestCheckResourceAttr("castai_autoscaler_policies.test", "stuck_pod_resize_reconciliation.0.max_nodes_per_cycle", "0"),
					tfresource.TestCheckResourceAttr("castai_autoscaler_policies.test", "stuck_pod_resize_reconciliation.0.backoff.#", "0"),
				),
			},
			// Re-apply: the schema Defaults must match what the server returned,
			// so the second plan reports no changes on the omitted fields.
			{
				Config: testAccAutoscalerPoliciesOmittedDefaultsConfig(rName, clusterName),
			},
		},
	})
}

// TestAccEKS_ResourceAutoscalerPolicies_softZonalTopologySpreading covers the tri-state
// contract end-to-end; the sticky field leaves the shared cluster set to false.
func TestAccEKS_ResourceAutoscalerPolicies_softZonalTopologySpreading(t *testing.T) {
	rName := fmt.Sprintf("%v-policies-softzonal-%v", ResourcePrefix, acctest.RandString(8))
	clusterName, _ := lo.Coalesce(os.Getenv("CLUSTER_NAME"), "core-tf-acc-21-08-2025")

	enabled := autoscalerPoliciesAccSettings{
		Enabled:                    true,
		SoftZonalTopologySpreading: lo.ToPtr(true),
		ClusterLimitsEnabled:       true,
		MinCores:                   1,
		MaxCores:                   100,
		EmptyNodesEnabled:          true,
		EmptyNodesDelay:            "120s",
		UnschedulablePodsEnabled:   true,
		PartialTemplateMatching:    true,
		PodPinnerEnabled:           false,
	}
	unset := enabled
	unset.SoftZonalTopologySpreading = nil
	unset.ScopedMode = true
	disabled := enabled
	disabled.SoftZonalTopologySpreading = lo.ToPtr(false)

	tfresource.Test(t, tfresource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		ExternalProviders: map[string]tfresource.ExternalProvider{
			"aws": {
				Source:            "hashicorp/aws",
				VersionConstraint: "~> 5.0",
			},
		},
		Steps: []tfresource.TestStep{
			// Step 1: set the field explicitly; it round-trips through the API.
			{
				Config: testAccAutoscalerPoliciesConfig(rName, clusterName, enabled),
				Check:  testAccCheckAutoscalerPolicies(enabled),
			},
			// Step 2: omit the field and change scoped_mode to force a PATCH;
			// the payload omits the field and the server keeps the stored value.
			{
				Config: testAccAutoscalerPoliciesConfig(rName, clusterName, unset),
				Check: tfresource.ComposeTestCheckFunc(
					tfresource.TestCheckResourceAttr("castai_autoscaler_policies.test", "scoped_mode", "true"),
					tfresource.TestCheckResourceAttr("castai_autoscaler_policies.test", "soft_zonal_topology_spreading_enabled", "true"),
				),
			},
			// Step 3: an explicit false replaces the stored true.
			{
				Config: testAccAutoscalerPoliciesConfig(rName, clusterName, disabled),
				Check:  testAccCheckAutoscalerPolicies(disabled),
			},
		},
	})
}

// Invalid configs fail at validate time, before Configure: no cluster or credentials needed.
func TestAccEKS_ResourceAutoscalerPolicies_invalidConfig(t *testing.T) {
	steps := []struct {
		body string
		err  string
	}{
		{"cluster_limits {\n cpu {\n min_cores = 1\n }\n }", `The argument "max_cores" is required`},
		{"cluster_limits {\n cpu {}\n }", `The argument "max_cores" is required`},
		{"cluster_limits {\n cpu {\n max_cores = 10\n min_cores = -1\n }\n }", `min_cores value must be at least 0`},
		// \s+: Terraform wraps the diagnostic text.
		{`node_downscaler { empty_nodes_delay = "5m" }`, `empty_nodes_delay must be a whole number of\s+seconds`},
		{`node_downscaler { empty_nodes_delay = "90.5s" }`, `empty_nodes_delay must be a whole number of\s+seconds`},
	}

	var testSteps []tfresource.TestStep
	for _, s := range steps {
		testSteps = append(testSteps, tfresource.TestStep{
			Config:      testAccAutoscalerPoliciesInvalidConfig(s.body),
			PlanOnly:    true,
			ExpectError: regexp.MustCompile(s.err),
		})
	}

	tfresource.Test(t, tfresource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps:                    testSteps,
	})
}

func testAccAutoscalerPoliciesInvalidConfig(body string) string {
	return fmt.Sprintf(`
resource "castai_autoscaler_policies" "test" {
  cluster_id = %q
  %s
}
`, autoscalerPoliciesTestClusterID, body)
}

func testAccAutoscalerPoliciesConfig(rName, clusterName string, s autoscalerPoliciesAccSettings) string {
	softZonalLine := ""
	if s.SoftZonalTopologySpreading != nil {
		softZonalLine = fmt.Sprintf("\n  soft_zonal_topology_spreading_enabled = %t", *s.SoftZonalTopologySpreading)
	}
	return ConfigCompose(testAccEKSClusterConfig(rName, clusterName), fmt.Sprintf(`
resource "castai_autoscaler_policies" "test" {
  cluster_id = castai_eks_cluster.test.id

  enabled     = %t
  scoped_mode = %t%s

  cluster_limits {
    enabled = %t

    cpu {
      max_cores = %d
      min_cores = %d
    }
  }

  node_downscaler {
    empty_nodes_enabled = %t
    empty_nodes_delay   = %q
  }

  unschedulable_pods {
    enabled                           = %t
    partial_template_matching_enabled = %t

    pod_pinner {
      enabled = %t
    }
  }
%s
}
`, s.Enabled, s.ScopedMode, softZonalLine, s.ClusterLimitsEnabled, s.MaxCores, s.MinCores,
		s.EmptyNodesEnabled, s.EmptyNodesDelay, s.UnschedulablePodsEnabled, s.PartialTemplateMatching, s.PodPinnerEnabled,
		testAccAutoscalerPoliciesSprConfig(s)))
}

func testAccAutoscalerPoliciesSprConfig(s autoscalerPoliciesAccSettings) string {
	if !s.SprSection {
		return ""
	}
	backoff := ""
	if s.SprBackoff {
		backoff = fmt.Sprintf(`

    backoff {
      initial_delay = %q
      max_delay     = %q
      factor        = %s
    }`, s.SprBackoffInitialDelay, s.SprBackoffMaxDelay, strconv.FormatFloat(s.SprBackoffFactor, 'f', -1, 64))
	}
	return fmt.Sprintf(`
  stuck_pod_resize_reconciliation {
    disallow_node_creation = %t
    max_nodes_per_cycle     = %d%s
  }`, s.SprDisallowNodeCreation, s.SprMaxNodesPerCycle, backoff)
}

// testAccAutoscalerPoliciesOmittedDefaultsConfig exercises the regression path
// from CSU-6199: the cluster_limits.cpu.min_cores, unschedulable_pods.partial_template_matching_enabled,
// and unschedulable_pods.pod_pinner.enabled fields are omitted from the config
// and rely on the schema's Default values to match the server's defaults.
func testAccAutoscalerPoliciesOmittedDefaultsConfig(rName, clusterName string) string {
	return ConfigCompose(testAccEKSClusterConfig(rName, clusterName), `
resource "castai_autoscaler_policies" "test" {
  cluster_id = castai_eks_cluster.test.id

  enabled = true

  cluster_limits {
    enabled = true

    cpu {
      max_cores = 100
    }
  }

  node_downscaler {
    empty_nodes_enabled = true
    empty_nodes_delay   = "120s"
  }

  unschedulable_pods {
    enabled = true
  }

  stuck_pod_resize_reconciliation {}
}
`)
}

func testAccCheckAutoscalerPolicies(s autoscalerPoliciesAccSettings) tfresource.TestCheckFunc {
	resourceName := "castai_autoscaler_policies.test"

	checks := []tfresource.TestCheckFunc{
		tfresource.TestCheckResourceAttrSet(resourceName, "cluster_id"),
		tfresource.TestCheckResourceAttrSet(resourceName, "id"),
		tfresource.TestCheckResourceAttrSet(resourceName, "version"),
		tfresource.TestCheckResourceAttr(resourceName, "enabled", strconv.FormatBool(s.Enabled)),
		tfresource.TestCheckResourceAttr(resourceName, "scoped_mode", strconv.FormatBool(s.ScopedMode)),
		tfresource.TestCheckResourceAttr(resourceName, "cluster_limits.0.enabled", strconv.FormatBool(s.ClusterLimitsEnabled)),
		tfresource.TestCheckResourceAttr(resourceName, "cluster_limits.0.cpu.0.max_cores", strconv.Itoa(s.MaxCores)),
		tfresource.TestCheckResourceAttr(resourceName, "cluster_limits.0.cpu.0.min_cores", strconv.Itoa(s.MinCores)),
		tfresource.TestCheckResourceAttr(resourceName, "node_downscaler.0.empty_nodes_enabled", strconv.FormatBool(s.EmptyNodesEnabled)),
		tfresource.TestCheckResourceAttr(resourceName, "node_downscaler.0.empty_nodes_delay", s.EmptyNodesDelay),
		tfresource.TestCheckResourceAttr(resourceName, "unschedulable_pods.0.enabled", strconv.FormatBool(s.UnschedulablePodsEnabled)),
		tfresource.TestCheckResourceAttr(resourceName, "unschedulable_pods.0.partial_template_matching_enabled", strconv.FormatBool(s.PartialTemplateMatching)),
		tfresource.TestCheckResourceAttr(resourceName, "unschedulable_pods.0.pod_pinner.0.enabled", strconv.FormatBool(s.PodPinnerEnabled)),
	}
	if s.SoftZonalTopologySpreading != nil {
		checks = append(checks, tfresource.TestCheckResourceAttr(resourceName, "soft_zonal_topology_spreading_enabled", strconv.FormatBool(*s.SoftZonalTopologySpreading)))
	}
	if s.SprSection {
		checks = append(checks,
			tfresource.TestCheckResourceAttr(resourceName, "stuck_pod_resize_reconciliation.0.disallow_node_creation", strconv.FormatBool(s.SprDisallowNodeCreation)),
			tfresource.TestCheckResourceAttr(resourceName, "stuck_pod_resize_reconciliation.0.max_nodes_per_cycle", strconv.Itoa(s.SprMaxNodesPerCycle)),
		)
		if s.SprBackoff {
			checks = append(checks,
				tfresource.TestCheckResourceAttr(resourceName, "stuck_pod_resize_reconciliation.0.backoff.0.initial_delay", s.SprBackoffInitialDelay),
				tfresource.TestCheckResourceAttr(resourceName, "stuck_pod_resize_reconciliation.0.backoff.0.max_delay", s.SprBackoffMaxDelay),
				tfresource.TestCheckResourceAttr(resourceName, "stuck_pod_resize_reconciliation.0.backoff.0.factor", strconv.FormatFloat(s.SprBackoffFactor, 'f', -1, 64)),
			)
		} else {
			checks = append(checks, tfresource.TestCheckResourceAttr(resourceName, "stuck_pod_resize_reconciliation.0.backoff.#", "0"))
		}
	}
	return tfresource.ComposeTestCheckFunc(checks...)
}

func testAccCheckAutoscalerPoliciesBackoffRetained(initialDelay, maxDelay string, factor float64) tfresource.TestCheckFunc {
	return func(s *testingterraform.State) error {
		rs, ok := s.RootModule().Resources["castai_eks_cluster.test"]
		if !ok {
			return fmt.Errorf("castai_eks_cluster.test not found in state")
		}
		apiURL, _ := lo.Coalesce(os.Getenv("CASTAI_API_URL"), "https://api.cast.ai")
		client, err := cluster_autoscaler_v2.CreateClient(apiURL, os.Getenv("CASTAI_API_TOKEN"), "terraform-provider-castai-acc")
		if err != nil {
			return fmt.Errorf("creating policies client: %w", err)
		}
		resp, err := client.PoliciesV2APIGetClusterPoliciesWithResponse(context.Background(), rs.Primary.ID)
		if err != nil {
			return fmt.Errorf("reading policies: %w", err)
		}
		if resp.StatusCode() != http.StatusOK {
			return fmt.Errorf("reading policies: unexpected status code %d", resp.StatusCode())
		}
		spr := resp.JSON200.StuckPodResizeReconciliation
		if spr == nil || spr.Backoff == nil {
			return fmt.Errorf("expected the removed backoff block to be retained server-side")
		}
		if spr.Backoff.InitialDelay == nil || *spr.Backoff.InitialDelay != initialDelay {
			return fmt.Errorf("retained backoff initial_delay = %v, want %s", spr.Backoff.InitialDelay, initialDelay)
		}
		if spr.Backoff.MaxDelay == nil || *spr.Backoff.MaxDelay != maxDelay {
			return fmt.Errorf("retained backoff max_delay = %v, want %s", spr.Backoff.MaxDelay, maxDelay)
		}
		if spr.Backoff.Factor == nil || *spr.Backoff.Factor != factor {
			return fmt.Errorf("retained backoff factor = %v, want %v", spr.Backoff.Factor, factor)
		}
		return nil
	}
}

func testStuckPodResizeReconciliation(disallow bool, maxNodes int64, backoff []stuckPodResizeBackoffModel) []stuckPodResizeReconciliationModel {
	return []stuckPodResizeReconciliationModel{{
		DisallowNodeCreation: types.BoolValue(disallow),
		MaxNodesPerCycle:     types.Int64Value(maxNodes),
		Backoff:              backoff,
	}}
}

func testStuckPodResizeBackoff(initialDelay, maxDelay string, factor float64) []stuckPodResizeBackoffModel {
	return []stuckPodResizeBackoffModel{{
		InitialDelay: types.StringValue(initialDelay),
		MaxDelay:     types.StringValue(maxDelay),
		Factor:       types.Float64Value(factor),
	}}
}

func TestResourceAutoscalerPolicies_policiesFromModel_StuckPodResizeReconciliation(t *testing.T) {
	t.Parallel()

	t.Run("populated section carries wire values", func(t *testing.T) {
		t.Parallel()

		model := &autoscalerPoliciesModel{
			ClusterID:                    types.StringValue(autoscalerPoliciesTestClusterID),
			StuckPodResizeReconciliation: testStuckPodResizeReconciliation(true, 5, testStuckPodResizeBackoff("120s", "900s", 1.5)),
		}

		policies := policiesFromModel(model)

		r := require.New(t)
		r.NotNil(policies.StuckPodResizeReconciliation)
		r.NotNil(policies.StuckPodResizeReconciliation.DisallowNodeCreation)
		r.True(*policies.StuckPodResizeReconciliation.DisallowNodeCreation)
		r.NotNil(policies.StuckPodResizeReconciliation.MaxNodesPerCycle)
		r.EqualValues(5, *policies.StuckPodResizeReconciliation.MaxNodesPerCycle)
		r.NotNil(policies.StuckPodResizeReconciliation.Backoff)
		r.Equal("120s", *policies.StuckPodResizeReconciliation.Backoff.InitialDelay)
		r.Equal("900s", *policies.StuckPodResizeReconciliation.Backoff.MaxDelay)
		r.NotNil(policies.StuckPodResizeReconciliation.Backoff.Factor)
		r.Equal(1.5, *policies.StuckPodResizeReconciliation.Backoff.Factor)
	})

	t.Run("empty section without backoff", func(t *testing.T) {
		t.Parallel()

		model := &autoscalerPoliciesModel{
			ClusterID:                    types.StringValue(autoscalerPoliciesTestClusterID),
			StuckPodResizeReconciliation: testStuckPodResizeReconciliation(false, 0, nil),
		}

		policies := policiesFromModel(model)

		r := require.New(t)
		r.NotNil(policies.StuckPodResizeReconciliation)
		r.NotNil(policies.StuckPodResizeReconciliation.DisallowNodeCreation)
		r.False(*policies.StuckPodResizeReconciliation.DisallowNodeCreation)
		r.NotNil(policies.StuckPodResizeReconciliation.MaxNodesPerCycle)
		r.EqualValues(0, *policies.StuckPodResizeReconciliation.MaxNodesPerCycle)
		r.Nil(policies.StuckPodResizeReconciliation.Backoff)
	})

	t.Run("backoff declared with schema defaults", func(t *testing.T) {
		t.Parallel()

		model := &autoscalerPoliciesModel{
			ClusterID:                    types.StringValue(autoscalerPoliciesTestClusterID),
			StuckPodResizeReconciliation: testStuckPodResizeReconciliation(true, 3, testStuckPodResizeBackoff("600s", "3600s", 2)),
		}

		policies := policiesFromModel(model)

		r := require.New(t)
		r.NotNil(policies.StuckPodResizeReconciliation.Backoff)
		r.Equal("600s", *policies.StuckPodResizeReconciliation.Backoff.InitialDelay)
		r.Equal("3600s", *policies.StuckPodResizeReconciliation.Backoff.MaxDelay)
		r.Equal(2.0, *policies.StuckPodResizeReconciliation.Backoff.Factor)
	})

	t.Run("null inner fields are not sent", func(t *testing.T) {
		t.Parallel()

		model := &autoscalerPoliciesModel{
			ClusterID: types.StringValue(autoscalerPoliciesTestClusterID),
			StuckPodResizeReconciliation: []stuckPodResizeReconciliationModel{{
				DisallowNodeCreation: types.BoolNull(),
				MaxNodesPerCycle:     types.Int64Null(),
				Backoff:              []stuckPodResizeBackoffModel{{InitialDelay: types.StringValue("90s")}},
			}},
		}

		policies := policiesFromModel(model)

		r := require.New(t)
		r.NotNil(policies.StuckPodResizeReconciliation)
		r.Nil(policies.StuckPodResizeReconciliation.DisallowNodeCreation)
		r.Nil(policies.StuckPodResizeReconciliation.MaxNodesPerCycle)
		r.NotNil(policies.StuckPodResizeReconciliation.Backoff)
		r.Equal("90s", *policies.StuckPodResizeReconciliation.Backoff.InitialDelay)
		r.Nil(policies.StuckPodResizeReconciliation.Backoff.MaxDelay)
		r.Nil(policies.StuckPodResizeReconciliation.Backoff.Factor)
	})

	t.Run("absent section", func(t *testing.T) {
		t.Parallel()

		model := &autoscalerPoliciesModel{
			ClusterID: types.StringValue(autoscalerPoliciesTestClusterID),
		}

		policies := policiesFromModel(model)

		require.Nil(t, policies.StuckPodResizeReconciliation)
	})
}

func TestResourceAutoscalerPolicies_refreshedState_StuckPodResizeReconciliation(t *testing.T) {
	t.Parallel()

	t.Run("declared section adopts response values", func(t *testing.T) {
		t.Parallel()

		prior := autoscalerPoliciesModel{
			StuckPodResizeReconciliation: testStuckPodResizeReconciliation(true, 5, testStuckPodResizeBackoff("600s", "3600s", 2)),
		}
		response := &cluster_autoscaler_v2.PoliciesV2{
			StuckPodResizeReconciliation: &cluster_autoscaler_v2.StuckPodResizeReconciliationPolicy{
				DisallowNodeCreation: lo.ToPtr(false),
				MaxNodesPerCycle:     lo.ToPtr(int32(7)),
				Backoff: &cluster_autoscaler_v2.StuckPodResizeBackoffPolicy{
					InitialDelay: lo.ToPtr("120s"),
					MaxDelay:     lo.ToPtr("1800s"),
					Factor:       lo.ToPtr(3.0),
				},
			},
		}

		got := refreshedState(autoscalerPoliciesTestClusterID, response, prior)

		r := require.New(t)
		r.Len(got.StuckPodResizeReconciliation, 1)
		r.False(got.StuckPodResizeReconciliation[0].DisallowNodeCreation.ValueBool())
		r.Equal(int64(7), got.StuckPodResizeReconciliation[0].MaxNodesPerCycle.ValueInt64())
		r.Len(got.StuckPodResizeReconciliation[0].Backoff, 1)
		r.Equal("120s", got.StuckPodResizeReconciliation[0].Backoff[0].InitialDelay.ValueString())
		r.Equal("1800s", got.StuckPodResizeReconciliation[0].Backoff[0].MaxDelay.ValueString())
		r.Equal(3.0, got.StuckPodResizeReconciliation[0].Backoff[0].Factor.ValueFloat64())
	})

	t.Run("nil response fields map to schema defaults", func(t *testing.T) {
		t.Parallel()

		prior := autoscalerPoliciesModel{
			StuckPodResizeReconciliation: testStuckPodResizeReconciliation(true, 5, testStuckPodResizeBackoff("600s", "3600s", 2)),
		}
		response := &cluster_autoscaler_v2.PoliciesV2{
			StuckPodResizeReconciliation: &cluster_autoscaler_v2.StuckPodResizeReconciliationPolicy{
				DisallowNodeCreation: lo.ToPtr(true),
				Backoff: &cluster_autoscaler_v2.StuckPodResizeBackoffPolicy{
					InitialDelay: lo.ToPtr("300s"),
				},
			},
		}

		got := refreshedState(autoscalerPoliciesTestClusterID, response, prior)

		r := require.New(t)
		r.Len(got.StuckPodResizeReconciliation, 1)
		r.Equal(int64(0), got.StuckPodResizeReconciliation[0].MaxNodesPerCycle.ValueInt64())
		r.Len(got.StuckPodResizeReconciliation[0].Backoff, 1)
		r.Equal("300s", got.StuckPodResizeReconciliation[0].Backoff[0].InitialDelay.ValueString())
		r.Equal("3600s", got.StuckPodResizeReconciliation[0].Backoff[0].MaxDelay.ValueString())
		r.Equal(2.0, got.StuckPodResizeReconciliation[0].Backoff[0].Factor.ValueFloat64())
	})

	t.Run("undeclared section is dropped from the materialized response", func(t *testing.T) {
		t.Parallel()

		prior := autoscalerPoliciesModel{Enabled: types.BoolValue(true)}
		response := &cluster_autoscaler_v2.PoliciesV2{
			StuckPodResizeReconciliation: &cluster_autoscaler_v2.StuckPodResizeReconciliationPolicy{
				DisallowNodeCreation: lo.ToPtr(true),
			},
		}

		got := refreshedState(autoscalerPoliciesTestClusterID, response, prior)

		require.Empty(t, got.StuckPodResizeReconciliation)
	})

	t.Run("sparse response carries prior state verbatim", func(t *testing.T) {
		t.Parallel()

		prior := autoscalerPoliciesModel{
			StuckPodResizeReconciliation: testStuckPodResizeReconciliation(true, 5, testStuckPodResizeBackoff("600s", "3600s", 2)),
		}
		response := &cluster_autoscaler_v2.PoliciesV2{Version: lo.ToPtr("v5")}

		got := refreshedState(autoscalerPoliciesTestClusterID, response, prior)

		require.Equal(t, prior.StuckPodResizeReconciliation, got.StuckPodResizeReconciliation)
	})

	t.Run("backoff recursion follows the declared shape", func(t *testing.T) {
		t.Parallel()

		prior := autoscalerPoliciesModel{
			StuckPodResizeReconciliation: testStuckPodResizeReconciliation(true, 5, nil),
		}
		response := &cluster_autoscaler_v2.PoliciesV2{
			StuckPodResizeReconciliation: &cluster_autoscaler_v2.StuckPodResizeReconciliationPolicy{
				DisallowNodeCreation: lo.ToPtr(true),
				Backoff: &cluster_autoscaler_v2.StuckPodResizeBackoffPolicy{
					InitialDelay: lo.ToPtr("90s"),
				},
			},
		}

		got := refreshedState(autoscalerPoliciesTestClusterID, response, prior)

		require.Empty(t, got.StuckPodResizeReconciliation[0].Backoff)
	})

	t.Run("import state adopts the full response with coercion", func(t *testing.T) {
		t.Parallel()

		prior := autoscalerPoliciesModel{ID: types.StringValue(autoscalerPoliciesTestClusterID)}
		response := &cluster_autoscaler_v2.PoliciesV2{
			StuckPodResizeReconciliation: &cluster_autoscaler_v2.StuckPodResizeReconciliationPolicy{
				DisallowNodeCreation: lo.ToPtr(true),
				Backoff: &cluster_autoscaler_v2.StuckPodResizeBackoffPolicy{
					InitialDelay: lo.ToPtr("90s"),
				},
			},
		}

		got := refreshedState(autoscalerPoliciesTestClusterID, response, prior)

		r := require.New(t)
		r.Len(got.StuckPodResizeReconciliation, 1)
		r.True(got.StuckPodResizeReconciliation[0].DisallowNodeCreation.ValueBool())
		r.Equal(int64(0), got.StuckPodResizeReconciliation[0].MaxNodesPerCycle.ValueInt64())
		r.Len(got.StuckPodResizeReconciliation[0].Backoff, 1)
		r.Equal("90s", got.StuckPodResizeReconciliation[0].Backoff[0].InitialDelay.ValueString())
		r.Equal("3600s", got.StuckPodResizeReconciliation[0].Backoff[0].MaxDelay.ValueString())
		r.Equal(2.0, got.StuckPodResizeReconciliation[0].Backoff[0].Factor.ValueFloat64())
	})
}

func TestResourceAutoscalerPolicies_Read_StuckPodResizeReconciliationDrift(t *testing.T) {
	t.Parallel()

	clusterID := autoscalerPoliciesTestClusterID

	readState := func(t *testing.T, stored *cluster_autoscaler_v2.PoliciesV2, prior autoscalerPoliciesModel) autoscalerPoliciesModel {
		t.Helper()

		mockClient := mock.NewMockClientWithResponsesInterface(gomock.NewController(t))
		mockClient.EXPECT().
			PoliciesV2APIGetClusterPoliciesWithResponse(gomock.Any(), clusterID).
			Return(&cluster_autoscaler_v2.PoliciesV2APIGetClusterPoliciesResponse{
				HTTPResponse: okHTTPResponse(),
				JSON200:      stored,
			}, nil)

		r := newAutoscalerPoliciesResourceWithMock(mockClient)
		schemaResp := autoscalerPoliciesTestSchema(t, r)

		req := resource.ReadRequest{
			State: tfsdk.State{
				Raw:    autoscalerPoliciesPlanValue(t, schemaResp, prior),
				Schema: schemaResp.Schema,
			},
		}
		resp := resource.ReadResponse{
			State: tfsdk.State{
				Raw:    autoscalerPoliciesNullValue(t, schemaResp),
				Schema: schemaResp.Schema,
			},
		}

		r.Read(context.Background(), req, &resp)
		require.False(t, resp.Diagnostics.HasError(), "read diagnostics: %v", resp.Diagnostics)

		var state autoscalerPoliciesModel
		diags := resp.State.Get(context.Background(), &state)
		require.False(t, diags.HasError(), "state decode diagnostics: %v", diags)

		return state
	}

	prior := autoscalerPoliciesModel{
		ID:                           types.StringValue(clusterID),
		ClusterID:                    types.StringValue(clusterID),
		Enabled:                      types.BoolValue(true),
		StuckPodResizeReconciliation: testStuckPodResizeReconciliation(true, 5, testStuckPodResizeBackoff("600s", "3600s", 2)),
	}

	t.Run("declared fields adopt out-of-band changes", func(t *testing.T) {
		t.Parallel()

		state := readState(t, &cluster_autoscaler_v2.PoliciesV2{
			StuckPodResizeReconciliation: &cluster_autoscaler_v2.StuckPodResizeReconciliationPolicy{
				DisallowNodeCreation: lo.ToPtr(false),
				MaxNodesPerCycle:     lo.ToPtr(int32(7)),
				Backoff: &cluster_autoscaler_v2.StuckPodResizeBackoffPolicy{
					InitialDelay: lo.ToPtr("120s"),
					MaxDelay:     lo.ToPtr("1800s"),
					Factor:       lo.ToPtr(3.0),
				},
			},
		}, prior)

		require.Len(t, state.StuckPodResizeReconciliation, 1)
		section := state.StuckPodResizeReconciliation[0]
		require.False(t, section.DisallowNodeCreation.ValueBool())
		require.Equal(t, int64(7), section.MaxNodesPerCycle.ValueInt64())
		require.Len(t, section.Backoff, 1)
		require.Equal(t, "120s", section.Backoff[0].InitialDelay.ValueString())
		require.Equal(t, "1800s", section.Backoff[0].MaxDelay.ValueString())
		require.Equal(t, 3.0, section.Backoff[0].Factor.ValueFloat64())
	})

	t.Run("server materialized backoff stays out of state when undeclared", func(t *testing.T) {
		t.Parallel()

		priorWithoutBackoff := prior
		priorWithoutBackoff.StuckPodResizeReconciliation = testStuckPodResizeReconciliation(true, 5, nil)

		state := readState(t, &cluster_autoscaler_v2.PoliciesV2{
			StuckPodResizeReconciliation: &cluster_autoscaler_v2.StuckPodResizeReconciliationPolicy{
				DisallowNodeCreation: lo.ToPtr(true),
				MaxNodesPerCycle:     lo.ToPtr(int32(5)),
				Backoff: &cluster_autoscaler_v2.StuckPodResizeBackoffPolicy{
					InitialDelay: lo.ToPtr("90s"),
				},
			},
		}, priorWithoutBackoff)

		require.Len(t, state.StuckPodResizeReconciliation, 1)
		require.Empty(t, state.StuckPodResizeReconciliation[0].Backoff)
	})

	t.Run("declared section missing from response is retained", func(t *testing.T) {
		t.Parallel()

		state := readState(t, &cluster_autoscaler_v2.PoliciesV2{}, prior)

		require.Equal(t, prior.StuckPodResizeReconciliation, state.StuckPodResizeReconciliation)
	})

	t.Run("declared backoff missing from response is retained", func(t *testing.T) {
		t.Parallel()

		state := readState(t, &cluster_autoscaler_v2.PoliciesV2{
			StuckPodResizeReconciliation: &cluster_autoscaler_v2.StuckPodResizeReconciliationPolicy{
				DisallowNodeCreation: lo.ToPtr(true),
				MaxNodesPerCycle:     lo.ToPtr(int32(5)),
			},
		}, prior)

		require.Len(t, state.StuckPodResizeReconciliation, 1)
		require.Len(t, state.StuckPodResizeReconciliation[0].Backoff, 1)
		require.Equal(t, "600s", state.StuckPodResizeReconciliation[0].Backoff[0].InitialDelay.ValueString())
		require.Equal(t, "3600s", state.StuckPodResizeReconciliation[0].Backoff[0].MaxDelay.ValueString())
		require.Equal(t, 2.0, state.StuckPodResizeReconciliation[0].Backoff[0].Factor.ValueFloat64())
	})
}

func TestResourceAutoscalerPolicies_StateFromResponse_StuckPodResizeReconciliation(t *testing.T) {
	t.Parallel()

	clusterID := autoscalerPoliciesTestClusterID
	plan := autoscalerPoliciesModel{
		ID:                           types.StringValue(clusterID),
		ClusterID:                    types.StringValue(clusterID),
		Enabled:                      types.BoolValue(true),
		StuckPodResizeReconciliation: testStuckPodResizeReconciliation(true, 5, testStuckPodResizeBackoff("600s", "3600s", 2)),
		Version:                      types.StringValue("v5"),
	}
	stored := &cluster_autoscaler_v2.PoliciesV2{
		Enabled: lo.ToPtr(true),
		Version: lo.ToPtr("v6"),
		StuckPodResizeReconciliation: &cluster_autoscaler_v2.StuckPodResizeReconciliationPolicy{
			DisallowNodeCreation: lo.ToPtr(false),
			MaxNodesPerCycle:     lo.ToPtr(int32(7)),
			Backoff: &cluster_autoscaler_v2.StuckPodResizeBackoffPolicy{
				InitialDelay: lo.ToPtr("120s"),
				MaxDelay:     lo.ToPtr("1800s"),
				Factor:       lo.ToPtr(3.0),
			},
		},
	}

	afterApply := stateFromResponse(clusterID, stored, plan)
	require.Equal(t, plan.StuckPodResizeReconciliation, afterApply.StuckPodResizeReconciliation)

	afterRead := refreshedState(clusterID, stored, afterApply)
	require.Len(t, afterRead.StuckPodResizeReconciliation, 1)
	section := afterRead.StuckPodResizeReconciliation[0]
	require.False(t, section.DisallowNodeCreation.ValueBool())
	require.Equal(t, int64(7), section.MaxNodesPerCycle.ValueInt64())
	require.Len(t, section.Backoff, 1)
	require.Equal(t, "120s", section.Backoff[0].InitialDelay.ValueString())
	require.Equal(t, "1800s", section.Backoff[0].MaxDelay.ValueString())
	require.Equal(t, 3.0, section.Backoff[0].Factor.ValueFloat64())
}

func TestResourceAutoscalerPolicies_StuckPodResizeReconciliationMismatch(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		sent   *cluster_autoscaler_v2.StuckPodResizeReconciliationPolicy
		echoed *cluster_autoscaler_v2.StuckPodResizeReconciliationPolicy
		want   string
	}{
		"unmanaged section": {
			sent:   nil,
			echoed: &cluster_autoscaler_v2.StuckPodResizeReconciliationPolicy{DisallowNodeCreation: lo.ToPtr(true)},
			want:   "",
		},
		"missing echoed section": {
			sent:   &cluster_autoscaler_v2.StuckPodResizeReconciliationPolicy{},
			echoed: nil,
			want:   FieldAutoscalerPoliciesStuckPodResizeReconciliation,
		},
		"empty section": {
			sent:   &cluster_autoscaler_v2.StuckPodResizeReconciliationPolicy{},
			echoed: &cluster_autoscaler_v2.StuckPodResizeReconciliationPolicy{},
			want:   "",
		},
		"disallow matches": {
			sent:   &cluster_autoscaler_v2.StuckPodResizeReconciliationPolicy{DisallowNodeCreation: lo.ToPtr(true)},
			echoed: &cluster_autoscaler_v2.StuckPodResizeReconciliationPolicy{DisallowNodeCreation: lo.ToPtr(true)},
			want:   "",
		},
		"disallow differs": {
			sent:   &cluster_autoscaler_v2.StuckPodResizeReconciliationPolicy{DisallowNodeCreation: lo.ToPtr(true)},
			echoed: &cluster_autoscaler_v2.StuckPodResizeReconciliationPolicy{DisallowNodeCreation: lo.ToPtr(false)},
			want:   FieldStuckPodResizeDisallowNodeCreation,
		},
		"disallow omitted by server": {
			sent:   &cluster_autoscaler_v2.StuckPodResizeReconciliationPolicy{DisallowNodeCreation: lo.ToPtr(true)},
			echoed: &cluster_autoscaler_v2.StuckPodResizeReconciliationPolicy{},
			want:   FieldStuckPodResizeDisallowNodeCreation,
		},
		"undeclared disallow ignores echo": {
			sent:   &cluster_autoscaler_v2.StuckPodResizeReconciliationPolicy{},
			echoed: &cluster_autoscaler_v2.StuckPodResizeReconciliationPolicy{DisallowNodeCreation: lo.ToPtr(true)},
			want:   "",
		},
		"max nodes matches": {
			sent:   &cluster_autoscaler_v2.StuckPodResizeReconciliationPolicy{MaxNodesPerCycle: lo.ToPtr(int32(5))},
			echoed: &cluster_autoscaler_v2.StuckPodResizeReconciliationPolicy{MaxNodesPerCycle: lo.ToPtr(int32(5))},
			want:   "",
		},
		"max nodes differs": {
			sent:   &cluster_autoscaler_v2.StuckPodResizeReconciliationPolicy{MaxNodesPerCycle: lo.ToPtr(int32(5))},
			echoed: &cluster_autoscaler_v2.StuckPodResizeReconciliationPolicy{MaxNodesPerCycle: lo.ToPtr(int32(7))},
			want:   FieldStuckPodResizeMaxNodesPerCycle,
		},
		"max nodes omitted by server": {
			sent:   &cluster_autoscaler_v2.StuckPodResizeReconciliationPolicy{MaxNodesPerCycle: lo.ToPtr(int32(5))},
			echoed: &cluster_autoscaler_v2.StuckPodResizeReconciliationPolicy{},
			want:   FieldStuckPodResizeMaxNodesPerCycle,
		},
		"explicit zero matches omitted": {
			sent:   &cluster_autoscaler_v2.StuckPodResizeReconciliationPolicy{MaxNodesPerCycle: lo.ToPtr(int32(0))},
			echoed: &cluster_autoscaler_v2.StuckPodResizeReconciliationPolicy{},
			want:   "",
		},
		"explicit zero differs from value": {
			sent:   &cluster_autoscaler_v2.StuckPodResizeReconciliationPolicy{MaxNodesPerCycle: lo.ToPtr(int32(0))},
			echoed: &cluster_autoscaler_v2.StuckPodResizeReconciliationPolicy{MaxNodesPerCycle: lo.ToPtr(int32(5))},
			want:   FieldStuckPodResizeMaxNodesPerCycle,
		},
		"backoff missing": {
			sent:   &cluster_autoscaler_v2.StuckPodResizeReconciliationPolicy{Backoff: &cluster_autoscaler_v2.StuckPodResizeBackoffPolicy{}},
			echoed: &cluster_autoscaler_v2.StuckPodResizeReconciliationPolicy{},
			want:   FieldStuckPodResizeBackoff,
		},
		"backoff fields match": {
			sent: &cluster_autoscaler_v2.StuckPodResizeReconciliationPolicy{Backoff: &cluster_autoscaler_v2.StuckPodResizeBackoffPolicy{
				InitialDelay: lo.ToPtr("600s"),
				MaxDelay:     lo.ToPtr("3600s"),
				Factor:       lo.ToPtr(2.0),
			}},
			echoed: &cluster_autoscaler_v2.StuckPodResizeReconciliationPolicy{Backoff: &cluster_autoscaler_v2.StuckPodResizeBackoffPolicy{
				InitialDelay: lo.ToPtr("600s"),
				MaxDelay:     lo.ToPtr("3600s"),
				Factor:       lo.ToPtr(2.0),
			}},
			want: "",
		},
		"initial delay differs": {
			sent: &cluster_autoscaler_v2.StuckPodResizeReconciliationPolicy{Backoff: &cluster_autoscaler_v2.StuckPodResizeBackoffPolicy{
				InitialDelay: lo.ToPtr("600s"),
			}},
			echoed: &cluster_autoscaler_v2.StuckPodResizeReconciliationPolicy{Backoff: &cluster_autoscaler_v2.StuckPodResizeBackoffPolicy{
				InitialDelay: lo.ToPtr("120s"),
			}},
			want: FieldStuckPodResizeBackoff + "." + FieldStuckPodResizeBackoffInitialDelay,
		},
		"initial delay omitted by server": {
			sent: &cluster_autoscaler_v2.StuckPodResizeReconciliationPolicy{Backoff: &cluster_autoscaler_v2.StuckPodResizeBackoffPolicy{
				InitialDelay: lo.ToPtr("600s"),
			}},
			echoed: &cluster_autoscaler_v2.StuckPodResizeReconciliationPolicy{Backoff: &cluster_autoscaler_v2.StuckPodResizeBackoffPolicy{}},
			want:   FieldStuckPodResizeBackoff + "." + FieldStuckPodResizeBackoffInitialDelay,
		},
		"max delay differs": {
			sent: &cluster_autoscaler_v2.StuckPodResizeReconciliationPolicy{Backoff: &cluster_autoscaler_v2.StuckPodResizeBackoffPolicy{
				MaxDelay: lo.ToPtr("3600s"),
			}},
			echoed: &cluster_autoscaler_v2.StuckPodResizeReconciliationPolicy{Backoff: &cluster_autoscaler_v2.StuckPodResizeBackoffPolicy{
				MaxDelay: lo.ToPtr("1800s"),
			}},
			want: FieldStuckPodResizeBackoff + "." + FieldStuckPodResizeBackoffMaxDelay,
		},
		"factor differs": {
			sent: &cluster_autoscaler_v2.StuckPodResizeReconciliationPolicy{Backoff: &cluster_autoscaler_v2.StuckPodResizeBackoffPolicy{
				Factor: lo.ToPtr(2.0),
			}},
			echoed: &cluster_autoscaler_v2.StuckPodResizeReconciliationPolicy{Backoff: &cluster_autoscaler_v2.StuckPodResizeBackoffPolicy{
				Factor: lo.ToPtr(3.0),
			}},
			want: FieldStuckPodResizeBackoff + "." + FieldStuckPodResizeBackoffFactor,
		},
		"undeclared backoff fields ignore echo": {
			sent: &cluster_autoscaler_v2.StuckPodResizeReconciliationPolicy{Backoff: &cluster_autoscaler_v2.StuckPodResizeBackoffPolicy{}},
			echoed: &cluster_autoscaler_v2.StuckPodResizeReconciliationPolicy{Backoff: &cluster_autoscaler_v2.StuckPodResizeBackoffPolicy{
				InitialDelay: lo.ToPtr("120s"),
				MaxDelay:     lo.ToPtr("1800s"),
				Factor:       lo.ToPtr(3.0),
			}},
			want: "",
		},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			require.Equal(t, tt.want, stuckPodResizeReconciliationMismatch(tt.sent, tt.echoed))
		})
	}
}

func TestResourceAutoscalerPolicies_upsert_PersistenceGuard_StuckPodResizeReconciliation(t *testing.T) {
	t.Parallel()

	clusterID := autoscalerPoliciesTestClusterID

	plan := autoscalerPoliciesModel{
		ClusterID:                    types.StringValue(clusterID),
		Version:                      types.StringValue("v5"),
		StuckPodResizeReconciliation: testStuckPodResizeReconciliation(true, 5, testStuckPodResizeBackoff("600s", "3600s", 2)),
	}

	sent := &cluster_autoscaler_v2.StuckPodResizeReconciliationPolicy{
		DisallowNodeCreation: lo.ToPtr(true),
		MaxNodesPerCycle:     lo.ToPtr(int32(5)),
		Backoff: &cluster_autoscaler_v2.StuckPodResizeBackoffPolicy{
			InitialDelay: lo.ToPtr("600s"),
			MaxDelay:     lo.ToPtr("3600s"),
			Factor:       lo.ToPtr(2.0),
		},
	}

	stored := func(spr *cluster_autoscaler_v2.StuckPodResizeReconciliationPolicy) *cluster_autoscaler_v2.PoliciesV2 {
		return &cluster_autoscaler_v2.PoliciesV2{Version: lo.ToPtr("v6"), StuckPodResizeReconciliation: spr}
	}

	t.Run("update response echoes the sent values", func(t *testing.T) {
		t.Parallel()

		mockClient := mock.NewMockClientWithResponsesInterface(gomock.NewController(t))
		expectUpdateCapture(t, mockClient, stored(sent))

		r := newAutoscalerPoliciesResourceWithMock(mockClient)

		policies, diags := r.upsert(context.Background(), clusterID, &plan)

		require.New(t).False(diags.HasError())
		require.NotNil(t, policies)
	})

	t.Run("update response omits, read-back confirms", func(t *testing.T) {
		t.Parallel()

		mockClient := mock.NewMockClientWithResponsesInterface(gomock.NewController(t))
		expectUpdateCapture(t, mockClient, stored(nil))
		mockClient.EXPECT().
			PoliciesV2APIGetClusterPoliciesWithResponse(gomock.Any(), clusterID).
			Return(&cluster_autoscaler_v2.PoliciesV2APIGetClusterPoliciesResponse{
				HTTPResponse: okHTTPResponse(),
				JSON200:      stored(sent),
			}, nil)

		r := newAutoscalerPoliciesResourceWithMock(mockClient)

		policies, diags := r.upsert(context.Background(), clusterID, &plan)

		require.New(t).False(diags.HasError())
		require.NotNil(t, policies)
		require.Empty(t, stuckPodResizeReconciliationMismatch(sent, policies.StuckPodResizeReconciliation))
	})

	t.Run("update response and read-back both omit", func(t *testing.T) {
		t.Parallel()

		mockClient := mock.NewMockClientWithResponsesInterface(gomock.NewController(t))
		expectUpdateCapture(t, mockClient, stored(nil))
		mockClient.EXPECT().
			PoliciesV2APIGetClusterPoliciesWithResponse(gomock.Any(), clusterID).
			Return(&cluster_autoscaler_v2.PoliciesV2APIGetClusterPoliciesResponse{
				HTTPResponse: okHTTPResponse(),
				JSON200:      stored(nil),
			}, nil)

		r := newAutoscalerPoliciesResourceWithMock(mockClient)

		_, diags := r.upsert(context.Background(), clusterID, &plan)

		require.True(t, diags.HasError())
		require.Contains(t, diags.Errors()[0].Detail(), "stuck_pod_resize_reconciliation")
	})

	t.Run("update response and read-back disagree on value", func(t *testing.T) {
		t.Parallel()

		echoed := &cluster_autoscaler_v2.StuckPodResizeReconciliationPolicy{
			DisallowNodeCreation: lo.ToPtr(false),
		}
		mockClient := mock.NewMockClientWithResponsesInterface(gomock.NewController(t))
		expectUpdateCapture(t, mockClient, stored(echoed))
		mockClient.EXPECT().
			PoliciesV2APIGetClusterPoliciesWithResponse(gomock.Any(), clusterID).
			Return(&cluster_autoscaler_v2.PoliciesV2APIGetClusterPoliciesResponse{
				HTTPResponse: okHTTPResponse(),
				JSON200:      stored(echoed),
			}, nil)

		r := newAutoscalerPoliciesResourceWithMock(mockClient)

		_, diags := r.upsert(context.Background(), clusterID, &plan)

		require.True(t, diags.HasError())
		require.Contains(t, diags.Errors()[0].Detail(), "disallow_node_creation")
	})

	t.Run("omitted and explicit zero are equivalent for maxNodesPerCycle", func(t *testing.T) {
		t.Parallel()

		zeroPlan := plan
		zeroPlan.StuckPodResizeReconciliation = testStuckPodResizeReconciliation(true, 0, testStuckPodResizeBackoff("600s", "3600s", 2))

		echoed := &cluster_autoscaler_v2.StuckPodResizeReconciliationPolicy{
			DisallowNodeCreation: lo.ToPtr(true),
			Backoff: &cluster_autoscaler_v2.StuckPodResizeBackoffPolicy{
				InitialDelay: lo.ToPtr("600s"),
				MaxDelay:     lo.ToPtr("3600s"),
				Factor:       lo.ToPtr(2.0),
			},
		}
		mockClient := mock.NewMockClientWithResponsesInterface(gomock.NewController(t))
		expectUpdateCapture(t, mockClient, stored(echoed))

		r := newAutoscalerPoliciesResourceWithMock(mockClient)

		policies, diags := r.upsert(context.Background(), clusterID, &zeroPlan)

		require.New(t).False(diags.HasError())
		require.NotNil(t, policies)
	})
}

func TestResourceAutoscalerPolicies_Schema_StuckPodResizeReconciliation(t *testing.T) {
	t.Parallel()

	ctx := context.Background()

	maxNodes := autoscalerPoliciesNestedAttr(t, FieldAutoscalerPoliciesStuckPodResizeReconciliation, FieldStuckPodResizeMaxNodesPerCycle).(schema.Int64Attribute)
	for value, wantErr := range map[int64]bool{-1: true, 0: false, 2147483647: false, 2147483648: true} {
		resp := &validator.Int64Response{}
		for _, v := range maxNodes.Validators {
			v.ValidateInt64(ctx, validator.Int64Request{ConfigValue: types.Int64Value(value)}, resp)
		}
		require.Equal(t, wantErr, resp.Diagnostics.HasError(), "max_nodes_per_cycle = %d", value)
	}
	require.NotNil(t, maxNodes.Default)

	for _, field := range []string{FieldStuckPodResizeBackoffInitialDelay, FieldStuckPodResizeBackoffMaxDelay} {
		delay := autoscalerPoliciesNestedAttr(t, FieldAutoscalerPoliciesStuckPodResizeReconciliation, FieldStuckPodResizeBackoff, field).(schema.StringAttribute)
		for value, wantErr := range map[string]bool{"600s": false, "0s": false, "5m": true, "90.5s": true, "-5s": true} {
			resp := &validator.StringResponse{}
			for _, v := range delay.Validators {
				v.ValidateString(ctx, validator.StringRequest{ConfigValue: types.StringValue(value)}, resp)
			}
			require.Equal(t, wantErr, resp.Diagnostics.HasError(), "%s = %q", field, value)
		}
		require.NotNil(t, delay.Default)
	}

	factor := autoscalerPoliciesNestedAttr(t, FieldAutoscalerPoliciesStuckPodResizeReconciliation, FieldStuckPodResizeBackoff, FieldStuckPodResizeBackoffFactor).(schema.Float64Attribute)
	require.Empty(t, factor.Validators)
	require.NotNil(t, factor.Default)

	disallow := autoscalerPoliciesNestedAttr(t, FieldAutoscalerPoliciesStuckPodResizeReconciliation, FieldStuckPodResizeDisallowNodeCreation).(schema.BoolAttribute)
	require.NotNil(t, disallow.Default)
}

func TestResourceAutoscalerPolicies_WireKeys_StuckPodResizeReconciliation(t *testing.T) {
	t.Parallel()

	policies := &cluster_autoscaler_v2.PoliciesV2{
		StuckPodResizeReconciliation: &cluster_autoscaler_v2.StuckPodResizeReconciliationPolicy{
			DisallowNodeCreation: lo.ToPtr(true),
			MaxNodesPerCycle:     lo.ToPtr(int32(5)),
			Backoff: &cluster_autoscaler_v2.StuckPodResizeBackoffPolicy{
				InitialDelay: lo.ToPtr("600s"),
				MaxDelay:     lo.ToPtr("3600s"),
				Factor:       lo.ToPtr(2.0),
			},
		},
	}

	b, err := json.Marshal(policies)
	require.NoError(t, err)

	var raw map[string]any
	require.NoError(t, json.Unmarshal(b, &raw))
	require.Contains(t, raw, "stuckPodResizeReconciliation")

	spr := raw["stuckPodResizeReconciliation"].(map[string]any)
	for _, key := range []string{"disallowNodeCreation", "maxNodesPerCycle", "backoff"} {
		require.Contains(t, spr, key)
	}

	backoff := spr["backoff"].(map[string]any)
	for _, key := range []string{"initialDelay", "maxDelay", "factor"} {
		require.Contains(t, backoff, key)
	}

	absent := &cluster_autoscaler_v2.PoliciesV2{}
	b, err = json.Marshal(absent)
	require.NoError(t, err)
	require.NotContains(t, string(b), "stuckPodResizeReconciliation")
}

func TestResourceAutoscalerPolicies_ModifyPlan_SettlesVersionWhenConverged_StuckPodResizeReconciliation(t *testing.T) {
	t.Parallel()

	clusterID := autoscalerPoliciesTestClusterID

	r := newAutoscalerPoliciesResourceWithMock(nil)
	schemaResp := autoscalerPoliciesTestSchema(t, r)

	state := autoscalerPoliciesModel{
		ID:                           types.StringValue(clusterID),
		ClusterID:                    types.StringValue(clusterID),
		Enabled:                      types.BoolValue(true),
		StuckPodResizeReconciliation: testStuckPodResizeReconciliation(true, 5, testStuckPodResizeBackoff("600s", "3600s", 2)),
		Version:                      types.StringValue("v5"),
	}

	plan := state
	plan.Version = types.StringUnknown()

	req := resource.ModifyPlanRequest{
		Plan:  tfsdk.Plan{Raw: autoscalerPoliciesPlanValue(t, schemaResp, plan), Schema: schemaResp.Schema},
		State: tfsdk.State{Raw: autoscalerPoliciesPlanValue(t, schemaResp, state), Schema: schemaResp.Schema},
	}
	resp := resource.ModifyPlanResponse{Plan: req.Plan}

	r.ModifyPlan(context.Background(), req, &resp)

	require.False(t, resp.Diagnostics.HasError(), "modify plan diagnostics: %v", resp.Diagnostics)

	var modified autoscalerPoliciesModel
	diags := resp.Plan.Get(context.Background(), &modified)
	require.False(t, diags.HasError(), "plan decode diagnostics: %v", diags)
	require.Equal(t, types.StringValue("v5"), modified.Version)

	changed := state
	changed.Version = types.StringUnknown()
	changed.StuckPodResizeReconciliation = testStuckPodResizeReconciliation(true, 7, testStuckPodResizeBackoff("600s", "3600s", 2))

	req = resource.ModifyPlanRequest{
		Plan:  tfsdk.Plan{Raw: autoscalerPoliciesPlanValue(t, schemaResp, changed), Schema: schemaResp.Schema},
		State: tfsdk.State{Raw: autoscalerPoliciesPlanValue(t, schemaResp, state), Schema: schemaResp.Schema},
	}
	resp = resource.ModifyPlanResponse{Plan: req.Plan}

	r.ModifyPlan(context.Background(), req, &resp)

	require.False(t, resp.Diagnostics.HasError(), "modify plan diagnostics: %v", resp.Diagnostics)

	diags = resp.Plan.Get(context.Background(), &modified)
	require.False(t, diags.HasError(), "plan decode diagnostics: %v", diags)
	require.True(t, modified.Version.IsUnknown())
}
