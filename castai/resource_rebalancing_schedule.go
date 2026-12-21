package castai

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"time"

	"github.com/google/uuid"
	"github.com/hashicorp/go-cty/cty"
	"github.com/hashicorp/terraform-plugin-log/tflog"
	"github.com/hashicorp/terraform-plugin-sdk/v2/diag"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/validation"
	"github.com/samber/lo"

	"github.com/castai/terraform-provider-castai/castai/sdk"
)

func resourceRebalancingSchedule() *schema.Resource {
	return &schema.Resource{
		CreateContext: resourceRebalancingScheduleCreate,
		ReadContext:   resourceRebalancingScheduleRead,
		DeleteContext: resourceRebalancingScheduleDelete,
		UpdateContext: resourceRebalancingScheduleUpdate,
		Importer: &schema.ResourceImporter{
			StateContext: rebalancingScheduleStateImporter,
		},
		CustomizeDiff: resourceRebalancingScheduleCustomizeDiff,
		Description: "CAST AI rebalancing schedule resource to manage rebalancing schedules. " +
			"The `keep_drain_timeout_nodes` attribute is deprecated in favor of `evict_gracefully` " +
			"(both are aliases of the same setting); migrate by renaming the attribute and keeping the same value.",

		Timeouts: &schema.ResourceTimeout{
			Create: schema.DefaultTimeout(1 * time.Minute),
			Read:   schema.DefaultTimeout(1 * time.Minute),
			Update: schema.DefaultTimeout(1 * time.Minute),
			Delete: schema.DefaultTimeout(1 * time.Minute),
		},

		Schema: map[string]*schema.Schema{
			"name": {
				Type:             schema.TypeString,
				Required:         true,
				ValidateDiagFunc: validation.ToDiagFunc(validation.StringIsNotWhiteSpace),
				Description:      "Name of the schedule.",
			},
			"schedule": {
				Type:     schema.TypeList,
				Required: true,
				MaxItems: 1,
				Elem: &schema.Resource{
					Schema: map[string]*schema.Schema{
						"cron": {
							Type:             schema.TypeString,
							Required:         true,
							ValidateDiagFunc: validation.ToDiagFunc(validation.StringIsNotWhiteSpace),
							Description: "Cron expression defining when the schedule should trigger.\n\n" +
								"  The `cron` expression can optionally include the `CRON_TZ` variable at the beginning to specify the timezone in which the schedule should be interpreted.\n\n" +
								"  Example:\n" +
								"  ```plaintext\n" +
								"  CRON_TZ=America/New_York 0 12 * * ?\n" +
								"  ```\n" +
								"  In the example above, the `CRON_TZ` variable is set to \"America/New_York\" indicating that the cron expression should be interpreted in the Eastern Time (ET) timezone.\n\n" +
								"  To retrieve a list of available timezone values, you can use the following API endpoint:\n\n" +
								"  GET https://api.cast.ai/v1/time-zones\n\n" +
								"  When using the `CRON_TZ` variable, ensure that the specified timezone is valid and supported by checking the list of available timezones from the API endpoint." +
								"  If the `CRON_TZ` variable is not specified, the cron expression will be interpreted in the UTC timezone.",
						},
					},
				},
			},
			"trigger_conditions": {
				Type:     schema.TypeList,
				Required: true,
				MaxItems: 1,
				Elem: &schema.Resource{
					Schema: map[string]*schema.Schema{
						"savings_percentage": {
							Type:             schema.TypeFloat,
							Required:         true,
							ValidateDiagFunc: validation.ToDiagFunc(validation.FloatAtLeast(0.0)),
							Description:      "Defines the minimum percentage of savings expected.",
						},
						"ignore_savings": {
							Type:        schema.TypeBool,
							Optional:    true,
							Default:     false,
							Description: "If true, the savings percentage will be ignored and the rebalancing will be triggered regardless of the savings percentage.",
						},
					},
				},
			},
			"launch_configuration": {
				Type:     schema.TypeList,
				Required: true,
				MaxItems: 1,
				Elem: &schema.Resource{
					Schema: map[string]*schema.Schema{
						"node_ttl_seconds": {
							Type:             schema.TypeInt,
							Optional:         true,
							ValidateDiagFunc: validation.ToDiagFunc(validation.IntAtLeast(1)),
							Description:      "Specifies amount of time since node creation before the node is allowed to be considered for automated rebalancing.",
						},
						"num_targeted_nodes": {
							Type:             schema.TypeInt,
							Optional:         true,
							ValidateDiagFunc: validation.ToDiagFunc(validation.IntAtLeast(0)),
							Description:      "Maximum number of nodes that will be selected for rebalancing. 0 means all nodes in the cluster can be selected.",
						},
						"targeted_nodes_percentage": {
							Type:             schema.TypeInt,
							Optional:         true,
							ConflictsWith:    []string{"launch_configuration.0.num_targeted_nodes"},
							ValidateDiagFunc: validation.ToDiagFunc(validation.IntBetween(1, 100)),
							Description:      "Maximum percentage (1-100) of eligible nodes that will be selected for rebalancing. Eligible nodes are those matching the launch configuration selector and free of problematic pods. Mutually exclusive with num_targeted_nodes.",
						},
						"rebalancing_min_nodes": {
							Type:             schema.TypeInt,
							Optional:         true,
							ValidateDiagFunc: validation.ToDiagFunc(validation.IntAtLeast(0)),
							Description:      "Minimum number of nodes that should be kept in the cluster after rebalancing.",
						},
						"keep_drain_timeout_nodes": {
							Type:     schema.TypeBool,
							Optional: true,
							// Computed: the API aliases this field to evictGracefully in responses.
							Computed:    true,
							Description: "Defines whether the nodes that failed to get drained until a predefined timeout, will be kept with a rebalancing.cast.ai/status=drain-failed annotation instead of forcefully drained.",
							Deprecated:  "Use evict_gracefully instead. The two fields are aliases of the same setting; migrate by setting evict_gracefully to the same value.",
						},
						"evict_gracefully": {
							Type:     schema.TypeBool,
							Optional: true,
							// Computed: prevents a perpetual diff when removed from config after being set.
							Computed:    true,
							Description: "Defines whether the nodes that failed to get drained until a predefined timeout, will be kept with a rebalancing.cast.ai/status=drain-failed annotation instead of forcefully drained. Replaces the deprecated keep_drain_timeout_nodes.",
						},
						"evict_on_live_migration_failure": {
							Type:        schema.TypeBool,
							Optional:    true,
							Description: "When a required live migration that was attempted fails, the node is drained and its pods evicted instead of keeping the node.",
						},
						"max_simultaneous_drains": {
							Type:             schema.TypeInt,
							Optional:         true,
							ValidateDiagFunc: validation.ToDiagFunc(validation.IntAtLeast(0)),
							Description:      "Number of nodes to drain simultaneously. When unspecified, defaults to unlimited.",
						},
						"split_nodes_in_batches_of": {
							Type:             schema.TypeInt,
							Optional:         true,
							ValidateDiagFunc: validation.ToDiagFunc(validation.IntAtLeast(1)),
							Description:      "If set, the rebalancing plan is executed in batches such that at most this many additional nodes (nodes created minus nodes drained) are alive at any moment during execution, and a node is only drained after its replacement node exists. When unset, the plan executes in a single batch.",
						},
						"aggressive_mode": {
							Type:        schema.TypeBool,
							Optional:    true,
							Description: "Deprecated: Use aggressive_mode_config instead. When enabled, rebalancing considers all problematic pods (pods without controller, job pods, pods with removal-disabled annotation) as not-problematic.",
							Deprecated:  "For equivalent behaviour use aggresive_mode_config = {ignore_local_persistent_volumes = true, ignore_problem_job_pods = true, ignore_problem_removal_disabled_pods = true, ignore_problem_pods_without_controller = true}",
						},
						"aggressive_mode_config": {
							Type:     schema.TypeList,
							MaxItems: 1,
							Optional: true,
							Elem: &schema.Resource{
								Schema: map[string]*schema.Schema{
									"ignore_local_persistent_volumes": {
										Type:        schema.TypeBool,
										Required:    true,
										Description: "Rebalance workloads that use local-path Persistent Volumes. THIS WILL RESULT IN DATA LOSS.",
									},
									"ignore_problem_job_pods": {
										Type:        schema.TypeBool,
										Required:    true,
										Description: "Pods spawned by Jobs or CronJobs will not prevent the Rebalancer from deleting a node on which they run. WARNING: When true, pods spawned by Jobs or CronJobs will be terminated if the Rebalancer picks a node that runs them. As such, they are likely to lose their progress.",
									},
									"ignore_problem_removal_disabled_pods": {
										Type:        schema.TypeBool,
										Required:    true,
										Description: `Pods that are marked with "removal disabled" will not prevent the Rebalancer from deleting a node on which they run. WARNING: When true, such pods will be evicted and disrupted.`,
									},
									"ignore_problem_pods_without_controller": {
										Type:        schema.TypeBool,
										Required:    true,
										Description: "Pods that don't have a controller (bare pods) will not prevent the Rebalancer from deleting a node on which they run. WARNING: When true, such pods might not restart, since they have no controller to do it.",
									},
									"ignore_problem_prevented_drain_pods": {
										Type:        schema.TypeBool,
										Optional:    true,
										Description: "Pods annotated with rebalancing.cast.ai/prevented-drain=true will not prevent the Rebalancer from deleting a node on which they run.",
									},
								},
							},
							Description: "Advanced configuration for the aggressive rebalancing mode. This is the recommended way to configure aggressive rebalancing. Please keep the `aggressive_mode` parameter unset or set it `aggressive_mode=false` before using this config option. When the legacy `aggressive_mode` is set to `true`, it takes precedence over this option.",
						},
						"execution_conditions": {
							Type:     schema.TypeList,
							MaxItems: 1,
							Optional: true,
							Elem: &schema.Resource{
								Schema: map[string]*schema.Schema{
									"enabled": {
										Type:        schema.TypeBool,
										Required:    true,
										Description: "Enables or disables the execution conditions.",
									},
									"achieved_savings_percentage": {
										Type:             schema.TypeInt,
										Optional:         true,
										Default:          0,
										ValidateDiagFunc: validation.ToDiagFunc(validation.IntBetween(0, 100)),
										Description: "The percentage of the predicted savings that must be achieved in order to fully execute the plan." +
											"If the savings are not achieved after creating the new nodes, the plan will fail and delete the created nodes.",
									},
								},
							},
						},
						"selector": {
							Type:             schema.TypeString,
							Optional:         true,
							Description:      "Node selector in JSON format.",
							ValidateDiagFunc: validation.ToDiagFunc(validation.StringIsJSON),
						},
						"target_node_selection_algorithm": {
							Type:        schema.TypeString,
							Optional:    true,
							Description: "Defines the algorithm used to select the target nodes for rebalancing.",
							Default:     "TargetNodeSelectionAlgorithmUtilizedPrice",
							ValidateDiagFunc: validation.ToDiagFunc(validation.StringInSlice([]string{
								"TargetNodeSelectionAlgorithmNormalizedPrice",
								"TargetNodeSelectionAlgorithmUtilizedPrice",
								"TargetNodeSelectionAlgorithmUtilization",
							}, false)),
						},
						"drain_failure_config": {
							Type:     schema.TypeList,
							MaxItems: 1,
							Optional: true,
							Description: "Configures behavior when a node fails to drain during rebalancing. " +
								"Relevant only when `evict_gracefully` is true.",
							Elem: &schema.Resource{
								Schema: map[string]*schema.Schema{
									"disable_uncordon": {
										Type:     schema.TypeBool,
										Optional: true,
										Description: "When true, drain-failed nodes will NOT be automatically uncordoned. " +
											"Defaults to false (nodes are uncordoned after the timeout).",
									},
									"uncordon_after_seconds": {
										Type:     schema.TypeInt,
										Optional: true,
										Description: "Time in seconds after which a drain-failed node is automatically uncordoned. " +
											"Must be between 60 (1m) and 259200 (72h). Defaults to 1800 (30m). " +
											"Ignored when `disable_uncordon` is true.",
										ValidateDiagFunc: validation.ToDiagFunc(validation.IntBetween(60, 259200)),
									},
								},
							},
						},
					},
				},
			},
		},
	}
}

