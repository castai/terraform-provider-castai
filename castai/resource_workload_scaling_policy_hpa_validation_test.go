package castai

import (
	"math"
	"strconv"
	"testing"

	"github.com/hashicorp/go-cty/cty"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	"github.com/hashicorp/terraform-plugin-sdk/v2/terraform"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/castai/terraform-provider-castai/castai/sdk"
)

func TestWorkloadScalingPolicyHpaReplicaBounds(t *testing.T) {
	resource := resourceWorkloadScalingPolicy()
	config := hpaValidationConfig(2, 1, 1)

	t.Run("reversed bounds", func(t *testing.T) {
		planned := terraform.NewResourceConfigRaw(config)
		_, err := resource.Diff(t.Context(), nil, planned, nil)
		const message = "hpa_settings.0.native_hpa_spec.0.max_replicas must be greater than or equal to min_replicas"
		require.EqualError(t, err, message)

		_, err = expandHpaConfig(t, resource, config)
		require.EqualError(t, err, message)
	})

	t.Run("unknown max_replicas", func(t *testing.T) {
		data := schema.TestResourceDataRaw(t, resource.Schema, config)
		data.SetId("example")
		coreSchema := resource.CoreConfigSchema()
		configValue, err := data.State().AttrsAsObjectValue(coreSchema.ImpliedType())
		require.NoError(t, err)

		maxPath := cty.GetAttrPath(FieldHpaSettings).IndexInt(0).
			GetAttr(fieldNativeHpaSpec).IndexInt(0).GetAttr(fieldMaxReplicas)
		configValue, err = cty.Transform(configValue, func(path cty.Path, value cty.Value) (cty.Value, error) {
			if path.Equals(maxPath) {
				return cty.UnknownVal(cty.Number), nil
			}
			return value, nil
		})
		require.NoError(t, err)

		planned := terraform.NewResourceConfigShimmed(configValue, coreSchema)
		diff, err := resource.Diff(t.Context(), nil, planned, nil)
		require.NoError(t, err)
		require.NotNil(t, diff)
		maxDiff := diff.Attributes["hpa_settings.0.native_hpa_spec.0.max_replicas"]
		require.NotNil(t, maxDiff)
		require.True(t, maxDiff.NewComputed)
	})
}

func TestWorkloadScalingPolicyHpaInt32Limits(t *testing.T) {
	if strconv.IntSize < 64 {
		t.Skip("requires 64-bit Terraform integers")
	}
	tooLarge := int64(1)<<32 | 1
	overflow := int(tooLarge)
	resource := resourceWorkloadScalingPolicy()
	for _, test := range []struct {
		field           string
		min, max, value int
	}{
		{fieldMinReplicas, overflow, overflow, 1},
		{fieldMaxReplicas, 2, overflow, 1},
		{"value", 2, 4, overflow},
	} {
		t.Run(test.field, func(t *testing.T) {
			config := hpaValidationConfig(test.min, test.max, test.value)
			diagnostics := resource.Validate(terraform.NewResourceConfigRaw(config))
			assert.True(t, diagnostics.HasError(), "schema accepted an out-of-range value")

			_, err := expandHpaConfig(t, resource, config)
			assert.ErrorContains(t, err, test.field)
		})
	}

	config := hpaValidationConfig(math.MaxInt32, math.MaxInt32, math.MaxInt32)
	require.False(t, resource.Validate(terraform.NewResourceConfigRaw(config)).HasError())
	settings, err := expandHpaConfig(t, resource, config)
	require.NoError(t, err)
	require.Equal(t, int32(math.MaxInt32), settings.NativeHpaSpec.MinReplicas)
	require.Equal(t, int32(math.MaxInt32), settings.NativeHpaSpec.MaxReplicas)
	require.Equal(t, int32(math.MaxInt32), (*settings.NativeHpaSpec.Behavior.ScaleUp.Policies)[0].Value)
}

func expandHpaConfig(
	t *testing.T,
	resource *schema.Resource,
	config map[string]any,
) (*sdk.WorkloadoptimizationV1ScalingPolicyHPASettings, error) {
	t.Helper()
	data := schema.TestResourceDataRaw(t, resource.Schema, config)
	return toHpaSettings(toSection(data, FieldHpaSettings))
}

