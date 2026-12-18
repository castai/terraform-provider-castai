package castai

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/golang/mock/gomock"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	"github.com/hashicorp/terraform-plugin-sdk/v2/terraform"
	"github.com/samber/lo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/castai/terraform-provider-castai/castai/sdk"
	mock_sdk "github.com/castai/terraform-provider-castai/castai/sdk/mock"
)

func TestWorkloadScalingPolicyHpaPreservesLiveTolerance(t *testing.T) {
	tests := []struct {
		name       string
		liveUp     *string
		wantUp     string
		removeDown bool
		adopt      bool
	}{
		{name: "rename", liveUp: lo.ToPtr("0.2"), wantUp: `"0.2"`},
		{name: "changed after plan", liveUp: lo.ToPtr("0.4"), wantUp: `"0.4"`},
		{name: "live tolerance absent"},
		{name: "direction removed", liveUp: lo.ToPtr("0.2"), wantUp: `"0.2"`, removeDown: true},
		{name: "adopt default", liveUp: lo.ToPtr("0.2"), wantUp: `"0.2"`, adopt: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			resource := resourceWorkloadScalingPolicy()
			config := hpaValidationConfig(2, 4, 1)
			native := getFirstElem(getFirstElem(config, FieldHpaSettings), fieldNativeHpaSpec)
			behavior := getFirstElem(native, fieldBehavior)
			behavior[fieldScaleDown] = []any{map[string]any{fieldStabilizationWindowSeconds: 300}}

			prior := schema.TestResourceDataRaw(t, resource.Schema, config)
			settings, err := toHpaSettings(toSection(prior, FieldHpaSettings))
			require.NoError(t, err)

			policy := &sdk.WorkloadoptimizationV1WorkloadScalingPolicy{
				Id: "policy", Name: "example", ApplyType: "IMMEDIATE", HpaSettings: settings,
			}
			liveBehavior := settings.NativeHpaSpec.Behavior
			liveBehavior.ScaleUp.Tolerance = lo.ToPtr("0.2")
			liveBehavior.ScaleDown.Tolerance = lo.ToPtr("0.3")

			client := mock_sdk.NewMockClientInterface(gomock.NewController(t))
			meta := &ProviderConfig{api: &sdk.ClientWithResponses{ClientInterface: client}}
			clusterID := config[FieldClusterID].(string)
			client.EXPECT().WorkloadOptimizationAPIGetWorkloadScalingPolicy(gomock.Any(), clusterID, policy.Id).
				DoAndReturn(func(_ context.Context, _, _ string, _ ...sdk.RequestEditorFn) (*http.Response, error) {
					return httpJSONResponse(t, http.StatusOK, policy), nil
				}).AnyTimes()

			var state *terraform.InstanceState
			if test.adopt {
				mockDefaultPolicyConflict(t, client, clusterID, policy)
			} else {
				prior.SetId(policy.Id)
				require.Empty(t, resource.ReadContext(t.Context(), prior, meta))
				state = prior.State()
				config["name"] = "renamed"
			}
			if test.removeDown {
				delete(behavior, fieldScaleDown)
			}
			diff, err := resource.Diff(t.Context(), state, terraform.NewResourceConfigRaw(config), meta)
			require.NoError(t, err)
			require.NotNil(t, diff)
			apply, err := schema.InternalMap(resource.Schema).Data(state, diff)
			require.NoError(t, err)
			liveBehavior.ScaleUp.Tolerance = test.liveUp

			client.EXPECT().WorkloadOptimizationAPIUpdateWorkloadScalingPolicy(
				gomock.Any(), clusterID, policy.Id, gomock.Any(),
			).DoAndReturn(func(
				_ context.Context, _, _ string,
				request sdk.WorkloadOptimizationAPIUpdateWorkloadScalingPolicyJSONRequestBody,
				_ ...sdk.RequestEditorFn,
			) (*http.Response, error) {
				assert.Equal(t, config["name"], request.Name)
				wire := hpaBehaviorJSON(t, request.HpaSettings)
				require.Contains(t, wire, "scaleUp")
				assert.Equal(t, test.wantUp, string(wire["scaleUp"]["tolerance"]))
				if test.removeDown {
					assert.NotContains(t, wire, "scaleDown")
				} else {
					assert.Equal(t, `"0.3"`, string(wire["scaleDown"]["tolerance"]))
				}
				policy.Name = request.Name
				policy.HpaSettings = request.HpaSettings
				return httpJSONResponse(t, http.StatusOK, policy), nil
			})

			if test.adopt {
				require.Empty(t, resource.CreateContext(t.Context(), apply, meta))
				require.Equal(t, policy.Id, apply.Id())
			} else {
				require.Empty(t, resource.UpdateContext(t.Context(), apply, meta))
			}
		})
	}
}

