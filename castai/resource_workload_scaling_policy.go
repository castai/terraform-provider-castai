package castai

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/cenkalti/backoff/v4"
	"github.com/samber/lo"

	"github.com/google/uuid"
	"github.com/hashicorp/terraform-plugin-log/tflog"
	"github.com/hashicorp/terraform-plugin-sdk/v2/diag"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/validation"

	"github.com/hashicorp/go-cty/cty"

	"github.com/castai/terraform-provider-castai/castai/sdk"
)

const (
	createTimeout = 120 * time.Second
)

const (
	minResourceMultiplierValue      = 1.0
	minApplyThresholdValue          = 0.01
	maxApplyThresholdValue          = 2.5
	defaultApplyThresholdPercentage = 0.1
	defaultConfidenceThreshold      = 0.9
	minNumeratorValue               = 0.0
	maxExponentValue                = 1.
	minExponentValue                = 0.
	defaultApplyType                = "IMMEDIATE"

	// CPU stall defaults
	defaultCPUStallMinPressuredPodPct = 50.0
	defaultCPUStallThresholdPct       = 10.0

	// Default constraint min values
	defaultCPUConstraintMin    = 0.01
	defaultMemoryConstraintMin = 10
)

const (
	FieldLimitStrategy                                    = "limit"
	FieldLimitStrategyType                                = "type"
	FieldLimitStrategyMultiplier                          = "multiplier"
	FieldLimitStrategyOnlyIfOriginalExist                 = "only_if_original_exist"
	FieldLimitStrategyOnlyIfOriginalLower                 = "only_if_original_lower"
	FieldConfidence                                       = "confidence"
	FieldExcludedContainers                               = "excluded_containers"
	FieldHpaSettings                                      = "hpa_settings"
	FieldHpaConverters                                    = "hpa_converters"
	FieldHpaConverterType                                 = "type"
	FieldHpaConverterTypeAverageValueFromOriginalRequests = "AVERAGE_VALUE_FROM_ORIGINAL_REQUESTS"
	FieldRolloutBehavior                                  = "rollout_behavior"
	FieldRolloutBehaviorType                              = "type"
	FieldRolloutBehaviorNoDisruptionType                  = "NO_DISRUPTION"
	FieldRolloutBehaviorUnspecifiedType                   = "UNSPECIFIED"
	FieldRolloutBehaviorPreferOneByOneType                = "prefer_one_by_one"
	FieldRolloutBehaviorDelaySeconds                      = "delay_seconds"
	FieldJVM                                              = "jvm"
	FieldPredictiveScaling                                = "predictive_scaling"
	FieldScope                                            = "scope"
	FieldScopePreset                                      = "preset"
	FieldMemoryEvent                                      = "memory_event"
	FieldApplyType                                        = "apply_type"
	FieldConfidenceThreshold                              = "threshold"
	DeprecatedFieldApplyThreshold                         = "apply_threshold"
	FieldApplyThresholdStrategy                           = "apply_threshold_strategy"
	FieldApplyThresholdStrategyType                       = "type"
	FieldApplyThresholdStrategyPercentage                 = "percentage"
	FieldApplyThresholdStrategyNumerator                  = "numerator"
	FieldApplyThresholdStrategyDenominator                = "denominator"
	FieldApplyThresholdStrategyExponent                   = "exponent"
	FieldApplyThresholdStrategyPercentageType             = "PERCENTAGE"
	FieldApplyThresholdStrategyDefaultAdaptiveType        = "DEFAULT_ADAPTIVE"
	FieldApplyThresholdStrategyCustomAdaptiveType         = "CUSTOM_ADAPTIVE"
	FieldAssignmentRules                                  = "assignment_rules"
	FieldAnomalyDetection                                 = "anomaly_detection"
	FieldAnomalyDetectionCpuPressure                      = "cpu_pressure"
	FieldAnomalyDetectionInfiniteMemoryScaling            = "infinite_memory_scaling"
	FieldInfiniteMemoryScalingEnabled                     = "enabled"
	FieldCpuStallThresholdPercentage                      = "cpu_stall_threshold_percentage"
	FieldMinPressuredPodPercentage                        = "min_pressured_pod_percentage"
	FieldConstraints                                      = "constraints"

	FieldStartupTwoPhaseRecommendations                  = "two_phase_recommendations"
	FieldStartupTwoPhaseRecommendationsEnabled           = "enabled"
	FieldStartupTwoPhaseRecommendationsRequestsOnStartup = "requests_on_startup"
	FieldStartupTwoPhaseRecommendationsCpuCores          = "cpu_cores"
	FieldStartupTwoPhaseRecommendationsMemoryGib         = "memory_gib"
)

const (
	K8sLabelInOperator           = "In"
	K8sLabelNotInOperator        = "NotIn"
	K8sLabelExistsOperator       = "Exists"
	K8sLabelDoesNotExistOperator = "DoesNotExist"
	K8sLabelContainsOperator     = "Contains"
	K8sLabelRegexOperator        = "Regex"
)

var (
	k8sNameRegex = regexp.MustCompile("^[a-z0-9A-Z][a-z0-9A-Z._-]{0,61}[a-z0-9A-Z]$")
)