func resourceRebalancingScheduleCreate(ctx context.Context, d *schema.ResourceData, meta any) diag.Diagnostics {
	client := meta.(*ProviderConfig).api

	schedule, err := stateToSchedule(d)
	if err != nil {
		return diag.FromErr(err)
	}

	diags := warnIfAggressiveModeShadowsConfig(d)

	req := sdk.ScheduledRebalancingAPICreateRebalancingScheduleJSONRequestBody{
		Name:                schedule.Name,
		Schedule:            schedule.Schedule,
		LaunchConfiguration: schedule.LaunchConfiguration,
		TriggerConditions:   schedule.TriggerConditions,
	}

	resp, err := client.ScheduledRebalancingAPICreateRebalancingScheduleWithResponse(ctx, req)
	if checkErr := sdk.CheckOKResponse(resp, err); checkErr != nil {
		return append(diags, diag.FromErr(checkErr)...)
	}

	d.SetId(*resp.JSON200.Id)

	return append(diags, resourceRebalancingScheduleRead(ctx, d, meta)...)
}

func resourceRebalancingScheduleRead(ctx context.Context, d *schema.ResourceData, meta any) diag.Diagnostics {
	schedule, err := getRebalancingScheduleById(ctx, meta.(*ProviderConfig).api, d.Id())
	if err != nil {
		return diag.FromErr(err)
	}
	if !d.IsNewResource() && schedule == nil {
		tflog.Warn(ctx, "Rebalancing schedule not found, removing from state", map[string]any{"id": d.Id()})
		d.SetId("")
		return nil
	}

	if err := scheduleToState(schedule, d); err != nil {
		return diag.FromErr(err)
	}

	return nil
}