func TestWorkloadScalingPolicyHpaFailedLiveRead(t *testing.T) {
	tests := []struct {
		name       string
		status     int
		body       any
		readErr    error
		diagnostic string
	}{
		{
			name: "null body", status: http.StatusOK,
			diagnostic: "response does not contain the requested policy",
		},
		{
			name: "empty object", status: http.StatusOK, body: map[string]any{},
			diagnostic: "response does not contain the requested policy",
		},
		{
			name: "different policy", status: http.StatusOK, body: map[string]any{"id": "other"},
			diagnostic: "response does not contain the requested policy",
		},
		{
			name: "forbidden", status: http.StatusForbidden,
			diagnostic: "status=403",
		},
		{
			name: "cancelled", readErr: context.Canceled,
			diagnostic: "context canceled",
		},
	}
	for _, test := range tests {
		for _, operation := range []string{"update", "adopt"} {
			t.Run(operation+"/"+test.name, func(t *testing.T) {
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()

				config := hpaValidationConfig(2, 4, 1)
				clusterID := config[FieldClusterID].(string)
				policy := &sdk.WorkloadoptimizationV1WorkloadScalingPolicy{Id: "policy", Name: "example"}
				client := mock_sdk.NewMockClientInterface(gomock.NewController(t))
				meta := &ProviderConfig{api: &sdk.ClientWithResponses{ClientInterface: client}}

				read := client.EXPECT().WorkloadOptimizationAPIGetWorkloadScalingPolicy(gomock.Any(), clusterID, policy.Id)
				read.DoAndReturn(func(_ context.Context, _, _ string, _ ...sdk.RequestEditorFn) (*http.Response, error) {
					if test.readErr != nil {
						cancel()
						return nil, test.readErr
					}
					return httpJSONResponse(t, test.status, test.body), nil
				})

				resource := resourceWorkloadScalingPolicy()
				data := schema.TestResourceDataRaw(t, resource.Schema, config)
				apply := resourceWorkloadScalingPolicyCreate
				wantID := ""
				if operation == "adopt" {
					mockDefaultPolicyConflict(t, client, clusterID, policy)
				} else {
					wantID = policy.Id
					data.SetId(wantID)
					apply = resource.UpdateContext
				}

				diagnostics := apply(ctx, data, meta)
				assert.Equal(t, wantID, data.Id())
				require.True(t, diagnostics.HasError(), "expected an error diagnostic")
				assert.Contains(t, diagnostics[0].Summary, test.diagnostic)
			})
		}
	}
}