func resourceWorkloadScalingPolicy() *schema.Resource {
	return &schema.Resource{
		CreateContext: resourceWorkloadScalingPolicyCreate,
		ReadContext:   resourceWorkloadScalingPolicyRead,
		UpdateContext: resourceWorkloadScalingPolicyUpdate,
		DeleteContext: resourceWorkloadScalingPolicyDelete,
		CustomizeDiff: resourceWorkloadScalingPolicyDiff,
		Importer: &schema.ResourceImporter{
			StateContext: workloadScalingPolicyImporter,
		},
		Description: "Manage workload scaling policy. Scaling policy [reference](https://docs.cast.ai/docs/woop-scaling-policies)\n\n" +
			"Import leaves native HPA settings out of state. Until you configure hpa_settings, updates preserve the live settings. " +
			"Removing a previously configured block requests removal of those settings.\n\n" +
			"If a tracked HPA uses unsupported metrics, refresh fails. Restore RESOURCE metrics with UTILIZATION targets in CAST AI before refreshing.",
		Schema: map[string]*schema.Schema{
			FieldClusterID: {
				Type:             schema.TypeString,
				Required:         true,
				ForceNew:         true,
				Description:      "CAST AI cluster id",
				ValidateDiagFunc: validation.ToDiagFunc(validation.IsUUID),
			},
			FieldAssignmentRules: {
				Type:        schema.TypeList,
				Optional:    true,
				Description: "Allows defining conditions for automatically assigning workloads to this scaling policy.",
				Elem: &schema.Resource{
					Schema: map[string]*schema.Schema{
						"rules": {
							Type:     schema.TypeList,
							Required: true,
							Elem: &schema.Resource{
								Schema: map[string]*schema.Schema{
									"namespace": {
										Type:        schema.TypeList,
										Optional:    true,
										MaxItems:    1,
										Description: "Allows assigning a scaling policy based on the workload's namespace.",
										Elem: &schema.Resource{
											Schema: map[string]*schema.Schema{
												"names": {
													Type:        schema.TypeList,
													Optional:    true,
													Description: "Defines matching by namespace names.",
													Elem:        &schema.Schema{Type: schema.TypeString},
												},
												"labels_expressions": k8sLabelExpressionsSchema(),
											},
										},
									},
									"workload": {
										Type:        schema.TypeList,
										Optional:    true,
										MaxItems:    1,
										Description: "Allows assigning a scaling policy based on the workload's metadata.",
										Elem: &schema.Resource{
											Schema: map[string]*schema.Schema{
												"gvk": {
													Type:     schema.TypeList,
													Optional: true,
													Description: `Group, version, and kind for Kubernetes resources. Format: kind[.version][.group].
It can be either:
 - only kind, e.g. "Deployment"
 - group and kind: e.g."Deployment.apps"
 - group, version and kind: e.g."Deployment.v1.apps"`,

													Elem: &schema.Schema{Type: schema.TypeString},
												},
												"labels_expressions": k8sLabelExpressionsSchema(),
											},
										},
									},
								},
							},
						},
					},
				},
			},
			"name": {
				Type:             schema.TypeString,
				Required:         true,
				Description:      "Scaling policy name",
				ValidateDiagFunc: validation.ToDiagFunc(validation.StringMatch(k8sNameRegex, "name must adhere to the format guidelines of Kubernetes labels/annotations")),
			},
			FieldApplyType: {
				Type:     schema.TypeString,
				Required: true,
				Description: `Recommendation apply type.
	- IMMEDIATE - pods are restarted immediately when new recommendation is generated.
	- DEFERRED - pods are not restarted and recommendation values are applied during natural restarts only (new deployment, etc.)`,
				ValidateDiagFunc: validation.ToDiagFunc(validation.StringInSlice([]string{"IMMEDIATE", "DEFERRED"}, false)),
			},
			"management_option": {
				Type:     schema.TypeString,
				Required: true,
				Description: `Defines possible options for workload management.
	- READ_ONLY - workload watched (metrics collected), but no actions performed by CAST AI.
	- MANAGED - workload watched (metrics collected), CAST AI may perform actions on the workload.`,
				ValidateDiagFunc: validation.ToDiagFunc(validation.StringInSlice([]string{"READ_ONLY", "MANAGED"}, false)),
			},
			"cpu": {
				Type:     schema.TypeList,
				Required: true,
				MaxItems: 1,
				Elem:     workloadScalingPolicyResourceSchema("cpu", "QUANTILE", 0, 0.01),
			},
			"memory": {
				Type:     schema.TypeList,
				Required: true,
				MaxItems: 1,
				Elem:     workloadScalingPolicyResourceSchema("memory", "MAX", 0.1, 10),
			},
			FieldExcludedContainers: {
				Type:        schema.TypeList,
				Optional:    true,
				Description: "Defines containers to be excluded from receiving recommendations. The containers are matched by exact name.",
				Elem:        &schema.Schema{Type: schema.TypeString},
			},
			FieldHpaConverters: {
				Type:        schema.TypeList,
				Optional:    true,
				Description: "Configuration for converting existing HPAs when VPA is the sole optimization. If HPA management is enabled, it takes precedence over this setting.",
				Elem: &schema.Resource{
					Schema: map[string]*schema.Schema{
						FieldHpaConverterType: {
							Type:             schema.TypeString,
							Required:         true,
							Description:      "HPA converter type. AVERAGE_VALUE_FROM_ORIGINAL_REQUESTS converts HPA utilization (%) targets to AverageValue using workload container requests.",
							ValidateDiagFunc: validation.ToDiagFunc(validation.StringInSlice([]string{FieldHpaConverterTypeAverageValueFromOriginalRequests}, false)),
						},
					},
				},
			},
			FieldHpaSettings: hpaSettingsSchema(),
			"startup": {
				Type:     schema.TypeList,
				Optional: true,
				MaxItems: 1,
				Elem: &schema.Resource{
					Schema: map[string]*schema.Schema{
						"period_seconds": {
							Type:             schema.TypeInt,
							Optional:         true,
							Description:      "Defines the duration (in seconds) during which elevated resource usage is expected at startup.\nWhen set, recommendations will be adjusted to disregard resource spikes within this period.\nIf not specified, the workload will receive standard recommendations without startup considerations.",
							ValidateDiagFunc: validation.ToDiagFunc(validation.IntBetween(120, 3600)),
						},
						FieldStartupTwoPhaseRecommendations: {
							Type:        schema.TypeList,
							Optional:    true,
							MaxItems:    1,
							Description: "Defines two-phase recommendations settings for the startup period.",
							Elem: &schema.Resource{
								Schema: map[string]*schema.Schema{
									FieldStartupTwoPhaseRecommendationsEnabled: {
										Type:        schema.TypeBool,
										Required:    true,
										Description: "Defines whether two-phase recommendations are enabled during startup.",
									},
									FieldStartupTwoPhaseRecommendationsRequestsOnStartup: {
										Type:        schema.TypeList,
										Optional:    true,
										MaxItems:    1,
										Description: "Defines the resource requests to use during startup.",
										Elem: &schema.Resource{
											Schema: map[string]*schema.Schema{
												FieldStartupTwoPhaseRecommendationsCpuCores: {
													Type:        schema.TypeFloat,
													Optional:    true,
													Description: "CPU cores to request during startup.",
												},
												FieldStartupTwoPhaseRecommendationsMemoryGib: {
													Type:        schema.TypeFloat,
													Optional:    true,
													Description: "Memory in GiB to request during startup.",
												},
											},
										},
									},
								},
							},
						},
					},
				},
			},
			FieldConfidence: {
				Type:        schema.TypeList,
				Optional:    true,
				MaxItems:    1,
				Description: "Defines the confidence settings for applying recommendations.",
				DiffSuppressFunc: func(k, old, new string, d *schema.ResourceData) bool {
					return suppressConfidenceThresholdDefaultValueDiff(FieldConfidence, old, new, d)
				},
				Elem: &schema.Resource{
					Schema: map[string]*schema.Schema{
						FieldConfidenceThreshold: {
							Type:             schema.TypeFloat,
							Optional:         true,
							Default:          0.9,
							Description:      "Defines the confidence threshold for applying recommendations. The smaller number indicates that we require fewer metrics data points to apply recommendations - changing this value can cause applying less precise recommendations. Do not change the default unless you want to optimize with fewer data points (e.g., short-lived workloads).",
							ValidateDiagFunc: validation.ToDiagFunc(validation.FloatBetween(0, 1)),
						},
					},
				},
			},
			"downscaling": {
				Type:     schema.TypeList,
				Optional: true,
				MaxItems: 1,
				Elem: &schema.Resource{
					Schema: map[string]*schema.Schema{
						FieldApplyType: {
							Type:     schema.TypeString,
							Optional: true,
							Description: `Defines the apply type to be used when downscaling.
	- IMMEDIATE - pods are restarted immediately when new recommendation is generated.
	- DEFERRED - pods are not restarted and recommendation values are applied during natural restarts only (new deployment, etc.)`,
							ValidateDiagFunc: validation.ToDiagFunc(validation.StringInSlice([]string{"IMMEDIATE", "DEFERRED"}, false)),
						},
					},
				},
			},
			FieldMemoryEvent: {
				Type:     schema.TypeList,
				Optional: true,
				DiffSuppressFunc: func(k, old, new string, d *schema.ResourceData) bool {
					return suppressMemoryEventApplyTypeDefaultValueDiff(old, new, d)
				},
				MaxItems: 1,
				Elem: &schema.Resource{
					Schema: map[string]*schema.Schema{
						FieldApplyType: {
							Type:     schema.TypeString,
							Optional: true,
							Description: `Defines the apply type to be used when applying recommendation for memory related event.
	- IMMEDIATE - pods are restarted immediately when new recommendation is generated.
	- DEFERRED - pods are not restarted and recommendation values are applied during natural restarts only (new deployment, etc.)`,
							ValidateDiagFunc: validation.ToDiagFunc(validation.StringInSlice([]string{"IMMEDIATE", "DEFERRED"}, false)),
						},
					},
				},
			},
			"anti_affinity": {
				Type:     schema.TypeList,
				Optional: true,
				MaxItems: 1,
				Elem: &schema.Resource{
					Schema: map[string]*schema.Schema{
						"consider_anti_affinity": {
							Type:     schema.TypeBool,
							Optional: true,
							Description: `Defines if anti-affinity should be considered when scaling the workload.
	If enabled, requiring host ports, or having anti-affinity on hostname will force all recommendations to be deferred.`,
						},
					},
				},
			},
			FieldPredictiveScaling: {
				Type:     schema.TypeList,
				Optional: true,
				MaxItems: 1,
				Elem: &schema.Resource{
					Schema: map[string]*schema.Schema{
						FieldCPU: getPredictiveScalingResourceSchema(),
					},
				},
			},
			FieldRolloutBehavior: {
				Type:     schema.TypeList,
				Optional: true,
				MaxItems: 1,
				Description: `Defines the rollout behavior used when applying recommendations. Prerequisites:
	- Applicable to Deployment resources that support running as multi-replica.
	- Deployment is running with single replica (replica count = 1).
	- Deployment's rollout strategy allows for downtime.
	- Recommendation apply type is "immediate".
	- Cluster has workload-autoscaler component version v0.35.3 or higher.`,
				Elem: &schema.Resource{
					Schema: map[string]*schema.Schema{
						FieldRolloutBehaviorType: {
							Type:     schema.TypeString,
							Optional: true,
							Default:  FieldRolloutBehaviorUnspecifiedType,
							Description: `Defines the rollout type to be used when applying recommendations.
	- NO_DISRUPTION - pods are restarted without causing service disruption.
	- UNSPECIFIED - rollout type is not specified.`,
							ValidateDiagFunc: validation.ToDiagFunc(validation.StringInSlice([]string{FieldRolloutBehaviorNoDisruptionType, FieldRolloutBehaviorUnspecifiedType}, false)),
						},
						FieldRolloutBehaviorPreferOneByOneType: {
							Type:        schema.TypeBool,
							Optional:    true,
							Description: `Defines if pods should be restarted one by one to avoid service disruption.`,
						},
						FieldRolloutBehaviorDelaySeconds: {
							Type:             schema.TypeInt,
							Optional:         true,
							Description:      "Number of seconds to delay before applying the recommendation rollout. Must be between 0 and 3600.",
							ValidateDiagFunc: validation.ToDiagFunc(validation.IntBetween(0, 3600)),
						},
					},
				},
			},
			FieldJVM: {
				Type:        schema.TypeList,
				Optional:    true,
				MaxItems:    1,
				Description: "JVM optimization settings.",
				Elem: &schema.Resource{
					Schema: map[string]*schema.Schema{
						"auto_instrument": {
							Type:        schema.TypeBool,
							Optional:    true,
							Description: "When true, JMX exporter will be automatically injected into pods where JVM runtime is detected.",
						},
						"memory": {
							Type:        schema.TypeList,
							Optional:    true,
							MaxItems:    1,
							Description: "JVM memory optimization settings.",
							Elem: &schema.Resource{
								Schema: map[string]*schema.Schema{
									"optimization": {
										Type:        schema.TypeBool,
										Optional:    true,
										Description: "Defines whether JVM memory optimization is enabled. When enabled, JVM heap size will be adjusted based on JVM metrics, if available.",
									},
								},
							},
						},
					},
				},
			},
			FieldAnomalyDetection: {
				Type:        schema.TypeList,
				Optional:    true,
				MaxItems:    1,
				Description: "Defines anomaly detection settings for the scaling policy.",
				DiffSuppressFunc: func(k, old, new string, d *schema.ResourceData) bool {
					return suppressAnomalyDetectionDefaultValueDiff(old, new, d)
				},
				Elem: &schema.Resource{
					Schema: map[string]*schema.Schema{
						FieldAnomalyDetectionCpuPressure: {
							Type:        schema.TypeList,
							Optional:    true,
							MaxItems:    1,
							Description: "Configures CPU pressure anomaly detection thresholds.",
							Elem: &schema.Resource{
								Schema: map[string]*schema.Schema{
									FieldCpuStallThresholdPercentage: {
										Type:             schema.TypeFloat,
										Required:         true,
										Description:      "Percentage of time (0-100) that a pod must experience CPU pressure to be considered under pressure.",
										ValidateDiagFunc: validation.ToDiagFunc(validation.FloatBetween(0, 100)),
									},
									FieldMinPressuredPodPercentage: {
										Type:             schema.TypeFloat,
										Required:         true,
										Description:      "Percentage (0-100) of pods that must be experiencing pressure for the detector to trigger.",
										ValidateDiagFunc: validation.ToDiagFunc(validation.FloatBetween(0, 100)),
									},
								},
							},
						},
						FieldAnomalyDetectionInfiniteMemoryScaling: {
							Type:             schema.TypeList,
							Optional:         true,
							MaxItems:         1,
							Description:      "Configures the infinite memory scaling detector. When enabled, the detection is performed for workloads using this scaling policy. Omitting the block leaves the setting to the API default; set enabled = false to opt out explicitly.",
							DiffSuppressFunc: suppressInfiniteMemoryScalingRemovalDiff,
							Elem: &schema.Resource{
								Schema: map[string]*schema.Schema{
									FieldInfiniteMemoryScalingEnabled: {
										Type:        schema.TypeBool,
										Optional:    true,
										Default:     true,
										Description: "Opts the workload into infinite memory scaling detection. When false, the detector skips this workload. Defaults to true.",
									},
								},
							},
						},
					},
				},
			},
			FieldScope: {
				Type:     schema.TypeList,
				Optional: true,
				MaxItems: 1,
				Description: `Defines the scope used to group recommendations per scope value. When unset, recommendations are not scoped.
    Applies to DaemonSet workloads only. JVM workloads are not supported.
	Minimum required workload-autoscaler version: v1.11.0.`,
				Elem: &schema.Resource{
					Schema: map[string]*schema.Schema{
						FieldScopePreset: {
							Type:     schema.TypeString,
							Required: true,
							Description: `Defines the scope preset used to group recommendations.
	- SCOPE_PRESET_INSTANCE_TYPE - recommendations are calculated per node instance type.`,
							ValidateDiagFunc: validation.ToDiagFunc(validation.StringInSlice([]string{string(sdk.WorkloadoptimizationV1ScopePresetSCOPEPRESETINSTANCETYPE)}, false)),
						},
					},
				},
			},
		},
		Timeouts: &schema.ResourceTimeout{
			Create: schema.DefaultTimeout(createTimeout),
			Read:   schema.DefaultTimeout(15 * time.Second),
			Update: schema.DefaultTimeout(15 * time.Second),
			Delete: schema.DefaultTimeout(15 * time.Second),
		},
	}
}

func getPredictiveScalingResourceSchema() *schema.Schema {
	return &schema.Schema{
		Type:        schema.TypeList,
		Optional:    true,
		MaxItems:    1,
		Description: "Defines predictive scaling resource configuration.",
		Elem: &schema.Resource{
			Schema: map[string]*schema.Schema{
				FieldEnabled: {
					Type:        schema.TypeBool,
					Required:    true,
					Description: "Defines if predictive scaling is enabled for resource.",
				},
			},
		},
	}
}

func k8sLabelExpressionsSchema() *schema.Schema {
	return &schema.Schema{
		Type:        schema.TypeList,
		Optional:    true,
		Description: "Defines matching by label selector requirements.",
		Elem: &schema.Resource{
			Schema: map[string]*schema.Schema{
				"key": {
					Type:        schema.TypeString,
					Optional:    true,
					Description: "The label key to match. Required for all operators except `Regex` and `Contains`. If not specified, it will search through all labels.",
				},
				"operator": {
					Type:        schema.TypeString,
					Required:    true,
					Description: "The operator to use for matching the label.",
					ValidateDiagFunc: validation.ToDiagFunc(validation.StringInSlice([]string{
						K8sLabelInOperator, K8sLabelNotInOperator, K8sLabelExistsOperator, K8sLabelDoesNotExistOperator,
						K8sLabelRegexOperator, K8sLabelContainsOperator,
					}, false)),
				},
				"values": {
					Type:        schema.TypeList,
					Optional:    true,
					Description: "A list of values to match against the label key. It is required for `In`, `NotIn`, `Regex`, and `Contains` operators.",
					Elem:        &schema.Schema{Type: schema.TypeString},
				},
			},
		},
	}
}