func resourceRebalancingScheduleUpdate(ctx context.Context, d *schema.ResourceData, meta any) diag.Diagnostics {
	client := meta.(*ProviderConfig).api
	schedule, err := stateToSchedule(d)
	if err != nil {
		return diag.FromErr(err)
	}

	diags := warnIfAggressiveModeShadowsConfig(d)

	req := sdk.ScheduledRebalancingAPIUpdateRebalancingScheduleJSONRequestBody{
		Name:                lo.ToPtr(schedule.Name),
		Schedule:            &schedule.Schedule,
		LaunchConfiguration: &schedule.LaunchConfiguration,
		TriggerConditions:   &schedule.TriggerConditions,
	}

	resp, err := client.ScheduledRebalancingAPIUpdateRebalancingScheduleWithResponse(ctx, &sdk.ScheduledRebalancingAPIUpdateRebalancingScheduleParams{
		Id: lo.ToPtr(d.Id()),
	}, req)
	if checkErr := sdk.CheckOKResponse(resp, err); checkErr != nil {
		return append(diags, diag.FromErr(checkErr)...)
	}
	return append(diags, resourceRebalancingScheduleRead(ctx, d, meta)...)
}

func warnIfAggressiveModeShadowsConfig(d *schema.ResourceData) diag.Diagnostics {
	launchCfg := toSection(d, "launch_configuration")
	if launchCfg == nil {
		return nil
	}
	aggressive, _ := launchCfg["aggressive_mode"].(bool)
	modeCfg, _ := launchCfg["aggressive_mode_config"].([]any)
	if !aggressive || len(modeCfg) == 0 {
		return nil
	}
	return diag.Diagnostics{{
		Severity:      diag.Warning,
		Summary:       "aggressive_mode_config is ignored while aggressive_mode = true",
		Detail:        "The legacy `aggressive_mode` overrides `aggressive_mode_config`, so the granular settings will not be applied and Terraform will report a perpetual diff. Set `aggressive_mode=false` to use `aggressive_mode_config`, or remove the `aggressive_mode_config` block.",
		AttributePath: cty.GetAttrPath("launch_configuration").IndexInt(0).GetAttr("aggressive_mode_config"),
	}}
}