func TestWorkloadScalingPolicyRejectsEmptyID(t *testing.T) {
	tests := []struct {
		name  string
		adopt bool
	}{
		{name: "adopt default with HPA behavior", adopt: true},
		{name: "update without HPA behavior"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			resource := resourceWorkloadScalingPolicy()
			config := hpaValidationConfig(2, 4, 1)
			client := mock_sdk.NewMockClientInterface(gomock.NewController(t))
			meta := &ProviderConfig{api: &sdk.ClientWithResponses{ClientInterface: client}}

			apply := resourceWorkloadScalingPolicyUpdate
			if test.adopt {
				policy := &sdk.WorkloadoptimizationV1WorkloadScalingPolicy{Name: "example"}
				mockDefaultPolicyConflict(t, client, config[FieldClusterID].(string), policy)
				apply = resource.CreateContext
			} else {
				delete(config, FieldHpaSettings)
			}

			data := schema.TestResourceDataRaw(t, resource.Schema, config)
			diagnostics := apply(t.Context(), data, meta)
			require.True(t, diagnostics.HasError(), "expected an error diagnostic")
			assert.Contains(t, diagnostics[0].Summary, "empty ID")
			assert.Empty(t, data.Id())
		})
	}
}

func mockDefaultPolicyConflict(
	t *testing.T, client *mock_sdk.MockClientInterface, clusterID string,
	policy *sdk.WorkloadoptimizationV1WorkloadScalingPolicy,
) {
	t.Helper()
	client.EXPECT().WorkloadOptimizationAPICreateWorkloadScalingPolicy(gomock.Any(), clusterID, gomock.Any()).
		Return(httpJSONResponse(t, http.StatusConflict, nil), nil)
	summary := sdk.WorkloadoptimizationV1WorkloadScalingPolicy{Id: policy.Id, Name: policy.Name, IsDefault: true}
	list := sdk.WorkloadoptimizationV1ListWorkloadScalingPoliciesResponse{
		Items: []sdk.WorkloadoptimizationV1WorkloadScalingPolicy{summary},
	}
	client.EXPECT().WorkloadOptimizationAPIListWorkloadScalingPolicies(gomock.Any(), clusterID).
		Return(httpJSONResponse(t, http.StatusOK, list), nil)
}

func hpaBehaviorJSON(
	t *testing.T, settings *sdk.WorkloadoptimizationV1ScalingPolicyHPASettings,
) map[string]map[string]json.RawMessage {
	t.Helper()
	require.NotNil(t, settings)
	body, err := json.Marshal(settings.NativeHpaSpec.Behavior)
	require.NoError(t, err)
	var behavior map[string]map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(body, &behavior))
	return behavior
}