func workloadScalingPolicyResourceSchema(resource, function string, overhead, minRecommended float64) *schema.Resource {
	return &schema.Resource{
		Schema: map[string]*schema.Schema{
			"function": {
				Type:             schema.TypeString,
				Optional:         true,
				Description:      "The function used to calculate the resource recommendation. Supported values: `QUANTILE`, `MAX`",
				Default:          function,
				ValidateDiagFunc: validation.ToDiagFunc(validation.StringInSlice([]string{"QUANTILE", "MAX"}, false)),
			},
			"args": {
				Type:     schema.TypeList,
				Optional: true,
				MaxItems: 1,
				Description: "The arguments for the function - i.e. for `QUANTILE` this should be a [0, 1] float. " +
					"`MAX` doesn't accept any args",
				Elem: &schema.Schema{
					Type: schema.TypeString,
				},
			},
			"overhead": {
				Type:             schema.TypeFloat,
				Optional:         true,
				Description:      "Overhead for the recommendation, e.g. `0.1` will result in 10% higher recommendation",
				Default:          overhead,
				ValidateDiagFunc: validation.ToDiagFunc(validation.FloatBetween(0, 1)),
			},
			DeprecatedFieldApplyThreshold: {
				Type:     schema.TypeFloat,
				Optional: true,
				Description: "The threshold of when to apply the recommendation. Recommendation will be applied when " +
					"diff of current requests and new recommendation is greater than set value",
				ValidateDiagFunc: validation.ToDiagFunc(validation.FloatBetween(minApplyThresholdValue, maxApplyThresholdValue)),
				Deprecated:       "Use apply_threshold_strategy instead",
			},
			FieldApplyThresholdStrategy: {
				Type:     schema.TypeList,
				Optional: true,
				MaxItems: 1,
				Description: "Resource apply threshold strategy settings. " +
					"The default strategy is `PERCENTAGE` with percentage value set to 0.1.",
				Elem: workloadScalingPolicyResourceApplyThresholdStrategySchema(),
				DiffSuppressFunc: func(k, old, new string, d *schema.ResourceData) bool {
					return suppressThresholdStrategyDefaultValueDiff(resource, old, new, d)
				},
				ConflictsWith: []string{fmt.Sprintf("%s.0.%s", resource, DeprecatedFieldApplyThreshold)},
			},
			"look_back_period_seconds": {
				Type:             schema.TypeInt,
				Optional:         true,
				Description:      "The look back period in seconds for the recommendation.",
				ValidateDiagFunc: validation.ToDiagFunc(validation.IntBetween(3*60*60, 7*24*60*60)),
			},
			FieldConstraints: {
				Type:        schema.TypeList,
				Optional:    true,
				MaxItems:    1,
				Description: "Defines min/max bounds for the recommendation using constraint strategies.",
				Elem:        workloadScalingPolicyResourceConstraintsSchema(),
			},
			"min": {
				Type:             schema.TypeFloat,
				Default:          minRecommended,
				Optional:         true,
				Description:      "Min values for the recommendation, applies to every container. For memory - this is in MiB, for CPU - this is in cores.",
				ValidateDiagFunc: validation.ToDiagFunc(validation.FloatAtLeast(minRecommended)),
				DiffSuppressFunc: func(k, old, new string, d *schema.ResourceData) bool {
					return suppressMinMaxDiffWhenConstraintsPresent(resource, k, old, new, d)
				},
				Deprecated: "Use constraints { min { constant = X } } instead",
			},
			"max": {
				Type:        schema.TypeFloat,
				Optional:    true,
				Description: "Max values for the recommendation, applies to every container. For memory - this is in MiB, for CPU - this is in cores.",
				DiffSuppressFunc: func(k, old, new string, d *schema.ResourceData) bool {
					return suppressMinMaxDiffWhenConstraintsPresent(resource, k, old, new, d)
				},
				Deprecated: "Use constraints { max { constant = X } } instead",
			},
			FieldLimitStrategy: {
				Type:        schema.TypeList,
				Optional:    true,
				MaxItems:    1,
				Description: "Resource limit settings",
				Elem:        workloadScalingPolicyResourceLimitSchema(),
			},
			"management_option": {
				Type:     schema.TypeString,
				Optional: true,
				Description: "Disables management for a single resource when set to `READ_ONLY`. " +
					"The resource will use its original workload template requests and limits. " +
					"Supported value: `READ_ONLY`. Minimum required workload-autoscaler version: `v0.23.1`.",
				ValidateDiagFunc: validation.ToDiagFunc(validation.StringInSlice([]string{"READ_ONLY"}, false)),
			},
		},
	}
}

func workloadScalingPolicyResourceLimitSchema() *schema.Resource {
	return &schema.Resource{
		Schema: map[string]*schema.Schema{
			FieldLimitStrategyType: {
				Type:     schema.TypeString,
				Required: true,
				Description: fmt.Sprintf(`Defines limit strategy type.
	- %s - removes the resource limit even if it was specified in the workload spec.
	- %s - keep existing resource limits. While limits provide stability predictability, they may restrict workloads that need to temporarily burst beyond their allocation.
	- %s - used to calculate the resource limit. The final value is determined by multiplying the resource request by the specified factor.
	- %s - maintains the original ratio between requests and limits.`, sdk.WorkloadoptimizationV1ResourceLimitStrategyTypeNOLIMIT, sdk.WorkloadoptimizationV1ResourceLimitStrategyTypeKEEPLIMITS, sdk.WorkloadoptimizationV1ResourceLimitStrategyTypeMULTIPLIER, sdk.WorkloadoptimizationV1ResourceLimitStrategyTypeMAINTAINRATIO),
				ValidateDiagFunc: validation.ToDiagFunc(validation.StringInSlice([]string{string(sdk.WorkloadoptimizationV1ResourceLimitStrategyTypeMULTIPLIER), string(sdk.WorkloadoptimizationV1ResourceLimitStrategyTypeKEEPLIMITS), string(sdk.WorkloadoptimizationV1ResourceLimitStrategyTypeNOLIMIT), string(sdk.WorkloadoptimizationV1ResourceLimitStrategyTypeMAINTAINRATIO)}, false)),
			},
			FieldLimitStrategyMultiplier: {
				Type:             schema.TypeFloat,
				Optional:         true,
				Description:      "Multiplier used to calculate the resource limit. It must be defined for the MULTIPLIER strategy.",
				ValidateDiagFunc: validation.ToDiagFunc(validation.FloatAtLeast(minResourceMultiplierValue)),
			},
			FieldLimitStrategyOnlyIfOriginalExist: {
				Type:     schema.TypeBool,
				Optional: true,
				Description: `When set to true, limits will only be set if the workload originally had limits defined in its manifest. 
	If the original workload has no limits specified, no limits will be added.
	
	This flag allows conditional limit management based on the original workload configuration.
	
	Only applicable when the type is set to multiplier.`,
			},
			FieldLimitStrategyOnlyIfOriginalLower: {
				Type:     schema.TypeBool,
				Optional: true,
				Description: `When set to true, limits will only be updated if the original limits are lower than the calculated value (requests × multiplier). 
	If the original limits are already higher than the calculated value, they remain unchanged.
	
	This flag prevents reducing existing limits and ensures limits only increase when beneficial.
	
	Only applicable when the type is set to multiplier.`,
			},
		},
	}
}

func workloadScalingPolicyResourceConstraintsSchema() *schema.Resource {
	return &schema.Resource{
		Schema: map[string]*schema.Schema{
			"min": {
				Type:     schema.TypeList,
				Optional: true,
				MaxItems: 1,
				DiffSuppressFunc: func(k, old, new string, d *schema.ResourceData) bool {
					return suppressConstraintMinCount(k, old, new, d)
				},
				Elem: workloadScalingPolicyResourceConstraintStrategySchema(),
			},
			"max": {
				Type:     schema.TypeList,
				Optional: true,
				MaxItems: 1,
				Elem:     workloadScalingPolicyResourceConstraintStrategySchema(),
			},
		},
	}
}

func workloadScalingPolicyResourceConstraintStrategySchema() *schema.Resource {
	return &schema.Resource{
		Schema: map[string]*schema.Schema{
			"constant": {
				Type:             schema.TypeFloat,
				Optional:         true,
				Description:      "Fixed bound value. For memory - MiB, for CPU - cores.",
				ValidateDiagFunc: validation.ToDiagFunc(validation.FloatAtLeast(0)),
				DiffSuppressFunc: func(k, old, new string, d *schema.ResourceData) bool {
					return suppressDefaultMinValue(k, old, new, d)
				},
			},
			"percentage_of_original": {
				Type:             schema.TypeFloat,
				Optional:         true,
				Description:      "Bound as a percentage of the original pod-spec request.",
				ValidateDiagFunc: validation.ToDiagFunc(validation.FloatAtLeast(0)),
			},
		},
	}
}

func workloadScalingPolicyResourceApplyThresholdStrategySchema() *schema.Resource {
	return &schema.Resource{
		Schema: map[string]*schema.Schema{
			FieldApplyThresholdStrategyType: {
				Type:     schema.TypeString,
				Required: true,
				Description: fmt.Sprintf(`Defines apply theshold strategy type.
	- %s - recommendation will be applied when diff of current requests and new recommendation is greater than set value
    - %s - will pick larger threshold percentage for small workloads and smaller percentage for large workloads.
    - %s - works in same way as %s, but it allows to tweak parameters of adaptive threshold formula: percentage = numerator/(currentRequest + denominator)^exponent. This strategy is for advance use cases, we recommend to use %s strategy.
`, FieldApplyThresholdStrategyPercentageType, FieldApplyThresholdStrategyDefaultAdaptiveType, FieldApplyThresholdStrategyCustomAdaptiveType, FieldApplyThresholdStrategyDefaultAdaptiveType, FieldApplyThresholdStrategyDefaultAdaptiveType),
				ValidateDiagFunc: validation.ToDiagFunc(validation.StringInSlice([]string{FieldApplyThresholdStrategyPercentageType, FieldApplyThresholdStrategyDefaultAdaptiveType, FieldApplyThresholdStrategyCustomAdaptiveType}, false)),
			},
			FieldApplyThresholdStrategyPercentage: {
				Type:     schema.TypeFloat,
				Optional: true,
				Description: fmt.Sprintf("Percentage of a how much difference should there be between the current pod requests and the new recommendation. "+
					"It must be defined for the %s strategy.", FieldApplyThresholdStrategyPercentageType),
				ValidateDiagFunc: validation.ToDiagFunc(validation.FloatBetween(minApplyThresholdValue, maxApplyThresholdValue)),
			},
			FieldApplyThresholdStrategyNumerator: {
				Type:     schema.TypeFloat,
				Optional: true,
				Description: fmt.Sprintf("The %s affects vertical stretch of function used in adaptive threshold - smaller number will create smaller threshold."+
					"It must be defined for the %s strategy.", FieldApplyThresholdStrategyNumerator, FieldApplyThresholdStrategyCustomAdaptiveType),
				ValidateDiagFunc: validation.ToDiagFunc(validation.FloatAtLeast(minNumeratorValue)),
			},
			FieldApplyThresholdStrategyDenominator: {
				// Terraform SDK cannot distinguish between unset and 0 value, that's why it has to be string.
				Type:     schema.TypeString,
				Optional: true,
				Description: fmt.Sprintf("If %s is close or equal to 0, the threshold will be much bigger for small values."+
					"For example when numerator, exponent is 1 and denominator is 0 the threshold for 0.5 req. CPU will be 200%%."+
					"It must be defined for the %s strategy.", FieldApplyThresholdStrategyDenominator, FieldApplyThresholdStrategyCustomAdaptiveType),
				ValidateDiagFunc: validateConvertableToNonNegativeFloat(),
			},
			FieldApplyThresholdStrategyExponent: {
				Type:     schema.TypeFloat,
				Optional: true,
				Description: fmt.Sprintf(`The %s changes how fast the curve is going down. The smaller value will cause that we won’t pick extremely small number for big resources, for example:
	- if numerator is 0, denominator is 1, and exponent is 1, for 50 CPU we will pick 2%% threshold
	- if numerator is 0, denominator is 1, and exponent is 0.8, for 50 CPU we will pick 4.3%% threshold
	It must be defined for the %s strategy.`, FieldApplyThresholdStrategyExponent, FieldApplyThresholdStrategyCustomAdaptiveType),
				ValidateDiagFunc: validation.ToDiagFunc(validation.FloatBetween(minExponentValue, maxExponentValue)),
			},
		},
	}
}

func validateConvertableToNonNegativeFloat() schema.SchemaValidateDiagFunc {
	return validation.ToDiagFunc(func(value any, key string) ([]string, []error) {
		v, ok := value.(string)
		if !ok {
			return nil, []error{fmt.Errorf("expected type of %q to be string", key)}
		}
		if v == "" {
			return nil, nil
		}

		number, err := strconv.ParseFloat(v, 64)
		if err != nil {
			return nil, []error{fmt.Errorf("failed to parse %q: %w", key, err)}
		}
		if number < 0 {
			return nil, []error{fmt.Errorf("expected %q to be non-negative, got %g", key, number)}
		}

		return nil, nil
	})
}