func resourceRebalancingScheduleDelete(ctx context.Context, d *schema.ResourceData, meta any) diag.Diagnostics {
	client := meta.(*ProviderConfig).api
	resp, err := client.ScheduledRebalancingAPIDeleteRebalancingScheduleWithResponse(ctx, d.Id())
	if checkErr := sdk.CheckOKResponse(resp, err); checkErr != nil {
		return diag.FromErr(checkErr)
	}
	return nil
}

func rebalancingScheduleStateImporter(ctx context.Context, d *schema.ResourceData, meta any) ([]*schema.ResourceData, error) {
	client := meta.(*ProviderConfig).api

	// if importing by UUID, nothing to do; if importing by name, fetch schedule ID and set that as resource ID
	if _, err := uuid.Parse(d.Id()); err != nil {
		tflog.Info(ctx, "provided schedule ID is not a UUID, will import by name")
		schedule, err := getRebalancingScheduleByName(ctx, client, d.Id())
		if err != nil {
			return nil, err
		}
		d.SetId(lo.FromPtr(schedule.Id))
	}

	return []*schema.ResourceData{d}, nil
}

// resourceRebalancingScheduleCustomizeDiff rejects plans that set both alias
// fields (keep_drain_timeout_nodes, evict_gracefully) to conflicting values.
func resourceRebalancingScheduleCustomizeDiff(_ context.Context, d *schema.ResourceDiff, _ interface{}) error {
	return validateDrainOptionsAlias(d.GetRawConfig(), d.Get("launch_configuration").([]interface{}))
}