func TestWorkloadScalingPolicyHpaOutsideTerraform(t *testing.T) {
	resource := resourceWorkloadScalingPolicy()
	config := hpaValidationConfig(2, 4, 1)
	settings, err := expandHpaConfig(t, resource, config)
	require.NoError(t, err)
	delete(config, FieldHpaSettings)

	policy := workloadScalingPolicyFixture("00000000-0000-4000-8000-000000000002", "example")
	policy.ClusterId = config[FieldClusterID].(string)
	policy.HpaSettings = settings
	client := mock_sdk.NewMockClientInterface(gomock.NewController(t))
	meta := &ProviderConfig{api: &sdk.ClientWithResponses{ClientInterface: client}}
	client.EXPECT().WorkloadOptimizationAPIGetWorkloadScalingPolicy(gomock.Any(), policy.ClusterId, policy.Id).
		DoAndReturn(func(_ context.Context, _, _ string, _ ...sdk.RequestEditorFn) (*http.Response, error) {
			return httpJSONResponse(t, http.StatusOK, policy), nil
		}).Times(4)

	refreshAndPlan := func(data *schema.ResourceData, desired map[string]any) *terraform.InstanceDiff {
		t.Helper()
		require.Empty(t, resource.ReadContext(t.Context(), data, meta))
		require.Empty(t, data.Get(FieldHpaSettings))
		diff, err := resource.Diff(t.Context(), data.State(), terraform.NewResourceConfigRaw(desired), meta)
		require.NoError(t, err)
		return diff
	}
	data := schema.TestResourceDataRaw(t, resource.Schema, config)
	data.SetId(policy.Id)
	if diff := refreshAndPlan(data, config); diff != nil {
		require.NotContains(t, diff.Attributes, "hpa_settings.#")
	}

	imported := schema.TestResourceDataRaw(t, resource.Schema, nil)
	imported.SetId(policy.ClusterId + "/" + policy.Id)
	states, err := resource.Importer.StateContext(t.Context(), imported, meta)
	require.NoError(t, err)
	require.Len(t, states, 1)
	diff := refreshAndPlan(states[0], hpaValidationConfig(2, 4, 1))
	require.NotNil(t, diff)
	require.Contains(t, diff.Attributes, "hpa_settings.#")
	require.Equal(t, "1", diff.Attributes["hpa_settings.#"].New)

	settings.NativeHpaSpec.Metrics = []sdk.WorkloadoptimizationV1MetricSpec{{
		Type: lo.ToPtr(sdk.WorkloadoptimizationV1MetricSourceTypePODS),
		Pods: &sdk.WorkloadoptimizationV1PodsMetricSource{},
	}}
	source := dataSourceWorkloadScalingPolicy()
	result := schema.TestResourceDataRaw(t, source.Schema, map[string]any{
		FieldClusterID: policy.ClusterId, FieldPolicyID: policy.Id,
	})
	diagnostics := source.ReadContext(t.Context(), result, meta)
	require.False(t, diagnostics.HasError())
	require.Len(t, diagnostics, 1)
	require.Contains(t, diagnostics[0].Detail, "RESOURCE")
	require.Equal(t, policy.Name, result.Get("name"))
	require.Empty(t, result.Get(FieldHpaSettings))

	tracked := schema.TestResourceDataRaw(t, resource.Schema, hpaValidationConfig(2, 4, 1))
	tracked.SetId(policy.Id)
	diagnostics = resource.ReadContext(t.Context(), tracked, meta)
	require.True(t, diagnostics.HasError())
	require.Contains(t, diagnostics[0].Summary, "Restore RESOURCE metrics with UTILIZATION targets")
}

func TestWorkloadScalingPolicyPreservesUnmanagedHpa(t *testing.T) {
	resource := resourceWorkloadScalingPolicy()
	config := hpaValidationConfig(2, 4, 1)
	settings, err := expandHpaConfig(t, resource, config)
	require.NoError(t, err)
	delete(config, FieldHpaSettings)
	settings.NativeHpaSpec.MinReplicas = 0
	settings.NativeHpaSpec.Behavior.ScaleUp.Tolerance = lo.ToPtr("0.3")
	settings.NativeHpaSpec.Metrics = []sdk.WorkloadoptimizationV1MetricSpec{{
		Type: lo.ToPtr(sdk.WorkloadoptimizationV1MetricSourceTypePODS),
		Pods: &sdk.WorkloadoptimizationV1PodsMetricSource{
			Metric: sdk.WorkloadoptimizationV1MetricIdentifier{Name: "queue_depth", Selector: map[string]string{"queue": "jobs"}},
			Target: sdk.WorkloadoptimizationV1MetricTarget{Type: "AVERAGE_VALUE", Value: "10"},
		},
	}}

	for _, operation := range []string{"update", "adopt"} {
		t.Run(operation, func(t *testing.T) {
			clusterID := config[FieldClusterID].(string)
			policy := workloadScalingPolicyFixture("policy", "example")
			policy.ClusterId = clusterID
			policy.HpaSettings = settings
			client := mock_sdk.NewMockClientInterface(gomock.NewController(t))
			meta := &ProviderConfig{api: &sdk.ClientWithResponses{ClientInterface: client}}
			data := schema.TestResourceDataRaw(t, resource.Schema, config)
			apply := resourceWorkloadScalingPolicyUpdate
			if operation == "adopt" {
				mockDefaultPolicyConflict(t, client, clusterID, &policy)
				apply = resource.CreateContext
			} else {
				data.SetId(policy.Id)
			}

			client.EXPECT().WorkloadOptimizationAPIGetWorkloadScalingPolicy(gomock.Any(), clusterID, policy.Id).
				DoAndReturn(func(_ context.Context, _, _ string, _ ...sdk.RequestEditorFn) (*http.Response, error) {
					return httpJSONResponse(t, http.StatusOK, policy), nil
				}).Times(2)
			client.EXPECT().WorkloadOptimizationAPIUpdateWorkloadScalingPolicy(gomock.Any(), clusterID, policy.Id, gomock.Any()).
				DoAndReturn(func(
					_ context.Context, _, _ string,
					req sdk.WorkloadOptimizationAPIUpdateWorkloadScalingPolicyJSONRequestBody,
					_ ...sdk.RequestEditorFn,
				) (*http.Response, error) {
					wire, err := json.Marshal(req)
					require.NoError(t, err)
					var fields map[string]json.RawMessage
					require.NoError(t, json.Unmarshal(wire, &fields))
					want, err := json.Marshal(settings)
					require.NoError(t, err)
					require.JSONEq(t, string(want), string(fields["hpaSettings"]))
					return httpJSONResponse(t, http.StatusOK, policy), nil
				})

			require.Empty(t, apply(t.Context(), data, meta))
			require.Empty(t, data.Get(FieldHpaSettings))
		})
	}
}