func resourceWorkloadScalingPolicyCreate(ctx context.Context, d *schema.ResourceData, meta any) diag.Diagnostics {
	client := meta.(*ProviderConfig).api

	clusterID := d.Get(FieldClusterID).(string)
	req := sdk.WorkloadOptimizationAPICreateWorkloadScalingPolicyJSONRequestBody{
		Name:      d.Get("name").(string),
		ApplyType: sdk.WorkloadoptimizationV1ApplyType(d.Get(FieldApplyType).(string)),
		RecommendationPolicies: sdk.WorkloadoptimizationV1RecommendationPolicies{
			ManagementOption: sdk.WorkloadoptimizationV1ManagementOption(d.Get("management_option").(string)),
		},
	}

	if v, ok := d.GetOk("cpu"); ok {
		cpu, err := toWorkloadScalingPolicies("cpu", v.([]any)[0].(map[string]any))
		if err != nil {
			return diag.FromErr(err)
		}
		req.RecommendationPolicies.Cpu = cpu
	}

	if v, ok := d.GetOk("memory"); ok {
		memory, err := toWorkloadScalingPolicies("memory", v.([]any)[0].(map[string]any))
		if err != nil {
			return diag.FromErr(err)
		}
		req.RecommendationPolicies.Memory = memory
	}

	req.RecommendationPolicies.Confidence = toConfidence(toSection(d, FieldConfidence))

	req.RecommendationPolicies.Startup = toStartup(toSection(d, "startup"))

	req.RecommendationPolicies.Downscaling = toDownscaling(toSection(d, "downscaling"))

	req.RecommendationPolicies.MemoryEvent = toMemoryEvent(toSection(d, "memory_event"))

	req.RecommendationPolicies.AntiAffinity = toAntiAffinity(toSection(d, "anti_affinity"))

	req.RecommendationPolicies.PredictiveScaling = toPredictiveScaling(toSection(d, FieldPredictiveScaling))

	req.RecommendationPolicies.RolloutBehavior = toRolloutBehavior(toSection(d, FieldRolloutBehavior))

	req.RecommendationPolicies.Jvm = toJvm(toSection(d, FieldJVM))

	req.RecommendationPolicies.AnomalyDetection = toAnomalyDetection(toSection(d, FieldAnomalyDetection))

	req.RecommendationPolicies.ExcludedContainers = toExcludedContainers(d)

	req.RecommendationPolicies.HpaConverters = toHpaConverters(d.Get(FieldHpaConverters).([]any))

	req.RecommendationPolicies.Scope = toScope(toSection(d, FieldScope))

	hpaSettings, err := toHpaSettings(toSection(d, FieldHpaSettings))
	if err != nil {
		return diag.FromErr(err)
	}
	req.HpaSettings = hpaSettings

	ar, err := toAssignmentRules(toSection(d, FieldAssignmentRules))
	if err != nil {
		return diag.FromErr(err)
	}
	req.AssignmentRules = ar

	b := backoff.WithContext(backoff.NewExponentialBackOff(), ctx)
	var lastErr error
	if err := backoff.RetryNotify(func() error {
		create, createErr := client.WorkloadOptimizationAPICreateWorkloadScalingPolicyWithResponse(ctx, clusterID, req)
		if createErr != nil {
			return createErr
		}

		switch create.StatusCode() {
		case http.StatusOK:
			d.SetId(create.JSON200.Id)
			return checkIfRetryable(fetchScalingPolicy(ctx, d, meta))
		case http.StatusConflict:
			policy, err := getWorkloadScalingPolicyByName(ctx, client, clusterID, req.Name)
			if err != nil {
				return err
			}

			if !policy.IsDefault {
				return backoff.Permanent(fmt.Errorf("scaling policy with name %q already exists", req.Name))
			}
			if policy.Id == "" {
				return backoff.Permanent(fmt.Errorf("default scaling policy %q has an empty ID", req.Name))
			}
			return checkIfRetryable(updateScalingPolicy(ctx, d, meta, policy.Id))
		default:
			return checkIfRetryable(create, createErr)
		}
	}, b, func(err error, _ time.Duration) {
		if !isInterrupt(err) {
			tflog.Warn(ctx, "Error creating workload scaling policy", map[string]any{
				"error": err,
			})
			lastErr = err
		}
	}); err != nil {
		if isInterrupt(err) && lastErr != nil {
			return diag.FromErr(lastErr)
		}
		return diag.FromErr(err)
	}
	return nil
}

func isInterrupt(err error) bool {
	return errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled)
}

func checkIfRetryable(response sdk.Response, err error) error {
	if err != nil {
		return err
	}

	if response == nil || response.StatusCode() == http.StatusOK {
		return nil
	}

	e := fmt.Errorf("expected status code 200, received: status=%d body=%s", response.StatusCode(), string(response.GetBody()))
	if response.StatusCode() == http.StatusBadRequest ||
		response.StatusCode() == http.StatusUnauthorized ||
		response.StatusCode() == http.StatusForbidden {
		return backoff.Permanent(e)
	}

	return e
}

func resourceWorkloadScalingPolicyRead(ctx context.Context, d *schema.ResourceData, meta any) diag.Diagnostics {
	resp, err := fetchScalingPolicy(ctx, d, meta)
	if err = sdk.CheckOKResponse(resp, err); err != nil {
		return diag.FromErr(err)
	}
	return nil
}

func fetchScalingPolicy(ctx context.Context, d *schema.ResourceData, meta any) (sdk.Response, error) {
	client := meta.(*ProviderConfig).api

	clusterID := d.Get(FieldClusterID).(string)
	resp, err := client.WorkloadOptimizationAPIGetWorkloadScalingPolicyWithResponse(ctx, clusterID, d.Id())
	if err != nil {
		return resp, err
	}

	if !d.IsNewResource() && resp.StatusCode() == http.StatusNotFound {
		tflog.Warn(ctx, "Scaling policy not found, removing from state", map[string]any{"id": d.Id()})
		d.SetId("")
		return nil, nil
	}
	if resp.StatusCode() != http.StatusOK {
		return resp, nil
	}

	if err := flattenWorkloadScalingPolicy(d, resp.JSON200); err != nil {
		return nil, err
	}
	if _, configured := d.GetOk(FieldHpaSettings); configured || d.HasChange(FieldHpaSettings) {
		settings, err := toHpaSettingsMap(resp.JSON200.HpaSettings)
		if err != nil {
			return nil, fmt.Errorf("%w. Restore RESOURCE metrics with UTILIZATION targets in CAST AI before refreshing", err)
		}
		if err := d.Set(FieldHpaSettings, settings); err != nil {
			return nil, fmt.Errorf("setting hpa settings: %w", err)
		}
	}

	return nil, nil
}

// flattenWorkloadScalingPolicy writes the API representation of a workload
// scaling policy into the schema fields shared by the
// castai_workload_scaling_policy resource and data source. Fields already
// present in the configuration are taken into account so values not
// round-tripped by the API are preserved when refreshing a resource.
func flattenWorkloadScalingPolicy(d *schema.ResourceData, sp *sdk.WorkloadoptimizationV1WorkloadScalingPolicy) error {
	if err := d.Set("name", sp.Name); err != nil {
		return fmt.Errorf("setting name: %w", err)
	}
	if err := d.Set(FieldApplyType, sp.ApplyType); err != nil {
		return fmt.Errorf("setting apply type: %w", err)
	}
	if err := d.Set("management_option", sp.RecommendationPolicies.ManagementOption); err != nil {
		return fmt.Errorf("setting management option: %w", err)
	}
	if err := d.Set("cpu", toWorkloadScalingPoliciesMap(getResourceFrom(d, "cpu"), sp.RecommendationPolicies.Cpu)); err != nil {
		return fmt.Errorf("setting cpu: %w", err)
	}
	if err := d.Set("memory", toWorkloadScalingPoliciesMap(getResourceFrom(d, "memory"), sp.RecommendationPolicies.Memory)); err != nil {
		return fmt.Errorf("setting memory: %w", err)
	}
	if err := d.Set("startup", toStartupMap(sp.RecommendationPolicies.Startup)); err != nil {
		return fmt.Errorf("setting startup: %w", err)
	}
	if err := d.Set(FieldExcludedContainers, sp.RecommendationPolicies.ExcludedContainers); err != nil {
		return fmt.Errorf("setting excluded containers: %w", err)
	}
	if err := d.Set(FieldHpaConverters, toHpaConvertersMap(sp.RecommendationPolicies.HpaConverters)); err != nil {
		return fmt.Errorf("setting hpa converters: %w", err)
	}
	if err := d.Set(FieldConfidence, toConfidenceMap(sp.RecommendationPolicies.Confidence)); err != nil {
		return fmt.Errorf("setting confidence: %w", err)
	}
	if err := d.Set("downscaling", toDownscalingMap(sp.RecommendationPolicies.Downscaling)); err != nil {
		return fmt.Errorf("setting downscaling: %w", err)
	}
	if err := d.Set("memory_event", toMemoryEventMap(sp.RecommendationPolicies.MemoryEvent)); err != nil {
		return fmt.Errorf("setting memory event: %w", err)
	}
	if err := d.Set("anti_affinity", toAntiAffinityMap(sp.RecommendationPolicies.AntiAffinity)); err != nil {
		return fmt.Errorf("setting anti-affinity: %w", err)
	}
	if err := d.Set(FieldPredictiveScaling, toPredictiveScalingMap(sp.RecommendationPolicies.PredictiveScaling)); err != nil {
		return fmt.Errorf("setting predictive scaling: %w", err)
	}
	if err := d.Set(FieldRolloutBehavior, toRolloutBehaviorMap(sp.RecommendationPolicies.RolloutBehavior)); err != nil {
		return fmt.Errorf("setting rollout behavior: %w", err)
	}
	if err := d.Set(FieldJVM, toJvmMap(sp.RecommendationPolicies.Jvm)); err != nil {
		return fmt.Errorf("setting jvm: %w", err)
	}
	if err := d.Set(FieldAnomalyDetection, toAnomalyDetectionMap(sp.RecommendationPolicies.AnomalyDetection)); err != nil {
		return fmt.Errorf("setting anomaly detection: %w", err)
	}
	if err := d.Set(FieldScope, toScopeMap(sp.RecommendationPolicies.Scope)); err != nil {
		return fmt.Errorf("setting scope: %w", err)
	}
	if err := d.Set(FieldAssignmentRules, toAssignmentRulesMap(getResourceFrom(d, FieldAssignmentRules), sp.AssignmentRules)); err != nil {
		return fmt.Errorf("setting assignment rules: %w", err)
	}

	return nil
}

func getResourceFrom(d *schema.ResourceData, resource string) map[string]any {
	if v, ok := d.GetOk(resource); ok {
		return v.([]any)[0].(map[string]any)
	}
	return map[string]any{}
}

func resourceWorkloadScalingPolicyUpdate(ctx context.Context, d *schema.ResourceData, meta any) diag.Diagnostics {
	if !d.HasChanges(
		"name",
		FieldApplyType,
		"management_option",
		"cpu",
		"memory",
		"startup",
		"downscaling",
		"memory_event",
		"anti_affinity",
		FieldConfidence,
		FieldAssignmentRules,
		FieldPredictiveScaling,
		FieldRolloutBehavior,
		FieldJVM,
		FieldAnomalyDetection,
		FieldExcludedContainers,
		FieldHpaConverters,
		FieldScope,
		FieldHpaSettings,
	) {
		tflog.Info(ctx, "scaling policy up to date")
		return nil
	}

	d.Partial(true)
	resp, err := updateScalingPolicy(ctx, d, meta, d.Id())
	return diag.FromErr(sdk.CheckOKResponse(resp, err))
}

func updateScalingPolicy(ctx context.Context, d *schema.ResourceData, meta any, policyID string) (sdk.Response, error) {
	if policyID == "" {
		return nil, errors.New("cannot update scaling policy with an empty ID")
	}

	client := meta.(*ProviderConfig).api
	clusterID := d.Get(FieldClusterID).(string)
	cpu, err := toWorkloadScalingPolicies("cpu", d.Get("cpu").([]any)[0].(map[string]any))
	if err != nil {
		return nil, err
	}
	memory, err := toWorkloadScalingPolicies("memory", d.Get("memory").([]any)[0].(map[string]any))
	if err != nil {
		return nil, err
	}
	ar, err := toAssignmentRules(toSection(d, FieldAssignmentRules))
	if err != nil {
		return nil, err
	}
	hpaSettings, err := toHpaSettings(toSection(d, FieldHpaSettings))
	if err != nil {
		return nil, err
	}
	preserveUnmanagedHpa := hpaSettings == nil && !d.HasChange(FieldHpaSettings)
	preserveTolerance := hpaSettings != nil && hpaSettings.NativeHpaSpec.Behavior != nil
	if preserveUnmanagedHpa || preserveTolerance {
		live, err := client.WorkloadOptimizationAPIGetWorkloadScalingPolicyWithResponse(ctx, clusterID, policyID)
		if err != nil || live.StatusCode() != http.StatusOK {
			return live, err
		}
		policy := live.JSON200
		if policy == nil || policy.Id != policyID {
			err := fmt.Errorf("reading scaling policy %q: response does not contain the requested policy", policyID)
			return nil, backoff.Permanent(err)
		}
		if preserveUnmanagedHpa {
			hpaSettings = policy.HpaSettings
		} else {
			preserveHpaTolerances(hpaSettings.NativeHpaSpec.Behavior, policy.HpaSettings)
		}
	}

	req := sdk.WorkloadOptimizationAPIUpdateWorkloadScalingPolicyJSONRequestBody{
		Name:            d.Get("name").(string),
		ApplyType:       sdk.WorkloadoptimizationV1ApplyType(d.Get(FieldApplyType).(string)),
		AssignmentRules: ar,
		HpaSettings:     hpaSettings,
		RecommendationPolicies: sdk.WorkloadoptimizationV1RecommendationPolicies{
			ManagementOption:   sdk.WorkloadoptimizationV1ManagementOption(d.Get("management_option").(string)),
			Cpu:                cpu,
			Memory:             memory,
			Startup:            toStartup(toSection(d, "startup")),
			Downscaling:        toDownscaling(toSection(d, "downscaling")),
			MemoryEvent:        toMemoryEvent(toSection(d, "memory_event")),
			AntiAffinity:       toAntiAffinity(toSection(d, "anti_affinity")),
			Confidence:         toConfidence(toSection(d, FieldConfidence)),
			PredictiveScaling:  toPredictiveScaling(toSection(d, FieldPredictiveScaling)),
			RolloutBehavior:    toRolloutBehavior(toSection(d, FieldRolloutBehavior)),
			Jvm:                toJvm(toSection(d, FieldJVM)),
			AnomalyDetection:   toAnomalyDetection(toSection(d, FieldAnomalyDetection)),
			ExcludedContainers: toExcludedContainers(d),
			HpaConverters:      toHpaConverters(d.Get(FieldHpaConverters).([]any)),
			Scope:              toScope(toSection(d, FieldScope)),
		},
	}

	resp, err := client.WorkloadOptimizationAPIUpdateWorkloadScalingPolicyWithResponse(ctx, clusterID, policyID, req)
	if err != nil || resp.StatusCode() != http.StatusOK {
		return resp, err
	}
	d.Partial(false)
	d.SetId(policyID)
	return fetchScalingPolicy(ctx, d, meta)
}

