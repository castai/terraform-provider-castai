package castai

import (
	"fmt"
	"math"
	"strconv"

	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/validation"
	"github.com/samber/lo"

	"github.com/castai/terraform-provider-castai/castai/sdk"
)

const (
	fieldNativeHpaSpec              = "native_hpa_spec"
	fieldTakeOwnership              = "take_ownership"
	fieldMinReplicas                = "min_replicas"
	fieldMaxReplicas                = "max_replicas"
	fieldMetrics                    = "metrics"
	fieldBehavior                   = "behavior"
	fieldScaleUp                    = "scale_up"
	fieldScaleDown                  = "scale_down"
	fieldStabilizationWindowSeconds = "stabilization_window_seconds"
	fieldSelectPolicy               = "select_policy"
	fieldPeriodSeconds              = "period_seconds"
	fieldPolicies                   = "policies"
	fieldResource                   = "resource"
	fieldTarget                     = "target"

	defaultScaleUpWindowSeconds   = 0
	defaultScaleDownWindowSeconds = 300
	maxStabilizationWindowSeconds = 3600
	maxScalingPolicyPeriodSeconds = 1800

	nativeHpaPath   = FieldHpaSettings + ".0." + fieldNativeHpaSpec + ".0"
	hpaBehaviorPath = nativeHpaPath + "." + fieldBehavior
	hpaMetricsPath  = nativeHpaPath + "." + fieldMetrics
)

func hpaSettingsSchema() *schema.Schema {
	return &schema.Schema{
		Type:        schema.TypeList,
		Optional:    true,
		MaxItems:    1,
		Description: "Configures native Kubernetes horizontal pod autoscaling for workloads using this policy.",
		Elem: &schema.Resource{Schema: map[string]*schema.Schema{
			"management_option": {
				Type:             schema.TypeString,
				Required:         true,
				Description:      "Defines whether CAST AI observes or manages horizontal pod autoscaling.",
				ValidateDiagFunc: validation.ToDiagFunc(validation.StringInSlice([]string{"READ_ONLY", "MANAGED"}, false)),
			},
			fieldTakeOwnership: {
				Type:        schema.TypeBool,
				Required:    true,
				Description: "Allows CAST AI to take ownership of eligible existing HPAs.",
			},
			fieldNativeHpaSpec: nativeHpaSpecSchema(),
		}},
	}
}

func nativeHpaSpecSchema() *schema.Schema {
	return &schema.Schema{
		Type:        schema.TypeList,
		Required:    true,
		MaxItems:    1,
		Description: "Native Kubernetes HPA specification.",
		Elem: &schema.Resource{Schema: map[string]*schema.Schema{
			fieldMinReplicas: {
				Type:             schema.TypeInt,
				Required:         true,
				Description:      "Minimum number of replicas, from 1 through 2147483647. Must be less than or equal to max_replicas.",
				ValidateDiagFunc: validation.ToDiagFunc(validation.IntBetween(1, math.MaxInt32)),
			},
			fieldMaxReplicas: {
				Type:             schema.TypeInt,
				Required:         true,
				Description:      "Maximum number of replicas, from 1 through 2147483647.",
				ValidateDiagFunc: validation.ToDiagFunc(validation.IntBetween(1, math.MaxInt32)),
			},
			fieldMetrics: {
				Type:        schema.TypeList,
				Required:    true,
				MinItems:    1,
				Description: "Resource utilization metrics used by the HPA.",
				Elem:        hpaMetricSchema(),
			},
			fieldBehavior: hpaBehaviorSchema(),
		}},
	}
}

func hpaMetricSchema() *schema.Resource {
	return &schema.Resource{Schema: map[string]*schema.Schema{
		FieldLimitStrategyType: {
			Type:             schema.TypeString,
			Required:         true,
			ValidateDiagFunc: validation.ToDiagFunc(validation.StringInSlice([]string{"RESOURCE"}, false)),
		},
		fieldResource: {
			Type:     schema.TypeList,
			Required: true,
			MaxItems: 1,
			Elem: &schema.Resource{Schema: map[string]*schema.Schema{
				"name": {
					Type:         schema.TypeString,
					Required:     true,
					ValidateFunc: validation.StringIsNotEmpty,
				},
				fieldTarget: hpaMetricTargetSchema(),
			}},
		},
	}}
}