// validateDrainOptionsAlias errors when the raw config sets both alias fields
// with conflicting values; equal values are allowed during migration.
func validateDrainOptionsAlias(rawConfig cty.Value, launchConfig []interface{}) error {
	if !rawConfigHasField(rawConfig, "launch_configuration", "keep_drain_timeout_nodes") ||
		!rawConfigHasField(rawConfig, "launch_configuration", "evict_gracefully") {
		return nil
	}
	if len(launchConfig) == 0 {
		return nil
	}
	section, ok := launchConfig[0].(map[string]interface{})
	if !ok {
		return nil
	}
	keep := section["keep_drain_timeout_nodes"].(bool)
	evict := section["evict_gracefully"].(bool)
	if keep != evict {
		return fmt.Errorf("keep_drain_timeout_nodes is deprecated and aliases evict_gracefully; both are set with conflicting values (keep_drain_timeout_nodes = %t, evict_gracefully = %t). Remove keep_drain_timeout_nodes and set only evict_gracefully", keep, evict)
	}
	return nil
}

// optionalLaunchConfigBool returns nil unless the attribute is set in the raw
// config, so an unset value is omitted from the request body instead of being
// sent as an explicit false.
func optionalLaunchConfigBool(d *schema.ResourceData, launchConfig map[string]any, attr string) *bool {
	if !rawConfigHasField(d.GetRawConfig(), "launch_configuration", attr) {
		return nil
	}
	return lo.ToPtr(launchConfig[attr].(bool))
}

// optionalLaunchConfigInt32 is optionalLaunchConfigBool for int attributes.
func optionalLaunchConfigInt32(d *schema.ResourceData, launchConfig map[string]any, attr string) *int32 {
	if !rawConfigHasField(d.GetRawConfig(), "launch_configuration", attr) {
		return nil
	}
	return lo.ToPtr(int32(launchConfig[attr].(int)))
}