func toExcludedContainers(d *schema.ResourceData) *[]string {
	if v, ok := d.Get(FieldExcludedContainers).([]any); ok && len(v) > 0 {
		return lo.ToPtr(toStringList(v))
	}
	return nil
}

func resourceWorkloadScalingPolicyDelete(ctx context.Context, d *schema.ResourceData, meta any) diag.Diagnostics {
	client := meta.(*ProviderConfig).api
	clusterID := d.Get(FieldClusterID).(string)

	resp, err := client.WorkloadOptimizationAPIGetWorkloadScalingPolicyWithResponse(ctx, clusterID, d.Id())
	if err != nil {
		return diag.FromErr(err)
	}
	if resp.StatusCode() == http.StatusNotFound {
		tflog.Debug(ctx, "Scaling policy not found, skipping delete", map[string]any{"id": d.Id()})
		return nil
	}
	if err := sdk.StatusOk(resp); err != nil {
		return diag.FromErr(err)
	}

	if resp.JSON200.IsReadonly || resp.JSON200.IsDefault {
		tflog.Warn(ctx, "Default/readonly scaling policy can't be deleted, removing from state", map[string]any{
			"id": d.Id(),
		})
		return nil
	}

	delResp, err := client.WorkloadOptimizationAPIDeleteWorkloadScalingPolicyWithResponse(ctx, clusterID, d.Id())
	if err != nil {
		return diag.FromErr(err)
	}
	if err := sdk.StatusOk(delResp); err != nil {
		return diag.FromErr(err)
	}

	return nil
}

func resourceWorkloadScalingPolicyDiff(_ context.Context, d *schema.ResourceDiff, _ any) error {
	// Since tf doesn't support cross field validation, doing it here.
	for _, resource := range []string{"cpu", "memory"} {
		hasConstraints := configHasResourceField(d, resource, FieldConstraints)
		hasMin := configHasResourceField(d, resource, "min")
		hasMax := configHasResourceField(d, resource, "max")
		if hasConstraints && (hasMin || hasMax) {
			return fmt.Errorf("%s: constraints and min/max are mutually exclusive", resource)
		}
		list := d.Get(resource).([]any)
		if len(list) == 0 {
			continue
		}
		_, err := toWorkloadScalingPolicies(resource, list[0].(map[string]any))
		if err != nil {
			return err
		}
	}
	minReplicas, minKnown := d.GetOkExists(nativeHpaPath + "." + fieldMinReplicas)
	maxReplicas, maxKnown := d.GetOkExists(nativeHpaPath + "." + fieldMaxReplicas)
	if !minKnown || !maxKnown {
		return nil
	}
	return validateHpaReplicaBounds(minReplicas.(int), maxReplicas.(int))
}

// rawConfigHasField walks a path of nested attributes in a Terraform raw config.
func rawConfigHasField(rawConfig cty.Value, path ...string) bool {
	v := rawConfig
	for _, attr := range path {
		// Fail fast if value is not an object or attribute is not present.
		if v.IsNull() || !v.Type().IsObjectType() || !v.Type().HasAttribute(attr) {
			return false
		}
		v = v.GetAttr(attr)
		if v.IsNull() {
			return false
		}
		// Terraform SDK v2 represents nested blocks as cty lists.
		// Extract the first element so the next iteration works on the inner object.
		if v.Type().IsCollectionType() || v.Type().IsTupleType() {
			elems := v.AsValueSlice()
			if len(elems) == 0 {
				return false
			}
			v = elems[0]
		}
	}
	return true
}

func configHasResourceField(d *schema.ResourceDiff, resource, field string) bool {
	return rawConfigHasField(d.GetRawConfig(), resource, field)
}

func workloadScalingPolicyImporter(ctx context.Context, d *schema.ResourceData, meta any) ([]*schema.ResourceData, error) {
	clusterID, nameOrID, found := strings.Cut(d.Id(), "/")
	if !found {
		return nil, fmt.Errorf("expected import id with format: <cluster_id>/<scaling_policy name or id>, got: %q", d.Id())
	}

	if err := d.Set(FieldClusterID, clusterID); err != nil {
		return nil, fmt.Errorf("setting cluster ID: %w", err)
	}

	// Return if scaling policy ID provided.
	if _, err := uuid.Parse(nameOrID); err == nil {
		d.SetId(nameOrID)
		return []*schema.ResourceData{d}, nil
	}

	// Find scaling policy ID by name.
	client := meta.(*ProviderConfig).api
	policy, err := getWorkloadScalingPolicyByName(ctx, client, clusterID, nameOrID)
	if err != nil {
		return nil, err
	}

	d.SetId(policy.Id)
	return []*schema.ResourceData{d}, nil
}

func toWorkloadScalingPolicies(resource string, obj map[string]any) (sdk.WorkloadoptimizationV1ResourcePolicies, error) {
	var err error
	out := sdk.WorkloadoptimizationV1ResourcePolicies{}

	if v, ok := obj["function"].(string); ok {
		out.Function = sdk.WorkloadoptimizationV1ResourcePoliciesFunction(v)
	}
	if v, ok := obj["args"].([]any); ok && len(v) > 0 {
		out.Args = toStringList(v)
	}

	if out.Function == "QUANTILE" && len(out.Args) == 0 {
		return out, fmt.Errorf("field %q: QUANTILE function requires args to be provided", resource)
	}
	if out.Function == "MAX" && len(out.Args) > 0 {
		return out, fmt.Errorf("field %q: MAX function doesn't accept any args", resource)
	}

	if v, ok := obj["overhead"].(float64); ok {
		out.Overhead = v
	}
	if v, ok := obj["look_back_period_seconds"].(int); ok && v > 0 {
		out.LookBackPeriodSeconds = lo.ToPtr(int32(v))
	}

	// Parse constraints if present
	if v, ok := obj[FieldConstraints].([]any); ok && len(v) > 0 {
		out.Constraints, err = toWorkloadConstraints(v[0].(map[string]any))
		if err != nil {
			return out, fmt.Errorf("field %q: field constraints: %w", resource, err)
		}
	}

	// Validate constraints.min.constant against resource-specific minimums
	if out.Constraints != nil && out.Constraints.Min != nil && out.Constraints.Min.Constant != nil {
		minVal := out.Constraints.Min.Constant.Value
		if minRecommended, ok := defaultMinConstraintValue(resource); ok && minVal < minRecommended {
			return out, fmt.Errorf("field %q: constraints.min.constant value %v is below the recommended minimum %v", resource, minVal, minRecommended)
		}
	}

	// Only fall back to legacy min/max when constraints are NOT configured
	if out.Constraints == nil {
		if v, ok := obj["min"].(float64); ok {
			out.Min = lo.ToPtr(v)
		}
		if v, ok := obj["max"].(float64); ok && v > 0 {
			out.Max = lo.ToPtr(v)
		}
	}

	if v, ok := obj[FieldLimitStrategy].([]any); ok && len(v) > 0 {
		out.Limit, err = toWorkloadResourceLimit(v[0].(map[string]any))
		if err != nil {
			return out, fmt.Errorf("field %q: field %q: %w", resource, FieldLimitStrategy, err)
		}
	}
	if v, ok := obj["management_option"].(string); ok && v != "" {
		out.ManagementOption = lo.ToPtr(sdk.WorkloadoptimizationV1ManagementOption(v))
	}

	out.ApplyThresholdStrategy, err = resolveApplyThresholdStrategy(obj)
	if err != nil {
		return out, fmt.Errorf("field %q: %w", resource, err)
	}

	return out, err
}

func toWorkloadConstraints(obj map[string]any) (*sdk.WorkloadoptimizationV1ConstraintsV2, error) {
	if len(obj) == 0 {
		return nil, nil
	}
	out := &sdk.WorkloadoptimizationV1ConstraintsV2{}
	if v, ok := obj["min"].([]any); ok && len(v) > 0 {
		m, ok := v[0].(map[string]any)
		if !ok {
			return nil, fmt.Errorf("min strategy must be a map[string]any")
		}
		strategy, err := toConstraintStrategy(m)
		if err != nil {
			return nil, fmt.Errorf("min: %w", err)
		}
		out.Min = strategy
	}
	if v, ok := obj["max"].([]any); ok && len(v) > 0 {
		m, ok := v[0].(map[string]any)
		if !ok {
			return nil, fmt.Errorf("max strategy must be a map[string]any")
		}
		strategy, err := toConstraintStrategy(m)
		if err != nil {
			return nil, fmt.Errorf("max: %w", err)
		}
		out.Max = strategy
	}
	return out, nil
}

func toConstraintStrategy(obj map[string]any) (*sdk.WorkloadoptimizationV1ConstraintsV2Strategy, error) {
	out := &sdk.WorkloadoptimizationV1ConstraintsV2Strategy{}
	hasConstant := false
	hasPct := false
	// v > 0 is intentional: Terraform SDK v2 zero-fills missing TypeFloat fields
	// in nested blocks. Without this guard a config like `min { constant = 1 }`
	// would also see percentage_of_original = 0 in the parsed map, causing the
	// "only one may be set" validation to fire falsely.
	if v, ok := obj["constant"].(float64); ok && v > 0 {
		out.Constant = &sdk.WorkloadoptimizationV1ConstraintsV2Constant{Value: v}
		hasConstant = true
	}
	if v, ok := obj["percentage_of_original"].(float64); ok && v > 0 {
		out.PercentageOfOriginal = &sdk.WorkloadoptimizationV1ConstraintsV2PercentageOfOriginal{Value: v}
		hasPct = true
	}
	if hasConstant && hasPct {
		return nil, fmt.Errorf("only one of constant or percentage_of_original may be set")
	}
	if !hasConstant && !hasPct {
		return nil, fmt.Errorf("either constant or percentage_of_original must be set")
	}
	return out, nil
}

func resolveApplyThresholdStrategy(obj map[string]any) (*sdk.WorkloadoptimizationV1ApplyThresholdStrategy, error) {
	if v, ok := obj[DeprecatedFieldApplyThreshold].(float64); ok && v > 0 {
		return toWorkloadResourcePercentageThresholdStrategy(v), nil
	}
	if v, ok := obj[FieldApplyThresholdStrategy].([]any); ok && len(v) > 0 {
		out, err := toWorkloadResourceApplyThresholdStrategy(v[0].(map[string]any))
		if err != nil {
			return nil, fmt.Errorf("field %q: %w", FieldApplyThresholdStrategy, err)
		}
		return out, nil
	}

	return toWorkloadResourcePercentageThresholdStrategy(defaultApplyThresholdPercentage), nil
}

func toWorkloadResourceApplyThresholdStrategy(obj map[string]any) (*sdk.WorkloadoptimizationV1ApplyThresholdStrategy, error) {
	if len(obj) == 0 {
		return nil, nil
	}

	var out *sdk.WorkloadoptimizationV1ApplyThresholdStrategy
	strategy, _ := obj[FieldApplyThresholdStrategyType].(string)
	switch strategy {
	case FieldApplyThresholdStrategyPercentageType:
		percentage, err := mustGetValue[float64](obj, FieldApplyThresholdStrategyPercentage)
		if err != nil {
			return nil, err
		}
		out = toWorkloadResourcePercentageThresholdStrategy(*percentage)
	case FieldApplyThresholdStrategyDefaultAdaptiveType:
		out = toWorkloadResourceDefaultAdaptiveThresholdStrategy()
	case FieldApplyThresholdStrategyCustomAdaptiveType:
		var err error
		numerator, err := mustGetValue[float64](obj, FieldApplyThresholdStrategyNumerator)
		if err != nil {
			return nil, err
		}
		denominatorStr, err := mustGetValue[string](obj, FieldApplyThresholdStrategyDenominator)
		if err != nil {
			return nil, err
		}
		denominator, err := strconv.ParseFloat(*denominatorStr, 64)
		if err != nil {
			return nil, fmt.Errorf("invalid denominator value: %w", err)
		}
		exponent, err := mustGetValue[float64](obj, FieldApplyThresholdStrategyExponent)
		if err != nil {
			return nil, err
		}
		out = toWorkloadResourceCustomAdaptiveThresholdStrategy(*numerator, denominator, *exponent)
	default:
		return nil, fmt.Errorf(
			"field %q: unknown apply threshold strategy type: %q", FieldApplyThresholdStrategyType, strategy)
	}
	return out, nil
}