func hpaMetricTargetSchema() *schema.Schema {
	return &schema.Schema{
		Type:     schema.TypeList,
		Required: true,
		MaxItems: 1,
		Elem: &schema.Resource{Schema: map[string]*schema.Schema{
			FieldLimitStrategyType: {
				Type:             schema.TypeString,
				Required:         true,
				ValidateDiagFunc: validation.ToDiagFunc(validation.StringInSlice([]string{"UTILIZATION"}, false)),
			},
			"value": {
				Type:             schema.TypeString,
				Required:         true,
				Description:      "Target utilization as a whole percentage from 1 through 2147483647, without a percent sign.",
				ValidateDiagFunc: validation.ToDiagFunc(validateHpaUtilization),
			},
		}},
	}
}

func validateHpaUtilization(value any, key string) ([]string, []error) {
	s, _ := value.(string)
	percent, err := strconv.ParseUint(s, 10, 31)
	if err != nil || percent == 0 {
		return nil, []error{fmt.Errorf("%s must be a whole percentage from 1 through %d, without a percent sign", key, math.MaxInt32)}
	}
	return nil, nil
}

func hpaBehaviorSchema() *schema.Schema {
	return &schema.Schema{
		Type:     schema.TypeList,
		Optional: true,
		MaxItems: 1,
		Description: "Scaling behavior. Specify at least one of scale_up or scale_down when this block is present. " +
			"Terraform cannot configure tolerance. Updates preserve live tolerance for each retained direction. " +
			"Removing a direction or the entire behavior block also drops its tolerance from the request.",
		Elem: &schema.Resource{Schema: map[string]*schema.Schema{
			fieldScaleUp:   hpaScalingRulesSchema(defaultScaleUpWindowSeconds),
			fieldScaleDown: hpaScalingRulesSchema(defaultScaleDownWindowSeconds),
		}},
	}
}

func hpaScalingRulesSchema(defaultWindowSeconds int) *schema.Schema {
	policies := &schema.Resource{Schema: map[string]*schema.Schema{
		FieldLimitStrategyType: {
			Type:     schema.TypeString,
			Required: true,
			ValidateDiagFunc: validation.ToDiagFunc(validation.StringInSlice([]string{
				"PODS_SCALING_POLICY",
				"PERCENT_SCALING_POLICY",
			}, false)),
		},
		"value": {
			Type:             schema.TypeInt,
			Required:         true,
			Description:      "Scaling policy value, from 1 through 2147483647.",
			ValidateDiagFunc: validation.ToDiagFunc(validation.IntBetween(1, math.MaxInt32)),
		},
		fieldPeriodSeconds: {
			Type:             schema.TypeInt,
			Required:         true,
			Description:      "Scaling policy period in seconds, from 1 through 1800.",
			ValidateDiagFunc: validation.ToDiagFunc(validation.IntBetween(1, maxScalingPolicyPeriodSeconds)),
		},
	}}

	return &schema.Schema{
		Type:     schema.TypeList,
		Optional: true,
		MaxItems: 1,
		AtLeastOneOf: []string{
			hpaBehaviorPath + ".0." + fieldScaleUp,
			hpaBehaviorPath + ".0." + fieldScaleDown,
		},
		Elem: &schema.Resource{Schema: map[string]*schema.Schema{
			fieldStabilizationWindowSeconds: {
				Type:             schema.TypeInt,
				Optional:         true,
				Default:          defaultWindowSeconds,
				Description:      "Stabilization window in seconds, from 0 through 3600. Defaults to 0 for scale_up and 300 for scale_down.",
				ValidateDiagFunc: validation.ToDiagFunc(validation.IntBetween(0, maxStabilizationWindowSeconds)),
			},
			fieldSelectPolicy: {
				Type:     schema.TypeString,
				Optional: true,
				ValidateDiagFunc: validation.ToDiagFunc(validation.StringInSlice([]string{
					"MAX_CHANGE_POLICY_SELECT",
					"MIN_CHANGE_POLICY_SELECT",
					"DISABLED_POLICY_SELECT",
				}, false)),
			},
			fieldPolicies: {
				Type:     schema.TypeList,
				Optional: true,
				Elem:     policies,
			},
		}},
	}
}