func stateToSchedule(d *schema.ResourceData) (*sdk.ScheduledrebalancingV1RebalancingSchedule, error) {
	scheduleData := toSection(d, "schedule")

	result := sdk.ScheduledrebalancingV1RebalancingSchedule{
		Id:   lo.ToPtr(d.Id()),
		Name: d.Get("name").(string),
		Schedule: sdk.ScheduledrebalancingV1Schedule{
			Cron: scheduleData["cron"].(string),
		},
	}
	if triggerConditions := toSection(d, "trigger_conditions"); triggerConditions != nil {
		result.TriggerConditions = sdk.ScheduledrebalancingV1TriggerConditions{
			SavingsPercentage: readOptionalNumber[float64, float32](triggerConditions, "savings_percentage"),
			IgnoreSavings:     readOptionalValue[bool](triggerConditions, "ignore_savings"),
		}
	}

	if launchConfigurationData := toSection(d, "launch_configuration"); launchConfigurationData != nil {
		selector, err := readOptionalJson[sdk.ScheduledrebalancingV1NodeSelector](launchConfigurationData, "selector")
		if err != nil {
			return nil, fmt.Errorf("parsing selector: %w", err)
		}

		var executionConditions *sdk.CastaiAutoscalerV1beta1ExecutionConditions
		executionConditionsData := launchConfigurationData["execution_conditions"].([]any)
		if len(executionConditionsData) != 0 {
			executionConditions = &sdk.CastaiAutoscalerV1beta1ExecutionConditions{
				Enabled:                   lo.ToPtr(executionConditionsData[0].(map[string]any)["enabled"].(bool)),
				AchievedSavingsPercentage: lo.ToPtr(int32(executionConditionsData[0].(map[string]any)["achieved_savings_percentage"].(int))),
			}
		}

		aggressiveMode := readOptionalValue[bool](launchConfigurationData, "aggressive_mode")

		var aggressiveModeConfig *sdk.CastaiAutoscalerV1beta1AggressiveModeConfig
		aggressiveModeConfigSection := launchConfigurationData["aggressive_mode_config"].([]any)
		if len(aggressiveModeConfigSection) != 0 {
			aggressiveModeConfigData := aggressiveModeConfigSection[0].(map[string]any)
			aggressiveModeConfig = &sdk.CastaiAutoscalerV1beta1AggressiveModeConfig{
				IgnoreLocalPersistentVolumes:       lo.ToPtr(aggressiveModeConfigData["ignore_local_persistent_volumes"].(bool)),
				IgnoreProblemJobPods:               lo.ToPtr(aggressiveModeConfigData["ignore_problem_job_pods"].(bool)),
				IgnoreProblemRemovalDisabledPods:   lo.ToPtr(aggressiveModeConfigData["ignore_problem_removal_disabled_pods"].(bool)),
				IgnoreProblemPodsWithoutController: lo.ToPtr(aggressiveModeConfigData["ignore_problem_pods_without_controller"].(bool)),
			}
			// Optional field: stays nil when unset in the raw config.
			if rawConfigHasField(d.GetRawConfig(), "launch_configuration", "aggressive_mode_config", "ignore_problem_prevented_drain_pods") {
				aggressiveModeConfig.IgnoreProblemPreventedDrainPods = lo.ToPtr(aggressiveModeConfigData["ignore_problem_prevented_drain_pods"].(bool))
			}
		}

		var drainFailureConfig *sdk.CastaiAutoscalerV1beta1DrainFailureConfig
		drainFailureConfigSection := launchConfigurationData["drain_failure_config"].([]any)
		if len(drainFailureConfigSection) != 0 {
			drainFailureConfigData := drainFailureConfigSection[0].(map[string]any)
			drainFailureConfig = &sdk.CastaiAutoscalerV1beta1DrainFailureConfig{
				DisableUncordon: readOptionalValue[bool](drainFailureConfigData, "disable_uncordon"),
			}
			// Only send uncordon_after_seconds if it is populated.
			if secs := drainFailureConfigData["uncordon_after_seconds"].(int); secs != 0 {
				drainFailureConfig.UncordonAfterSeconds = lo.ToPtr(int32(secs))
			}
		}

		targetAlgorithm := sdk.ScheduledrebalancingV1TargetNodeSelectionAlgorithm(*readOptionalValue[string](launchConfigurationData, "target_node_selection_algorithm"))
		result.LaunchConfiguration = sdk.ScheduledrebalancingV1LaunchConfiguration{
			NodeTtlSeconds:          readOptionalNumber[int, int32](launchConfigurationData, "node_ttl_seconds"),
			NumTargetedNodes:        readOptionalNumber[int, int32](launchConfigurationData, "num_targeted_nodes"),
			TargetedNodesPercentage: optionalLaunchConfigInt32(d, launchConfigurationData, "targeted_nodes_percentage"),
			RebalancingOptions: &sdk.CastaiAutoscalerV1beta1RebalancingOptions{
				MinNodes:                    readOptionalNumber[int, int32](launchConfigurationData, "rebalancing_min_nodes"),
				KeepDrainTimeoutNodes:       optionalLaunchConfigBool(d, launchConfigurationData, "keep_drain_timeout_nodes"), //nolint:staticcheck // SA1019: deprecated but still sent for backward compatibility
				EvictGracefully:             optionalLaunchConfigBool(d, launchConfigurationData, "evict_gracefully"),
				EvictOnLiveMigrationFailure: optionalLaunchConfigBool(d, launchConfigurationData, "evict_on_live_migration_failure"),
				MaxSimultaneousDrains:       optionalLaunchConfigInt32(d, launchConfigurationData, "max_simultaneous_drains"),
				SplitNodesInBatchesOf:       optionalLaunchConfigInt32(d, launchConfigurationData, "split_nodes_in_batches_of"),
				ExecutionConditions:         executionConditions,
				AggressiveMode:              aggressiveMode, //nolint:staticcheck // SA1019: deprecated but still used for backward compatibility
				AggressiveModeConfig:        aggressiveModeConfig,
				DrainFailureConfig:          drainFailureConfig,
			},
			Selector:                     selector,
			TargetNodeSelectionAlgorithm: &targetAlgorithm,
		}
	}

	return &result, nil
}