func mustGetValue[T comparable](obj map[string]any, key string) (*T, error) {
	var zeroValue T
	if v, ok := obj[key].(T); ok && v != zeroValue {
		return &v, nil
	}
	return nil, fmt.Errorf("field %q: value must be set", key)
}

// To prevent terraform detecting changes, when there none, we want to set only the field that was set in previous
// configuration. If previous configuration is empty(during import), we use FieldApplyThresholdStrategy.
func mapApplyStrategyBasedOnPreviousConfig(
	p sdk.WorkloadoptimizationV1ResourcePolicies, previousCfg map[string]any) map[string]any {
	m := map[string]any{}
	if v, ok := previousCfg[DeprecatedFieldApplyThreshold].(float64); ok && v > 0 {
		m[DeprecatedFieldApplyThreshold] = p.ApplyThreshold
		return m
	}

	strategy := applyThresholdStrategyToMap(p.ApplyThresholdStrategy)
	if strategy != nil {
		m[FieldApplyThresholdStrategy] = strategy
	}
	return m
}

// When both DeprecatedFieldApplyThreshold and FieldApplyThresholdStrategy are unset in client configuration
// FieldApplyThresholdStrategy will be used with default value. It is not possible to set default in Schema, only when
// DeprecatedFieldApplyThreshold is missing. If configuration saved from API correspond with default value,
// we will supress diff.
func suppressThresholdStrategyDefaultValueDiff(resource, oldValue, newValue string, d *schema.ResourceData) bool {
	resourcePath := fmt.Sprintf("%s.0", resource)
	isApplyThresholdUnset := d.Get(fmt.Sprintf("%s.%s", resourcePath, DeprecatedFieldApplyThreshold)) == 0.
	if isEmpty(newValue) && isApplyThresholdUnset {
		applyThresholdFromStrategy := d.Get(fmt.Sprintf("%s.%s.0.%s", resourcePath, FieldApplyThresholdStrategy, FieldApplyThresholdStrategyPercentage))
		// Suppress diff if configuration saved from API equals to default
		return applyThresholdFromStrategy == defaultApplyThresholdPercentage
	}

	return oldValue == newValue
}

func suppressMinMaxDiffWhenConstraintsPresent(resource, k, oldValue, newValue string, d *schema.ResourceData) bool {
	raw := d.GetRawConfig()
	if raw.IsNull() {
		return false
	}

	resourceList := raw.GetAttr(resource)
	if resourceList.IsNull() || (!resourceList.Type().IsCollectionType() && !resourceList.Type().IsTupleType()) {
		return false
	}
	resourceElems := resourceList.AsValueSlice()
	if len(resourceElems) == 0 {
		return false
	}

	constraintsVal := resourceElems[0].GetAttr("constraints")
	if constraintsVal.IsNull() || (!constraintsVal.Type().IsCollectionType() && !constraintsVal.Type().IsTupleType()) {
		return false
	}
	return len(constraintsVal.AsValueSlice()) > 0
}

func suppressConfidenceThresholdDefaultValueDiff(resource, oldValue, newValue string, d *schema.ResourceData) bool {
	if isEmpty(newValue) {
		confidenceThreshold := d.Get(fmt.Sprintf("%s.0.%s", resource, FieldConfidenceThreshold))
		// Suppress diff if configuration saved from API equals to default
		return confidenceThreshold == defaultConfidenceThreshold
	}

	return oldValue == newValue
}

func suppressMemoryEventApplyTypeDefaultValueDiff(oldValue, newValue string, d *schema.ResourceData) bool {
	if isEmpty(newValue) {
		applyType := d.Get(fmt.Sprintf("%s.0.%s", FieldMemoryEvent, FieldApplyType))
		// Suppress diff if apply type saved from API equals to default
		return applyType == defaultApplyType
	}

	return oldValue == newValue
}

func suppressAnomalyDetectionDefaultValueDiff(oldValue, newValue string, d *schema.ResourceData) bool {
	if isEmpty(newValue) {
		cpuStallThreshold := d.Get(fmt.Sprintf("%s.0.%s.0.%s", FieldAnomalyDetection, FieldAnomalyDetectionCpuPressure, FieldCpuStallThresholdPercentage))
		minPressuredPodPct := d.Get(fmt.Sprintf("%s.0.%s.0.%s", FieldAnomalyDetection, FieldAnomalyDetectionCpuPressure, FieldMinPressuredPodPercentage))
		// Suppress diff if the API-returned values equal the defaults (meaning no explicit config is needed)
		return cpuStallThreshold == defaultCPUStallThresholdPct && minPressuredPodPct == defaultCPUStallMinPressuredPodPct
	}

	return oldValue == newValue
}

// suppressInfiniteMemoryScalingRemovalDiff hides the diff produced when the
// infinite_memory_scaling block is not configured. The API fills a default for
// every policy, so without this a policy with the block unconfigured would show
// the block being removed on every plan.
func suppressInfiniteMemoryScalingRemovalDiff(_, _, newValue string, d *schema.ResourceData) bool {
	if d != nil && rawConfigHasField(d.GetRawConfig(), FieldAnomalyDetection, FieldAnomalyDetectionInfiniteMemoryScaling) {
		return false
	}
	return isEmpty(newValue)
}

func isEmpty(value string) bool {
	return value == "" || value == "0"
}

func defaultMinConstraintValue(resource string) (float64, bool) {
	switch resource {
	case "cpu":
		return defaultCPUConstraintMin, true
	case "memory":
		return defaultMemoryConstraintMin, true
	default:
		return 0, false
	}
}

func suppressConstraintMinCount(k, old, _ string, d *schema.ResourceData) bool {
	if !strings.HasSuffix(k, ".min.#") {
		return false
	}
	parts := strings.Split(k, ".")
	resource := parts[0]

	// Do not suppress if min is configured explicitly in the config
	if d != nil && rawConfigHasField(d.GetRawConfig(), resource, "constraints", "min") {
		return false
	}

	// Do not suppress when max uses percentage strategy (API cannot auto-fill
	// percentage-based min, so we must detect the min removal and send nil)
	maxPctPath := fmt.Sprintf("%s.0.constraints.0.max.0.percentage_of_original", resource)
	if _, ok := d.GetOk(maxPctPath); ok {
		return false
	}

	defaultVal, ok := defaultMinConstraintValue(resource)
	if !ok {
		return false
	}

	// old == "1" means state had a min block; old == "0" means state had none.
	// Only suppress when state had min (1→0) and config removes it.
	if old != "1" {
		return false
	}

	constPath := fmt.Sprintf("%s.0.constraints.0.min.0.constant", resource)
	val, ok := d.GetOk(constPath)
	if !ok {
		return false
	}
	fval, ok := val.(float64)
	if !ok {
		return false
	}
	return fval == defaultVal
}

func suppressDefaultMinValue(k, old, _ string, d *schema.ResourceData) bool {
	if !strings.Contains(k, ".min.") {
		return false
	}
	parts := strings.Split(k, ".")
	resource := parts[0]

	if d != nil && rawConfigHasField(d.GetRawConfig(), resource, "constraints", "min") {
		return false
	}

	defaultVal, ok := defaultMinConstraintValue(resource)
	if !ok {
		return false
	}

	oldVal, err := strconv.ParseFloat(old, 64)
	if err != nil {
		return false
	}
	return oldVal == defaultVal
}

func toWorkloadResourceLimit(obj map[string]any) (*sdk.WorkloadoptimizationV1ResourceLimitStrategy, error) {
	if len(obj) == 0 {
		return nil, nil
	}

	out := &sdk.WorkloadoptimizationV1ResourceLimitStrategy{}
	strategy, err := mustGetValue[string](obj, FieldLimitStrategyType)
	if err != nil {
		return nil, err
	}
	out.Type = sdk.WorkloadoptimizationV1ResourceLimitStrategyType(*strategy)
	if onlyIfOriginalLower, err := mustGetValue[bool](obj, FieldLimitStrategyOnlyIfOriginalLower); err == nil {
		out.OnlyIfOriginalLower = onlyIfOriginalLower
	}
	if onlyIfOriginalExist, err := mustGetValue[bool](obj, FieldLimitStrategyOnlyIfOriginalExist); err == nil {
		out.OnlyIfOriginalExist = onlyIfOriginalExist
	}
	switch out.Type {
	case sdk.WorkloadoptimizationV1ResourceLimitStrategyTypeNOLIMIT, sdk.WorkloadoptimizationV1ResourceLimitStrategyTypeKEEPLIMITS, sdk.WorkloadoptimizationV1ResourceLimitStrategyTypeMAINTAINRATIO:
		out.Multiplier, err = mustGetValue[float64](obj, FieldLimitStrategyMultiplier)
		if err == nil {
			return nil, fmt.Errorf(`%q limit type doesn't accept multiplier value`, out.Type)
		}
		return out, nil
	case sdk.WorkloadoptimizationV1ResourceLimitStrategyTypeMULTIPLIER:
		out.Multiplier, err = mustGetValue[float64](obj, FieldLimitStrategyMultiplier)
		if err != nil {
			return nil, err
		}
		return out, nil
	default:
		return nil, fmt.Errorf(`unknown limit type %q`, out.Type)
	}
}

func hasResourceField(obj map[string]any, field string) bool {
	v, ok := obj[field]
	if !ok || v == nil {
		return false
	}
	if arr, ok := v.([]any); ok && len(arr) == 0 {
		return false
	}
	return true
}

func toWorkloadResourcePercentageThresholdStrategy(percentage float64) *sdk.WorkloadoptimizationV1ApplyThresholdStrategy {
	return &sdk.WorkloadoptimizationV1ApplyThresholdStrategy{
		PercentageThreshold: &sdk.WorkloadoptimizationV1ApplyThresholdStrategyPercentageThreshold{
			Percentage: percentage,
		},
	}
}

func toWorkloadResourceDefaultAdaptiveThresholdStrategy() *sdk.WorkloadoptimizationV1ApplyThresholdStrategy {
	return &sdk.WorkloadoptimizationV1ApplyThresholdStrategy{
		DefaultAdaptiveThreshold: &sdk.WorkloadoptimizationV1ApplyThresholdStrategyDefaultAdaptiveThreshold{},
	}
}

func toWorkloadResourceCustomAdaptiveThresholdStrategy(numerator, denominator, exponent float64) *sdk.WorkloadoptimizationV1ApplyThresholdStrategy {
	return &sdk.WorkloadoptimizationV1ApplyThresholdStrategy{
		CustomAdaptiveThreshold: &sdk.WorkloadoptimizationV1ApplyThresholdStrategyCustomAdaptiveThreshold{
			Numerator:   numerator,
			Denominator: denominator,
			Exponent:    exponent,
		},
	}
}

func toWorkloadScalingPoliciesMap(previousCfg map[string]any, p sdk.WorkloadoptimizationV1ResourcePolicies) []map[string]any {
	m := map[string]any{
		"function": p.Function,
		"args":     p.Args,
		"overhead": p.Overhead,
	}

	hasConstraints := hasResourceField(previousCfg, "constraints")
	hasMin := hasResourceField(previousCfg, "min")
	hasMax := hasResourceField(previousCfg, "max")
	hasLegacy := hasMin || hasMax

	if p.Constraints != nil && (hasConstraints || !hasLegacy) {
		m["constraints"] = constraintsToMap(p.Constraints)
		m["min"] = (*float64)(nil)
		m["max"] = (*float64)(nil)
	}

	if _, constraintsWritten := m["constraints"]; !constraintsWritten {
		m["min"] = p.Min
		m["max"] = p.Max
	}

	if p.LookBackPeriodSeconds != nil {
		m["look_back_period_seconds"] = int(*p.LookBackPeriodSeconds)
	}

	if p.Limit != nil {
		limit := map[string]any{}

		limit[FieldLimitStrategyType] = p.Limit.Type
		if p.Limit.Multiplier != nil {
			limit[FieldLimitStrategyMultiplier] = *p.Limit.Multiplier
		}
		if p.Limit.OnlyIfOriginalLower != nil {
			limit[FieldLimitStrategyOnlyIfOriginalLower] = *p.Limit.OnlyIfOriginalLower
		}
		if p.Limit.OnlyIfOriginalExist != nil {
			limit[FieldLimitStrategyOnlyIfOriginalExist] = *p.Limit.OnlyIfOriginalExist
		}
		m[FieldLimitStrategy] = []map[string]any{limit}
	}

	m = lo.Assign(m, mapApplyStrategyBasedOnPreviousConfig(p, previousCfg))

	if p.ManagementOption != nil {
		m["management_option"] = string(*p.ManagementOption)
	}

	return []map[string]any{m}
}