func validateHpaReplicaBounds(minReplicas, maxReplicas int) error {
	if maxReplicas < minReplicas {
		return fmt.Errorf("%s.max_replicas must be greater than or equal to min_replicas", nativeHpaPath)
	}
	return nil
}

func hpaIntInRange(value any, field string, min, max int) (int, error) {
	n, ok := value.(int)
	if !ok {
		return 0, fmt.Errorf("%s must be an integer", field)
	}
	if n < min || n > max {
		return 0, fmt.Errorf("%s must be between %d and %d, got %d", field, min, max, n)
	}
	return n, nil
}

func toHpaSettings(setting map[string]any) (*sdk.WorkloadoptimizationV1ScalingPolicyHPASettings, error) {
	if len(setting) == 0 {
		return nil, nil
	}
	native := getFirstElem(setting, fieldNativeHpaSpec)
	if native == nil {
		return nil, fmt.Errorf("%s.0.%s is required", FieldHpaSettings, fieldNativeHpaSpec)
	}
	minReplicas, err := hpaIntInRange(native[fieldMinReplicas], nativeHpaPath+"."+fieldMinReplicas, 1, math.MaxInt32)
	if err != nil {
		return nil, err
	}
	maxReplicas, err := hpaIntInRange(native[fieldMaxReplicas], nativeHpaPath+"."+fieldMaxReplicas, 1, math.MaxInt32)
	if err != nil {
		return nil, err
	}
	if err := validateHpaReplicaBounds(minReplicas, maxReplicas); err != nil {
		return nil, err
	}

	metrics, err := toHpaMetrics(native[fieldMetrics])
	if err != nil {
		return nil, err
	}
	behavior, err := toHpaBehavior(native[fieldBehavior])
	if err != nil {
		return nil, err
	}

	return &sdk.WorkloadoptimizationV1ScalingPolicyHPASettings{
		ManagementOption: sdk.WorkloadoptimizationV1ManagementOption(setting["management_option"].(string)),
		TakeOwnership:    setting[fieldTakeOwnership].(bool),
		NativeHpaSpec: sdk.WorkloadoptimizationV1ScalingPolicyNativeHPASpec{
			MinReplicas: int32(minReplicas),
			MaxReplicas: int32(maxReplicas),
			Metrics:     metrics,
			Behavior:    behavior,
		},
	}, nil
}

func toHpaMetrics(value any) ([]sdk.WorkloadoptimizationV1MetricSpec, error) {
	raw, _ := value.([]any)
	metrics := make([]sdk.WorkloadoptimizationV1MetricSpec, 0, len(raw))
	for i, item := range raw {
		path := fmt.Sprintf("%s.%d", hpaMetricsPath, i)
		metric, ok := item.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("%s must be an object", path)
		}
		resource := getFirstElem(metric, fieldResource)
		if resource == nil {
			return nil, fmt.Errorf("%s.resource is required", path)
		}
		target := getFirstElem(resource, fieldTarget)
		if target == nil {
			return nil, fmt.Errorf("%s.resource.0.target is required", path)
		}
		if _, errs := validateHpaUtilization(target["value"], path+".resource.0.target.0.value"); len(errs) != 0 {
			return nil, errs[0]
		}
		metricType := sdk.WorkloadoptimizationV1MetricSourceType(metric[FieldLimitStrategyType].(string))
		metrics = append(metrics, sdk.WorkloadoptimizationV1MetricSpec{
			Type: &metricType,
			Resource: &sdk.WorkloadoptimizationV1ResourceMetricSource{
				Name: resource["name"].(string),
				Target: sdk.WorkloadoptimizationV1MetricTarget{
					Type:  sdk.WorkloadoptimizationV1MetricTargetType(target[FieldLimitStrategyType].(string)),
					Value: target["value"].(string),
				},
			},
		})
	}
	return metrics, nil
}