func scheduleToState(schedule *sdk.ScheduledrebalancingV1RebalancingSchedule, d *schema.ResourceData) error {
	d.SetId(*schedule.Id)
	if err := d.Set("name", schedule.Name); err != nil {
		return err
	}
	if err := d.Set("schedule", []map[string]any{
		{
			"cron": schedule.Schedule.Cron,
		},
	}); err != nil {
		return err
	}

	launchConfig := map[string]any{
		"node_ttl_seconds":          schedule.LaunchConfiguration.NodeTtlSeconds,
		"num_targeted_nodes":        schedule.LaunchConfiguration.NumTargetedNodes,
		"targeted_nodes_percentage": schedule.LaunchConfiguration.TargetedNodesPercentage,
	}

	if schedule.LaunchConfiguration.RebalancingOptions != nil {
		launchConfig["rebalancing_min_nodes"] = schedule.LaunchConfiguration.RebalancingOptions.MinNodes
		keepDrainTimeoutNodes := schedule.LaunchConfiguration.RebalancingOptions.KeepDrainTimeoutNodes //nolint:staticcheck // SA1019: deprecated but still returned for backward compatibility
		if keepDrainTimeoutNodes == nil {
			// The API aliases the deprecated field to evictGracefully.
			keepDrainTimeoutNodes = schedule.LaunchConfiguration.RebalancingOptions.EvictGracefully
		}
		launchConfig["keep_drain_timeout_nodes"] = keepDrainTimeoutNodes
		launchConfig["evict_gracefully"] = schedule.LaunchConfiguration.RebalancingOptions.EvictGracefully
		launchConfig["evict_on_live_migration_failure"] = schedule.LaunchConfiguration.RebalancingOptions.EvictOnLiveMigrationFailure
		launchConfig["max_simultaneous_drains"] = schedule.LaunchConfiguration.RebalancingOptions.MaxSimultaneousDrains
		launchConfig["split_nodes_in_batches_of"] = schedule.LaunchConfiguration.RebalancingOptions.SplitNodesInBatchesOf
		launchConfig["aggressive_mode"] = schedule.LaunchConfiguration.RebalancingOptions.AggressiveMode //nolint:staticcheck // AggressiveMode is deprecated but still supported for backwards compatibility
		launchConfig["target_node_selection_algorithm"] = schedule.LaunchConfiguration.TargetNodeSelectionAlgorithm
		if schedule.LaunchConfiguration.RebalancingOptions.AggressiveModeConfig != nil {
			launchConfig["aggressive_mode_config"] = []map[string]any{
				{
					"ignore_local_persistent_volumes":        schedule.LaunchConfiguration.RebalancingOptions.AggressiveModeConfig.IgnoreLocalPersistentVolumes,
					"ignore_problem_job_pods":                schedule.LaunchConfiguration.RebalancingOptions.AggressiveModeConfig.IgnoreProblemJobPods,
					"ignore_problem_removal_disabled_pods":   schedule.LaunchConfiguration.RebalancingOptions.AggressiveModeConfig.IgnoreProblemRemovalDisabledPods,
					"ignore_problem_pods_without_controller": schedule.LaunchConfiguration.RebalancingOptions.AggressiveModeConfig.IgnoreProblemPodsWithoutController,
					"ignore_problem_prevented_drain_pods":    schedule.LaunchConfiguration.RebalancingOptions.AggressiveModeConfig.IgnoreProblemPreventedDrainPods,
				},
			}
		}

		if schedule.LaunchConfiguration.RebalancingOptions.DrainFailureConfig != nil {
			launchConfig["drain_failure_config"] = []map[string]any{
				{
					"disable_uncordon":       schedule.LaunchConfiguration.RebalancingOptions.DrainFailureConfig.DisableUncordon,
					"uncordon_after_seconds": schedule.LaunchConfiguration.RebalancingOptions.DrainFailureConfig.UncordonAfterSeconds,
				},
			}
		}

		executionConditions := schedule.LaunchConfiguration.RebalancingOptions.ExecutionConditions
		if executionConditions != nil {
			launchConfig["execution_conditions"] = []map[string]any{
				{
					"enabled":                     executionConditions.Enabled,
					"achieved_savings_percentage": executionConditions.AchievedSavingsPercentage,
				},
			}
		}
	}

	selector := schedule.LaunchConfiguration.Selector
	if selector != nil && selector.NodeSelectorTerms != nil && len(*selector.NodeSelectorTerms) > 0 {
		nullifySelectorEmptyLists(selector)
		selectorJSON, err := json.Marshal(selector)
		if err != nil {
			return fmt.Errorf("serializing selector: %w", err)
		}
		launchConfig["selector"] = string(selectorJSON)
	}

	if err := d.Set("launch_configuration", []map[string]any{launchConfig}); err != nil {
		return err
	}

	triggerConditions := map[string]any{
		"savings_percentage": toFloat64PtrTruncated(schedule.TriggerConditions.SavingsPercentage),
		"ignore_savings":     schedule.TriggerConditions.IgnoreSavings,
	}
	if err := d.Set("trigger_conditions", []map[string]any{triggerConditions}); err != nil {
		return err
	}

	return nil
}