func TestWorkloadScalingPolicyTracksHpaAcrossFailedUpdates(t *testing.T) {
	resource := resourceWorkloadScalingPolicy()
	client := mock_sdk.NewMockClientInterface(gomock.NewController(t))
	meta := &ProviderConfig{api: &sdk.ClientWithResponses{ClientInterface: client}}
	config := hpaValidationConfig(2, 4, 1)
	policy := workloadScalingPolicyFixture("policy", "example")
	policy.ClusterId = config[FieldClusterID].(string)
	settings, err := expandHpaConfig(t, resource, config)
	require.NoError(t, err)
	delete(config, FieldHpaSettings)

	prior := schema.TestResourceDataRaw(t, resource.Schema, config)
	prior.SetId(policy.Id)
	plan := func(state *terraform.InstanceState, cfg map[string]any, count string) *terraform.InstanceDiff {
		t.Helper()
		diff, err := resource.Diff(t.Context(), state, terraform.NewResourceConfigRaw(cfg), meta)
		require.NoError(t, err)
		require.NotNil(t, diff)
		require.Contains(t, diff.Attributes, "hpa_settings.#")
		require.Equal(t, count, diff.Attributes["hpa_settings.#"].New)
		return diff
	}
	get := func(code int) {
		t.Helper()
		client.EXPECT().WorkloadOptimizationAPIGetWorkloadScalingPolicy(gomock.Any(), policy.ClusterId, policy.Id).
			Return(httpJSONResponse(t, code, policy), nil)
	}
	apply := func(state *terraform.InstanceState, diff *terraform.InstanceDiff, code int) *terraform.InstanceState {
		t.Helper()
		client.EXPECT().WorkloadOptimizationAPIUpdateWorkloadScalingPolicy(
			gomock.Any(), policy.ClusterId, policy.Id, gomock.Any(),
		).Return(httpJSONResponse(t, code, policy), nil)
		next, diagnostics := resource.Apply(t.Context(), state, diff, meta)
		require.True(t, diagnostics.HasError())
		require.Contains(t, diagnostics[0].Summary, "status=403")
		get(http.StatusOK)
		refreshed, diagnostics := resource.RefreshWithoutUpgrade(t.Context(), next, meta)
		require.False(t, diagnostics.HasError())
		return refreshed
	}

	get(http.StatusOK)
	policy.HpaSettings = settings
	get(http.StatusForbidden)
	enable := plan(prior.State(), hpaValidationConfig(2, 4, 1), "1")
	tracked := apply(prior.State(), enable, http.StatusOK)
	retry := apply(tracked, plan(tracked, config, "0"), http.StatusForbidden)
	plan(retry, config, "0")
}