func toHpaBehavior(value any) (*sdk.WorkloadoptimizationV1HorizontalPodAutoscalerBehavior, error) {
	raw, _ := value.([]any)
	if len(raw) == 0 {
		return nil, nil
	}
	behavior, _ := raw[0].(map[string]any)
	scaleUp, err := toHpaScalingRules(getFirstElem(behavior, fieldScaleUp))
	if err != nil {
		return nil, fmt.Errorf("%s.0.%s.0.%w", hpaBehaviorPath, fieldScaleUp, err)
	}
	scaleDown, err := toHpaScalingRules(getFirstElem(behavior, fieldScaleDown))
	if err != nil {
		return nil, fmt.Errorf("%s.0.%s.0.%w", hpaBehaviorPath, fieldScaleDown, err)
	}
	if scaleUp == nil && scaleDown == nil {
		return nil, fmt.Errorf("%s: specify at least one of scale_up or scale_down", hpaBehaviorPath)
	}
	return &sdk.WorkloadoptimizationV1HorizontalPodAutoscalerBehavior{
		ScaleUp:   scaleUp,
		ScaleDown: scaleDown,
	}, nil
}

func preserveHpaTolerances(
	requested *sdk.WorkloadoptimizationV1HorizontalPodAutoscalerBehavior,
	live *sdk.WorkloadoptimizationV1ScalingPolicyHPASettings,
) {
	if live == nil || live.NativeHpaSpec.Behavior == nil {
		return
	}
	behavior := live.NativeHpaSpec.Behavior
	if requested.ScaleUp != nil && behavior.ScaleUp != nil {
		requested.ScaleUp.Tolerance = behavior.ScaleUp.Tolerance
	}
	if requested.ScaleDown != nil && behavior.ScaleDown != nil {
		requested.ScaleDown.Tolerance = behavior.ScaleDown.Tolerance
	}
}

func toHpaScalingRules(value map[string]any) (*sdk.WorkloadoptimizationV1HPAScalingRules, error) {
	if value == nil {
		return nil, nil
	}
	rules := &sdk.WorkloadoptimizationV1HPAScalingRules{}
	if rawWindow, ok := value[fieldStabilizationWindowSeconds]; ok {
		window, err := hpaIntInRange(rawWindow, fieldStabilizationWindowSeconds, 0, maxStabilizationWindowSeconds)
		if err != nil {
			return nil, err
		}
		rules.StabilizationWindowSeconds = lo.ToPtr(int32(window))
	}
	if selectPolicy, ok := value[fieldSelectPolicy].(string); ok && selectPolicy != "" {
		rules.SelectPolicy = lo.ToPtr(sdk.WorkloadoptimizationV1ScalingPolicySelect(selectPolicy))
	}
	rawPolicies, _ := value[fieldPolicies].([]any)
	if len(rawPolicies) == 0 {
		return rules, nil
	}
	policies := make([]sdk.WorkloadoptimizationV1HPAScalingPolicy, 0, len(rawPolicies))
	for i, item := range rawPolicies {
		policy := item.(map[string]any)
		policyValue, err := hpaIntInRange(policy["value"], "value", 1, math.MaxInt32)
		if err != nil {
			return nil, fmt.Errorf("%s.%d.%w", fieldPolicies, i, err)
		}
		period, err := hpaIntInRange(policy[fieldPeriodSeconds], fieldPeriodSeconds, 1, maxScalingPolicyPeriodSeconds)
		if err != nil {
			return nil, fmt.Errorf("%s.%d.%w", fieldPolicies, i, err)
		}
		policies = append(policies, sdk.WorkloadoptimizationV1HPAScalingPolicy{
			Type:          sdk.WorkloadoptimizationV1HPAScalingPolicyType(policy[FieldLimitStrategyType].(string)),
			Value:         int32(policyValue),
			PeriodSeconds: int32(period),
		})
	}
	rules.Policies = &policies
	return rules, nil
}