// toFloat64PtrTruncated returns float truncated to 5 numbers of precision
// truncation is needed to avoid state mismatches during all the conversions of float32<->float64
func toFloat64PtrTruncated(v *float32) *float64 {
	if v == nil {
		return nil
	}
	const floatPrecisionTruncate float64 = 100000.0
	return lo.ToPtr(math.Round(float64(*v)*floatPrecisionTruncate) / floatPrecisionTruncate)
}

// nullifySelectorRequirements converts empty lists to null values; even though semantically
// both are the same for business logic, terraform complains about mismatches in state after re-reading the resource
func nullifySelectorEmptyLists(selector *sdk.ScheduledrebalancingV1NodeSelector) {
	selector.NodeSelectorTerms = toNilList(selector.NodeSelectorTerms)
	if selector.NodeSelectorTerms != nil {
		for i := range *selector.NodeSelectorTerms {
			t := &(*selector.NodeSelectorTerms)[i]
			t.MatchExpressions = toNilList(t.MatchExpressions)
			t.MatchFields = toNilList(t.MatchFields)

			nullifySelectorRequirements(t.MatchExpressions)
			nullifySelectorRequirements(t.MatchFields)
		}
	}
}

func nullifySelectorRequirements(requirements *[]sdk.ScheduledrebalancingV1NodeSelectorRequirement) {
	if requirements == nil {
		return
	}
	for i := range *requirements {
		r := &(*requirements)[i]
		r.Values = toNilList(r.Values)
	}
}

func getRebalancingScheduleByName(ctx context.Context, client sdk.ClientWithResponsesInterface, name string) (*sdk.ScheduledrebalancingV1RebalancingSchedule, error) {
	resp, err := client.ScheduledRebalancingAPIListRebalancingSchedulesWithResponse(ctx)
	if checkErr := sdk.CheckOKResponse(resp, err); checkErr != nil {
		return nil, checkErr
	}

	for _, schedule := range resp.JSON200.Schedules {
		if schedule.Name == name {
			return &schedule, nil
		}
	}

	return nil, fmt.Errorf("rebalancing schedule %q was not found", name)
}

func getRebalancingScheduleById(ctx context.Context, client sdk.ClientWithResponsesInterface, id string) (*sdk.ScheduledrebalancingV1RebalancingSchedule, error) {
	resp, err := client.ScheduledRebalancingAPIGetRebalancingScheduleWithResponse(ctx, id)
	if err != nil {
		return nil, err
	}
	if err := sdk.CheckOKResponse(resp, err); err != nil {
		return nil, err
	}

	return resp.JSON200, nil
}