func hpaValidationConfig(min, max, value int) map[string]any {
	cpu := map[string]any{
		"name":      "cpu",
		fieldTarget: []any{map[string]any{FieldLimitStrategyType: "UTILIZATION", "value": "80"}},
	}
	policy := map[string]any{
		FieldLimitStrategyType: "PODS_SCALING_POLICY",
		"value":                value,
		"period_seconds":       60,
	}
	spec := map[string]any{
		fieldMinReplicas: min,
		fieldMaxReplicas: max,
		fieldMetrics: []any{map[string]any{
			FieldLimitStrategyType: "RESOURCE",
			fieldResource:          []any{cpu},
		}},
		fieldBehavior: []any{map[string]any{
			fieldScaleUp: []any{map[string]any{fieldPolicies: []any{policy}}},
		}},
	}
	return map[string]any{
		FieldClusterID:      "00000000-0000-4000-8000-000000000001",
		"name":              "example",
		FieldApplyType:      "IMMEDIATE",
		"cpu":               []any{map[string]any{"function": "MAX"}},
		"memory":            []any{map[string]any{"function": "MAX"}},
		"management_option": "MANAGED",
		FieldHpaSettings: []any{map[string]any{
			"management_option": "READ_ONLY",
			fieldTakeOwnership:  false,
			fieldNativeHpaSpec:  []any{spec},
		}},
	}
}

func TestWorkloadScalingPolicyHpaBehaviorValidation(t *testing.T) {
	resource := resourceWorkloadScalingPolicy()
	config := hpaValidationConfig(2, 4, 1)
	native := getFirstElem(getFirstElem(config, FieldHpaSettings), fieldNativeHpaSpec)
	native[fieldBehavior] = []any{map[string]any{}}

	diagnostics := resource.Validate(terraform.NewResourceConfigRaw(config))
	require.NotEmpty(t, diagnostics)
	assert.Contains(t, diagnostics[0].Detail, "must be specified")
	_, err := expandHpaConfig(t, resource, config)
	assert.ErrorContains(t, err, "scale_up or scale_down")

	delete(native, fieldBehavior)
	require.False(t, resource.Validate(terraform.NewResourceConfigRaw(config)).HasError())
	settings, err := expandHpaConfig(t, resource, config)
	require.NoError(t, err)
	require.Nil(t, settings.NativeHpaSpec.Behavior)
}

func TestWorkloadScalingPolicyHpaRuleBounds(t *testing.T) {
	for _, window := range []int{-1, 3601} {
		_, err := toHpaScalingRules(map[string]any{fieldStabilizationWindowSeconds: window})
		assert.ErrorContains(t, err, "stabilization_window_seconds must be between 0 and 3600")
	}

	for _, period := range []int{0, 1801} {
		policy := map[string]any{
			FieldLimitStrategyType: "PODS_SCALING_POLICY",
			"value":                1,
			"period_seconds":       period,
		}
		_, err := toHpaScalingRules(map[string]any{fieldPolicies: []any{policy}})
		assert.ErrorContains(t, err, "period_seconds must be between 1 and 1800")
	}
}

func TestWorkloadScalingPolicyHpaResourceTargets(t *testing.T) {
	resource := resourceWorkloadScalingPolicy()
	config := hpaValidationConfig(0, 4, 1)
	reject := func(field string) {
		t.Helper()
		assert.True(t, resource.Validate(terraform.NewResourceConfigRaw(config)).HasError())
		_, err := expandHpaConfig(t, resource, config)
		assert.ErrorContains(t, err, field)
	}
	reject("min_replicas")

	spec := getFirstElem(getFirstElem(config, FieldHpaSettings), fieldNativeHpaSpec)
	spec[fieldMinReplicas] = 1
	metric := getFirstElem(spec, fieldMetrics)
	target := getFirstElem(getFirstElem(metric, fieldResource), fieldTarget)
	for _, value := range []string{"", "0", "-1", "+1", "1.5", "80%", " 1", "2147483648"} {
		target["value"] = value
		reject("metrics.0.resource.0.target.0.value")
	}

	target["value"] = "2147483647"
	require.False(t, resource.Validate(terraform.NewResourceConfigRaw(config)).HasError())
	settings, err := expandHpaConfig(t, resource, config)
	require.NoError(t, err)
	require.Equal(t, "2147483647", settings.NativeHpaSpec.Metrics[0].Resource.Target.Value)
}