func toHpaSettingsMap(settings *sdk.WorkloadoptimizationV1ScalingPolicyHPASettings) ([]map[string]any, error) {
	if settings == nil {
		return nil, nil
	}
	metrics, err := toHpaMetricsMap(settings.NativeHpaSpec.Metrics)
	if err != nil {
		return nil, err
	}
	native := map[string]any{
		fieldMinReplicas: int(settings.NativeHpaSpec.MinReplicas),
		fieldMaxReplicas: int(settings.NativeHpaSpec.MaxReplicas),
		fieldMetrics:     metrics,
	}
	if behavior := toHpaBehaviorMap(settings.NativeHpaSpec.Behavior); behavior != nil {
		native[fieldBehavior] = behavior
	}
	return []map[string]any{{
		"management_option": string(settings.ManagementOption),
		fieldTakeOwnership:  settings.TakeOwnership,
		fieldNativeHpaSpec:  []map[string]any{native},
	}}, nil
}

func toHpaMetricsMap(metrics []sdk.WorkloadoptimizationV1MetricSpec) ([]map[string]any, error) {
	result := make([]map[string]any, 0, len(metrics))
	for i, metric := range metrics {
		if metric.Type == nil || *metric.Type != sdk.WorkloadoptimizationV1MetricSourceType("RESOURCE") || metric.Resource == nil {
			return nil, fmt.Errorf("%s.%d: only RESOURCE metrics are supported", hpaMetricsPath, i)
		}
		if metric.Resource.Target.Type != sdk.WorkloadoptimizationV1MetricTargetType("UTILIZATION") {
			return nil, fmt.Errorf("%s.%d.resource.0.target.0.type: only UTILIZATION targets are supported", hpaMetricsPath, i)
		}
		result = append(result, map[string]any{
			FieldLimitStrategyType: string(*metric.Type),
			fieldResource: []map[string]any{{
				"name": metric.Resource.Name,
				fieldTarget: []map[string]any{{
					FieldLimitStrategyType: string(metric.Resource.Target.Type),
					"value":                metric.Resource.Target.Value,
				}},
			}},
		})
	}
	return result, nil
}

func toHpaBehaviorMap(behavior *sdk.WorkloadoptimizationV1HorizontalPodAutoscalerBehavior) []map[string]any {
	if behavior == nil {
		return nil
	}
	result := map[string]any{}
	scaleUp := toHpaScalingRulesMap(behavior.ScaleUp, defaultScaleUpWindowSeconds)
	if scaleUp != nil {
		result[fieldScaleUp] = scaleUp
	}
	scaleDown := toHpaScalingRulesMap(behavior.ScaleDown, defaultScaleDownWindowSeconds)
	if scaleDown != nil {
		result[fieldScaleDown] = scaleDown
	}
	if len(result) == 0 {
		return nil
	}
	return []map[string]any{result}
}

func toHpaScalingRulesMap(rules *sdk.WorkloadoptimizationV1HPAScalingRules, defaultWindowSeconds int) []map[string]any {
	if rules == nil {
		return nil
	}
	result := map[string]any{fieldStabilizationWindowSeconds: defaultWindowSeconds}
	if rules.StabilizationWindowSeconds != nil {
		result[fieldStabilizationWindowSeconds] = int(*rules.StabilizationWindowSeconds)
	}
	if rules.SelectPolicy != nil {
		result[fieldSelectPolicy] = string(*rules.SelectPolicy)
	}
	if rules.Policies != nil {
		policies := make([]map[string]any, 0, len(*rules.Policies))
		for _, policy := range *rules.Policies {
			policies = append(policies, map[string]any{
				FieldLimitStrategyType: string(policy.Type),
				"value":                int(policy.Value),
				fieldPeriodSeconds:     int(policy.PeriodSeconds),
			})
		}
		result[fieldPolicies] = policies
	}
	return []map[string]any{result}
}