func constraintsToMap(c *sdk.WorkloadoptimizationV1ConstraintsV2) []map[string]any {
	m := map[string]any{}
	if c.Min != nil {
		strategy := map[string]any{}
		if c.Min.Constant != nil {
			strategy["constant"] = c.Min.Constant.Value
		}
		if c.Min.PercentageOfOriginal != nil {
			strategy["percentage_of_original"] = c.Min.PercentageOfOriginal.Value
		}
		m["min"] = []map[string]any{strategy}
	}
	if c.Max != nil {
		strategy := map[string]any{}
		if c.Max.Constant != nil {
			strategy["constant"] = c.Max.Constant.Value
		}
		if c.Max.PercentageOfOriginal != nil {
			strategy["percentage_of_original"] = c.Max.PercentageOfOriginal.Value
		}
		m["max"] = []map[string]any{strategy}
	}
	return []map[string]any{m}
}

func applyThresholdStrategyToMap(s *sdk.WorkloadoptimizationV1ApplyThresholdStrategy) []map[string]any {
	if s == nil {
		return nil
	}
	m := map[string]any{}

	if s.PercentageThreshold != nil {
		m[FieldApplyThresholdStrategyType] = FieldApplyThresholdStrategyPercentageType
		m[FieldApplyThresholdStrategyPercentage] = s.PercentageThreshold.Percentage
	}
	if s.DefaultAdaptiveThreshold != nil {
		m[FieldApplyThresholdStrategyType] = FieldApplyThresholdStrategyDefaultAdaptiveType
	}
	if s.CustomAdaptiveThreshold != nil {
		m[FieldApplyThresholdStrategyType] = FieldApplyThresholdStrategyCustomAdaptiveType
		m[FieldApplyThresholdStrategyNumerator] = s.CustomAdaptiveThreshold.Numerator
		m[FieldApplyThresholdStrategyDenominator] = fmt.Sprintf("%g", s.CustomAdaptiveThreshold.Denominator)
		m[FieldApplyThresholdStrategyExponent] = s.CustomAdaptiveThreshold.Exponent
	}

	if len(m) == 0 {
		return nil
	}

	return []map[string]any{m}
}

func toConfidence(confidence map[string]any) *sdk.WorkloadoptimizationV1ConfidenceSettings {
	if len(confidence) == 0 {
		return nil
	}

	result := &sdk.WorkloadoptimizationV1ConfidenceSettings{}

	if v, ok := confidence[FieldConfidenceThreshold].(float64); ok {
		result.Threshold = &v
	}

	return result
}

func toConfidenceMap(s *sdk.WorkloadoptimizationV1ConfidenceSettings) []map[string]any {
	if s == nil {
		return nil
	}

	m := map[string]any{
		FieldConfidenceThreshold: s.Threshold,
	}

	return []map[string]any{m}
}

func toStartup(startup map[string]any) *sdk.WorkloadoptimizationV1StartupSettings {
	if len(startup) == 0 {
		return nil
	}
	result := &sdk.WorkloadoptimizationV1StartupSettings{}

	if v, ok := startup["period_seconds"].(int); ok && v > 0 {
		result.PeriodSeconds = lo.ToPtr(int32(v))
	}

	if v, ok := startup[FieldStartupTwoPhaseRecommendations].([]any); ok && len(v) > 0 {
		if tpr, ok := v[0].(map[string]any); ok && len(tpr) > 0 {
			result.TwoPhaseRecommendations = toTwoPhaseRecommendations(tpr)
		}
	}

	return result
}

func toTwoPhaseRecommendations(obj map[string]any) *sdk.WorkloadoptimizationV1TwoPhaseRecommendations {
	out := &sdk.WorkloadoptimizationV1TwoPhaseRecommendations{}

	if v, ok := obj[FieldStartupTwoPhaseRecommendationsEnabled].(bool); ok {
		out.Enabled = v
	}

	if v, ok := obj[FieldStartupTwoPhaseRecommendationsRequestsOnStartup].([]any); ok && len(v) > 0 {
		if rq, ok := v[0].(map[string]any); ok && len(rq) > 0 {
			out.RequestsOnStartup = toResourceQuantity(rq)
		}
	}

	return out
}

func toResourceQuantity(obj map[string]any) *sdk.WorkloadoptimizationV1ResourceQuantity {
	out := &sdk.WorkloadoptimizationV1ResourceQuantity{}
	if v, ok := obj[FieldStartupTwoPhaseRecommendationsCpuCores].(float64); ok {
		out.CpuCores = lo.ToPtr(v)
	}
	if v, ok := obj[FieldStartupTwoPhaseRecommendationsMemoryGib].(float64); ok {
		out.MemoryGib = lo.ToPtr(v)
	}
	return out
}

func toStartupMap(s *sdk.WorkloadoptimizationV1StartupSettings) []map[string]any {
	if s == nil {
		return nil
	}

	m := map[string]any{}

	if s.PeriodSeconds != nil {
		m["period_seconds"] = int(*s.PeriodSeconds)
	}

	if s.TwoPhaseRecommendations != nil {
		m[FieldStartupTwoPhaseRecommendations] = toTwoPhaseRecommendationsMap(s.TwoPhaseRecommendations)
	}

	if len(m) == 0 {
		return nil
	}

	return []map[string]any{m}
}

func toTwoPhaseRecommendationsMap(tpr *sdk.WorkloadoptimizationV1TwoPhaseRecommendations) []map[string]any {
	if tpr == nil {
		return nil
	}

	m := map[string]any{
		FieldStartupTwoPhaseRecommendationsEnabled: tpr.Enabled,
	}

	if tpr.RequestsOnStartup != nil {
		m[FieldStartupTwoPhaseRecommendationsRequestsOnStartup] = toResourceQuantityMap(tpr.RequestsOnStartup)
	}

	return []map[string]any{m}
}

func toResourceQuantityMap(rq *sdk.WorkloadoptimizationV1ResourceQuantity) []map[string]any {
	if rq == nil {
		return nil
	}

	m := map[string]any{}
	if rq.CpuCores != nil {
		m[FieldStartupTwoPhaseRecommendationsCpuCores] = *rq.CpuCores
	}
	if rq.MemoryGib != nil {
		m[FieldStartupTwoPhaseRecommendationsMemoryGib] = *rq.MemoryGib
	}

	if len(m) == 0 {
		return nil
	}

	return []map[string]any{m}
}

func toDownscaling(downscaling map[string]any) *sdk.WorkloadoptimizationV1DownscalingSettings {
	if len(downscaling) == 0 {
		return nil
	}

	result := &sdk.WorkloadoptimizationV1DownscalingSettings{}

	if v, ok := downscaling[FieldApplyType].(string); ok && v != "" {
		result.ApplyType = lo.ToPtr(sdk.WorkloadoptimizationV1ApplyType(v))
	}

	return result
}

func toDownscalingMap(s *sdk.WorkloadoptimizationV1DownscalingSettings) []map[string]any {
	if s == nil {
		return nil
	}

	m := map[string]any{}

	if s.ApplyType != nil {
		m[FieldApplyType] = string(*s.ApplyType)
	}

	if len(m) == 0 {
		return nil
	}

	return []map[string]any{m}
}

func toMemoryEvent(memoryEvent map[string]any) *sdk.WorkloadoptimizationV1MemoryEventSettings {
	if len(memoryEvent) == 0 {
		return nil
	}

	result := &sdk.WorkloadoptimizationV1MemoryEventSettings{}

	if v, ok := memoryEvent[FieldApplyType].(string); ok && v != "" {
		result.ApplyType = lo.ToPtr(sdk.WorkloadoptimizationV1ApplyType(v))
	}

	return result
}

func toMemoryEventMap(s *sdk.WorkloadoptimizationV1MemoryEventSettings) []map[string]any {
	if s == nil {
		return nil
	}

	m := map[string]any{}

	if s.ApplyType != nil {
		m[FieldApplyType] = string(*s.ApplyType)
	}

	if len(m) == 0 {
		return nil
	}

	return []map[string]any{m}
}

func toAntiAffinity(antiAffinity map[string]any) *sdk.WorkloadoptimizationV1AntiAffinitySettings {
	if len(antiAffinity) == 0 {
		return nil
	}

	result := &sdk.WorkloadoptimizationV1AntiAffinitySettings{}

	if v, ok := antiAffinity["consider_anti_affinity"].(bool); ok {
		result.ConsiderAntiAffinity = lo.ToPtr(v)
	}

	return result
}

func toAntiAffinityMap(s *sdk.WorkloadoptimizationV1AntiAffinitySettings) []map[string]any {
	if s == nil {
		return nil
	}

	m := map[string]any{}

	if s.ConsiderAntiAffinity != nil {
		m["consider_anti_affinity"] = *s.ConsiderAntiAffinity
	}

	if len(m) == 0 {
		return nil
	}

	return []map[string]any{m}
}

func toHpaConverters(in []any) *[]sdk.WorkloadoptimizationV1HPAConverters {
	if len(in) == 0 {
		return nil
	}
	out := make([]sdk.WorkloadoptimizationV1HPAConverters, 0, len(in))
	for _, v := range in {
		m, ok := v.(map[string]any)
		if !ok {
			continue
		}
		converterType, ok := m[FieldHpaConverterType].(string)
		if !ok {
			continue
		}
		out = append(out, sdk.WorkloadoptimizationV1HPAConverters{
			Type: sdk.WorkloadoptimizationV1HPAConverterType(converterType),
		})
	}
	if len(out) == 0 {
		return nil
	}
	return &out
}

func toHpaConvertersMap(s *[]sdk.WorkloadoptimizationV1HPAConverters) []map[string]any {
	if s == nil || len(*s) == 0 {
		return nil
	}
	result := make([]map[string]any, len(*s))
	for i, elem := range *s {
		result[i] = map[string]any{
			FieldHpaConverterType: string(elem.Type),
		}
	}
	return result
}

func toPredictiveScalingMap(s *sdk.WorkloadoptimizationV1PredictiveScalingSettings) []map[string]any {
	if s == nil || s.Cpu == nil {
		return nil
	}

	return []map[string]any{
		{
			FieldCPU: toPredictiveScalingResourceMap(s.Cpu),
		},
	}
}

func toPredictiveScaling(m map[string]any) *sdk.WorkloadoptimizationV1PredictiveScalingSettings {
	if len(m) == 0 {
		return nil
	}

	cpuResource := toPredictiveScalingResource(getFirstElem(m, FieldCPU))
	if cpuResource == nil {
		return nil
	}

	return &sdk.WorkloadoptimizationV1PredictiveScalingSettings{
		Cpu: cpuResource,
	}
}

func toScopeMap(s *sdk.WorkloadoptimizationV1ScopeSettings) []map[string]any {
	if s == nil || s.Preset == nil {
		return nil
	}

	return []map[string]any{
		{
			FieldScopePreset: string(*s.Preset),
		},
	}
}

func toScope(m map[string]any) *sdk.WorkloadoptimizationV1ScopeSettings {
	if len(m) == 0 {
		return nil
	}

	preset, ok := m[FieldScopePreset].(string)
	if !ok || preset == "" {
		return nil
	}

	presetValue := sdk.WorkloadoptimizationV1ScopePreset(preset)

	return &sdk.WorkloadoptimizationV1ScopeSettings{
		Preset: &presetValue,
	}
}

func toPredictiveScalingResourceMap(s *sdk.WorkloadoptimizationV1PredictiveScaling) []map[string]any {
	if s == nil {
		return nil
	}

	return []map[string]any{
		{
			FieldEnabled: s.Enabled,
		},
	}
}

func toPredictiveScalingResource(m map[string]any) *sdk.WorkloadoptimizationV1PredictiveScaling {
	if len(m) == 0 {
		return nil
	}

	r := &sdk.WorkloadoptimizationV1PredictiveScaling{}

	if v, ok := m[FieldEnabled].(bool); ok {
		r.Enabled = v
	}

	return r
}

func toRolloutBehavior(m map[string]any) *sdk.WorkloadoptimizationV1RolloutBehaviorSettings {
	if len(m) == 0 {
		return nil
	}

	r := &sdk.WorkloadoptimizationV1RolloutBehaviorSettings{}
	if v, ok := m[FieldRolloutBehaviorType].(string); ok && v != "" {
		r.Type = lo.ToPtr(sdk.WorkloadoptimizationV1RolloutBehaviorType(v))
	}
	if v, ok := m[FieldRolloutBehaviorPreferOneByOneType].(bool); ok {
		r.PreferOneByOne = lo.ToPtr(v)
	}
	if v, ok := m[FieldRolloutBehaviorDelaySeconds].(int); ok {
		r.DelaySeconds = lo.ToPtr(int32(v))
	}

	if r.Type == nil && r.PreferOneByOne == nil && r.DelaySeconds == nil {
		return nil
	}

	return r
}

func toRolloutBehaviorMap(s *sdk.WorkloadoptimizationV1RolloutBehaviorSettings) []map[string]any {
	if s == nil {
		return nil
	}

	if s.Type == nil && s.PreferOneByOne == nil && s.DelaySeconds == nil {
		return nil
	}

	m := map[string]any{}
	if s.Type != nil {
		m[FieldRolloutBehaviorType] = string(*s.Type)
	}
	if s.PreferOneByOne != nil {
		m[FieldRolloutBehaviorPreferOneByOneType] = *s.PreferOneByOne
	}
	if s.DelaySeconds != nil {
		m[FieldRolloutBehaviorDelaySeconds] = int(*s.DelaySeconds)
	}

	return []map[string]any{m}
}

func toAnomalyDetection(m map[string]any) *sdk.WorkloadoptimizationV1AnomalyDetectionSettings {
	if len(m) == 0 {
		return nil
	}
	result := &sdk.WorkloadoptimizationV1AnomalyDetectionSettings{}
	if cpuPressure := getFirstElem(m, FieldAnomalyDetectionCpuPressure); cpuPressure != nil {
		result.CpuPressure = &sdk.WorkloadoptimizationV1CPUPressureSettings{
			// schema already handles type validation, so casting is safe
			CpuStallThresholdPercentage: cpuPressure[FieldCpuStallThresholdPercentage].(float64),
			MinPressuredPodPercentage:   cpuPressure[FieldMinPressuredPodPercentage].(float64),
		}
	}
	if ims := getFirstElem(m, FieldAnomalyDetectionInfiniteMemoryScaling); ims != nil {
		result.InfiniteMemoryScaling = &sdk.WorkloadoptimizationV1InfiniteMemoryScalingSettings{
			Enabled: ims[FieldInfiniteMemoryScalingEnabled].(bool),
		}
	}
	return result
}

func toAnomalyDetectionMap(s *sdk.WorkloadoptimizationV1AnomalyDetectionSettings) []map[string]any {
	if s == nil {
		return nil
	}
	m := map[string]any{}
	if s.CpuPressure != nil {
		m[FieldAnomalyDetectionCpuPressure] = []map[string]any{
			{
				FieldCpuStallThresholdPercentage: s.CpuPressure.CpuStallThresholdPercentage,
				FieldMinPressuredPodPercentage:   s.CpuPressure.MinPressuredPodPercentage,
			},
		}
	}
	if s.InfiniteMemoryScaling != nil {
		m[FieldAnomalyDetectionInfiniteMemoryScaling] = []map[string]any{
			{
				FieldInfiniteMemoryScalingEnabled: s.InfiniteMemoryScaling.Enabled,
			},
		}
	}
	if len(m) == 0 {
		return nil
	}
	return []map[string]any{m}
}

func toJvm(m map[string]any) *sdk.WorkloadoptimizationV1JVMSettings {
	if len(m) == 0 {
		return nil
	}
	result := &sdk.WorkloadoptimizationV1JVMSettings{}
	if v, ok := m["auto_instrument"].(bool); ok {
		result.AutoInstrument = lo.ToPtr(v)
	}
	if mem := getFirstElem(m, "memory"); mem != nil {
		result.Memory = &sdk.WorkloadoptimizationV1JVMMemorySettings{}
		if v, ok := mem["optimization"].(bool); ok {
			result.Memory.Optimization = v
		}
	}
	return result
}

func toJvmMap(s *sdk.WorkloadoptimizationV1JVMSettings) []map[string]any {
	if s == nil {
		return nil
	}
	m := map[string]any{}
	if s.AutoInstrument != nil {
		m["auto_instrument"] = *s.AutoInstrument
	}
	if s.Memory != nil {
		m["memory"] = []map[string]any{{
			"optimization": s.Memory.Optimization,
		}}
	}
	if len(m) == 0 {
		return nil
	}
	return []map[string]any{m}
}

func getWorkloadScalingPolicyByName(ctx context.Context, client sdk.ClientWithResponsesInterface, clusterID, name string) (*sdk.WorkloadoptimizationV1WorkloadScalingPolicy, error) {
	list, err := client.WorkloadOptimizationAPIListWorkloadScalingPoliciesWithResponse(ctx, clusterID)
	if e := checkIfRetryable(list, err); e != nil {
		return nil, e
	}

	for _, sp := range list.JSON200.Items {
		if sp.Name == name {
			return &sp, nil
		}
	}
	return nil, fmt.Errorf("policy with name %q not found", name)
}

func toAssignmentRules(in map[string]any) (*[]sdk.WorkloadoptimizationV1ScalingPolicyAssignmentRule, error) {
	if len(in) == 0 {
		return nil, nil
	}

	rules, ok := in["rules"].([]any)
	if !ok || len(rules) == 0 {
		return &[]sdk.WorkloadoptimizationV1ScalingPolicyAssignmentRule{}, nil
	}

	result := make([]sdk.WorkloadoptimizationV1ScalingPolicyAssignmentRule, len(rules))
	for i, rule := range rules {
		ruleMap := rule.(map[string]any)

		nsRules, err := toNamespaceAssignmentRule(ruleMap)
		if err != nil {
			return nil, fmt.Errorf("field assignment_rules[%d].namespace: %w", i, err)
		}

		wRules, err := toWorkloadAssignmentRule(ruleMap)
		if err != nil {
			return nil, fmt.Errorf("field assignment_rules[%d].workload: %w", i, err)
		}
		if nsRules == nil && wRules == nil {
			continue
		}
		result[i] = sdk.WorkloadoptimizationV1ScalingPolicyAssignmentRule{
			Workload:  wRules,
			Namespace: nsRules,
		}
	}

	return &result, nil
}

func toNamespaceAssignmentRule(ruleMap map[string]any) (*sdk.WorkloadoptimizationV1KubernetesNamespaceMatcher, error) {
	namespaceMap := getFirstElem(ruleMap, "namespace")
	if namespaceMap == nil {
		return nil, nil
	}

	namespaceMatcher := &sdk.WorkloadoptimizationV1KubernetesNamespaceMatcher{}

	if names := readOptionalValue[[]any](namespaceMap, "names"); names != nil {
		namespaceMatcher.Names = lo.ToPtr(toStringList(*names))
	}

	labels, err := toKubernetesLabelExpressionMatcher(namespaceMap)
	if err != nil {
		return nil, err
	}
	namespaceMatcher.LabelsExpressions = labels

	return namespaceMatcher, nil
}

func toKubernetesLabelExpressionMatcher(namespaceMap map[string]any) (*[]sdk.WorkloadoptimizationV1KubernetesLabelExpressionMatcher, error) {
	exprs := readOptionalValue[[]any](namespaceMap, "labels_expressions")
	if exprs == nil {
		return nil, nil
	}
	expressions := make([]sdk.WorkloadoptimizationV1KubernetesLabelExpressionMatcher, len(*exprs))
	for j, expr := range *exprs {
		exprMap := expr.(map[string]any)
		key := readOptionalValue[string](exprMap, "key")

		operator, err := mustGetValue[string](exprMap, "operator")
		if err != nil {
			return nil, err
		}

		expressions[j] = sdk.WorkloadoptimizationV1KubernetesLabelExpressionMatcher{
			Key:      key,
			Operator: toLabelSelectorOperator(*operator),
		}

		values := readOptionalValue[[]any](exprMap, "values")
		if values != nil {
			expressions[j].Values = toStringList(*values)
		}
	}
	return &expressions, nil
}

func toWorkloadAssignmentRule(ruleMap map[string]any) (*sdk.WorkloadoptimizationV1KubernetesWorkloadMatcher, error) {
	workloadMap := getFirstElem(ruleMap, "workload")
	if workloadMap == nil {
		return nil, nil
	}

	workloadMatcher := &sdk.WorkloadoptimizationV1KubernetesWorkloadMatcher{}

	if gvk := readOptionalValue[[]any](workloadMap, "gvk"); gvk != nil {
		workloadMatcher.Gvk = lo.ToPtr(toStringList(*gvk))
	}

	labels, err := toKubernetesLabelExpressionMatcher(workloadMap)
	if err != nil {
		return nil, err
	}
	workloadMatcher.LabelsExpressions = labels

	return workloadMatcher, nil
}

func getFirstElem(in map[string]any, key string) map[string]any {
	list, ok := in[key].([]any)
	if !ok || len(list) == 0 {
		return nil
	}
	elem, ok := list[0].(map[string]any)
	if !ok {
		return nil
	}
	return elem
}

func toLabelSelectorOperator(in string) sdk.WorkloadoptimizationV1KubernetesLabelSelectorOperator {
	switch in {
	case K8sLabelInOperator:
		return sdk.WorkloadoptimizationV1KubernetesLabelSelectorOperatorKUBERNETESLABELSELECTOROPIN
	case K8sLabelNotInOperator:
		return sdk.WorkloadoptimizationV1KubernetesLabelSelectorOperatorKUBERNETESLABELSELECTOROPNOTIN
	case K8sLabelExistsOperator:
		return sdk.WorkloadoptimizationV1KubernetesLabelSelectorOperatorKUBERNETESLABELSELECTOROPEXISTS
	case K8sLabelDoesNotExistOperator:
		return sdk.WorkloadoptimizationV1KubernetesLabelSelectorOperatorKUBERNETESLABELSELECTOROPDOESNOTEXIST
	case K8sLabelContainsOperator:
		return sdk.WorkloadoptimizationV1KubernetesLabelSelectorOperatorKUBERNETESLABELSELECTOROPCONTAINS
	case K8sLabelRegexOperator:
		return sdk.WorkloadoptimizationV1KubernetesLabelSelectorOperatorKUBERNETESLABELSELECTOROPREGEX
	}
	return sdk.WorkloadoptimizationV1KubernetesLabelSelectorOperatorKUBERNETESLABELSELECTOROPUNSPECIFIED
}

func toAssignmentRulesMap(previous map[string]any, rules *[]sdk.WorkloadoptimizationV1ScalingPolicyAssignmentRule) []any {
	if rules == nil {
		return nil
	}

	if len(*rules) == 0 && len(previous) == 0 {
		return nil
	}

	result := make([]map[string]any, len(*rules))
	for i, rule := range *rules {
		ruleMap := make(map[string]any)

		if rule.Namespace != nil {
			namespaceMap := make(map[string]any)

			if rule.Namespace.Names != nil {
				namespaceMap["names"] = *rule.Namespace.Names
			}

			if rule.Namespace.LabelsExpressions != nil && len(*rule.Namespace.LabelsExpressions) > 0 {
				namespaceMap["labels_expressions"] = toK8sLabelsExpressionsMap(*rule.Namespace.LabelsExpressions)
			}

			ruleMap["namespace"] = []map[string]any{namespaceMap}
		}

		if rule.Workload != nil {
			workloadMap := make(map[string]any)

			if rule.Workload.Gvk != nil && len(*rule.Workload.Gvk) > 0 {
				workloadMap["gvk"] = *rule.Workload.Gvk
			}

			if rule.Workload.LabelsExpressions != nil && len(*rule.Workload.LabelsExpressions) > 0 {
				workloadMap["labels_expressions"] = toK8sLabelsExpressionsMap(*rule.Workload.LabelsExpressions)
			}

			ruleMap["workload"] = []map[string]any{workloadMap}
		}

		result[i] = ruleMap
	}

	return []any{
		map[string]any{
			"rules": result,
		},
	}
}

func toK8sLabelsExpressionsMap(in []sdk.WorkloadoptimizationV1KubernetesLabelExpressionMatcher) []map[string]any {
	expressions := make([]map[string]any, len(in))
	for j, expr := range in {
		expressions[j] = map[string]any{
			"key":      expr.Key,
			"operator": labelSelectorOperatorMap(expr.Operator),
			"values":   expr.Values,
		}
	}
	return expressions
}

func labelSelectorOperatorMap(in sdk.WorkloadoptimizationV1KubernetesLabelSelectorOperator) string {
	switch in {
	case sdk.WorkloadoptimizationV1KubernetesLabelSelectorOperatorKUBERNETESLABELSELECTOROPIN:
		return K8sLabelInOperator
	case sdk.WorkloadoptimizationV1KubernetesLabelSelectorOperatorKUBERNETESLABELSELECTOROPNOTIN:
		return K8sLabelNotInOperator
	case sdk.WorkloadoptimizationV1KubernetesLabelSelectorOperatorKUBERNETESLABELSELECTOROPEXISTS:
		return K8sLabelExistsOperator
	case sdk.WorkloadoptimizationV1KubernetesLabelSelectorOperatorKUBERNETESLABELSELECTOROPDOESNOTEXIST:
		return K8sLabelDoesNotExistOperator
	case sdk.WorkloadoptimizationV1KubernetesLabelSelectorOperatorKUBERNETESLABELSELECTOROPCONTAINS:
		return K8sLabelContainsOperator
	case sdk.WorkloadoptimizationV1KubernetesLabelSelectorOperatorKUBERNETESLABELSELECTOROPREGEX:
		return K8sLabelRegexOperator
	}
	return "unspecified"
}
