package castai

import (
	"context"
	"fmt"
	"net/http"
	"regexp"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/listvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/float64default"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64default"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-log/tflog"
	"github.com/samber/lo"
	"reflect"

	"github.com/castai/terraform-provider-castai/castai/sdk/cluster_autoscaler_v2"
)

// uuidRegex matches canonical 8-4-4-4-12 hexadecimal UUID strings.
var uuidRegex = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// wholeSecondsRegex matches durations the API stores without loss, e.g. "300s".
var wholeSecondsRegex = regexp.MustCompile(`^\d+s$`)

// Field name constants for the castai_autoscaler_policies resource. Struct
// tags cannot reference constants, so tfsdk tags are the only place the names
// appear as string literals.
const (
	FieldAutoscalerPoliciesID                                = "id"
	FieldAutoscalerPoliciesVersion                           = "version"
	FieldAutoscalerPoliciesEnabled                           = "enabled"
	FieldAutoscalerPoliciesScopedMode                        = "scoped_mode"
	FieldAutoscalerPoliciesClusterLimits                     = "cluster_limits"
	FieldAutoscalerPoliciesNodeDownscaler                    = "node_downscaler"
	FieldAutoscalerPoliciesUnschedulablePods                 = "unschedulable_pods"
	FieldAutoscalerPoliciesSoftZonalTopologySpreadingEnabled = "soft_zonal_topology_spreading_enabled"

	FieldClusterLimitsEnabled     = "enabled"
	FieldClusterLimitsCPU         = "cpu"
	FieldClusterLimitsCPUMaxCores = "max_cores"
	FieldClusterLimitsCPUMinCores = "min_cores"

	FieldNodeDownscalerEmptyNodesDelay   = "empty_nodes_delay"
	FieldNodeDownscalerEmptyNodesEnabled = "empty_nodes_enabled"

	FieldUnschedulablePodsEnabled                 = "enabled"
	FieldUnschedulablePodsPartialTemplateMatching = "partial_template_matching_enabled"
	FieldUnschedulablePodsPodPinner               = "pod_pinner"

	FieldPodPinnerEnabled = "enabled"

	FieldAutoscalerPoliciesStuckPodResizeReconciliation = "stuck_pod_resize_reconciliation"

	FieldStuckPodResizeDisallowNodeCreation = "disallow_node_creation"
	FieldStuckPodResizeMaxNodesPerCycle     = "max_nodes_per_cycle"
	FieldStuckPodResizeBackoff              = "backoff"

	FieldStuckPodResizeBackoffInitialDelay = "initial_delay"
	FieldStuckPodResizeBackoffMaxDelay     = "max_delay"
	FieldStuckPodResizeBackoffFactor       = "factor"
)

var (
	_ resource.Resource                = (*autoscalerPoliciesResource)(nil)
	_ resource.ResourceWithConfigure   = (*autoscalerPoliciesResource)(nil)
	_ resource.ResourceWithImportState = (*autoscalerPoliciesResource)(nil)
	_ resource.ResourceWithModifyPlan  = (*autoscalerPoliciesResource)(nil)
)

// autoscalerPoliciesResource implements the castai_autoscaler_policies resource
// using the terraform-plugin-framework.
//
// Each policy section is a ListNestedBlock with SizeAtMost(1), decoding to
// a slice on the typed model: nil slice means absent, a single-element slice
// means declared. Per-field Default / Required / validators replace the
// hand-written plan modifier and custom validators used in earlier versions.
// The List-of-one shape is preserved on the wire and in state, so existing
// state files load without upgraders.
type autoscalerPoliciesResource struct {
	client *ProviderConfig
}

type autoscalerPoliciesModel struct {
	ID                                types.String                        `tfsdk:"id"`
	ClusterID                         types.String                        `tfsdk:"cluster_id"`
	Enabled                           types.Bool                          `tfsdk:"enabled"`
	ScopedMode                        types.Bool                          `tfsdk:"scoped_mode"`
	SoftZonalTopologySpreadingEnabled types.Bool                          `tfsdk:"soft_zonal_topology_spreading_enabled"`
	Version                           types.String                        `tfsdk:"version"`
	ClusterLimits                     []clusterLimitsModel                `tfsdk:"cluster_limits"`
	NodeDownscaler                    []nodeDownscalerModel               `tfsdk:"node_downscaler"`
	UnschedulablePods                 []unschedulablePodsModel            `tfsdk:"unschedulable_pods"`
	StuckPodResizeReconciliation      []stuckPodResizeReconciliationModel `tfsdk:"stuck_pod_resize_reconciliation"`
}

type clusterLimitsModel struct {
	Enabled types.Bool `tfsdk:"enabled"`
	Cpu     []cpuModel `tfsdk:"cpu"`
}

type cpuModel struct {
	MaxCores types.Int64 `tfsdk:"max_cores"`
	MinCores types.Int64 `tfsdk:"min_cores"`
}

type nodeDownscalerModel struct {
	EmptyNodesEnabled types.Bool   `tfsdk:"empty_nodes_enabled"`
	EmptyNodesDelay   types.String `tfsdk:"empty_nodes_delay"`
}

type unschedulablePodsModel struct {
	Enabled                        types.Bool       `tfsdk:"enabled"`
	PartialTemplateMatchingEnabled types.Bool       `tfsdk:"partial_template_matching_enabled"`
	PodPinner                      []podPinnerModel `tfsdk:"pod_pinner"`
}

type podPinnerModel struct {
	Enabled types.Bool `tfsdk:"enabled"`
}

type stuckPodResizeReconciliationModel struct {
	DisallowNodeCreation types.Bool                   `tfsdk:"disallow_node_creation"`
	MaxNodesPerCycle     types.Int64                  `tfsdk:"max_nodes_per_cycle"`
	Backoff              []stuckPodResizeBackoffModel `tfsdk:"backoff"`
}

type stuckPodResizeBackoffModel struct {
	InitialDelay types.String  `tfsdk:"initial_delay"`
	MaxDelay     types.String  `tfsdk:"max_delay"`
	Factor       types.Float64 `tfsdk:"factor"`
}

func newAutoscalerPoliciesResource() resource.Resource {
	return &autoscalerPoliciesResource{}
}

func (r *autoscalerPoliciesResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_autoscaler_policies"
}

func (r *autoscalerPoliciesResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "CAST AI autoscaler policies V2 resource to manage cluster autoscaling policies.",
		Attributes: map[string]schema.Attribute{
			FieldAutoscalerPoliciesID: schema.StringAttribute{
				Computed:    true,
				Description: "The ID of this resource, equal to the cluster id.",
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			FieldClusterId: schema.StringAttribute{
				Required:    true,
				Description: "CAST AI cluster id.",
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
				Validators: []validator.String{
					stringvalidator.RegexMatches(uuidRegex, "cluster_id must be a valid UUID"),
				},
			},
			FieldAutoscalerPoliciesEnabled: schema.BoolAttribute{
				Optional:    true,
				Computed:    true,
				Description: "Enable/disable all policies (global master switch).",
				Default:     booldefault.StaticBool(false),
			},
			FieldAutoscalerPoliciesScopedMode: schema.BoolAttribute{
				Optional:    true,
				Computed:    true,
				Description: "Run the node autoscaler in scoped mode.",
				Default:     booldefault.StaticBool(false),
			},
			FieldAutoscalerPoliciesSoftZonalTopologySpreadingEnabled: schema.BoolAttribute{
				Optional: true,
				Computed: true,
				PlanModifiers: []planmodifier.Bool{
					// Keeps unconfigured fields at their prior state value instead
					// of unknown.
					boolplanmodifier.UseStateForUnknown(),
				},
				Description: "Enables spreading across zones for pods with soft (ScheduleAnyway) topology spread constraints.",
			},
			FieldAutoscalerPoliciesVersion: schema.StringAttribute{
				Computed:    true,
				Description: "Policy version for optimistic locking.",
			},
		},
		Blocks: map[string]schema.Block{
			FieldAutoscalerPoliciesClusterLimits: schema.ListNestedBlock{
				Description: "Defines minimum and maximum amount of CPU the cluster can have. cluster_limits { enabled = true, cpu { max_cores = 100, min_cores = 1 } }.",
				Validators:  []validator.List{listvalidator.SizeAtMost(1)},
				NestedObject: schema.NestedBlockObject{
					Attributes: map[string]schema.Attribute{
						FieldClusterLimitsEnabled: schema.BoolAttribute{
							Optional:    true,
							Computed:    true,
							Default:     booldefault.StaticBool(false),
							Description: "Enable/disable the cluster_limits policy.",
						},
					},
					Blocks: map[string]schema.Block{
						FieldClusterLimitsCPU: schema.ListNestedBlock{
							Validators: []validator.List{listvalidator.SizeAtMost(1)},
							NestedObject: schema.NestedBlockObject{
								Attributes: map[string]schema.Attribute{
									// Required by the API; an omitted value would be sent as 0.
									FieldClusterLimitsCPUMaxCores: schema.Int64Attribute{
										Required:    true,
										Description: "Maximum vCPUs allowed cluster-wide. Required when the cpu block is declared.",
										Validators:  []validator.Int64{int64validator.AtLeast(2)},
									},
									FieldClusterLimitsCPUMinCores: schema.Int64Attribute{
										Optional:    true,
										Computed:    true,
										Default:     int64default.StaticInt64(1),
										Description: "Minimum vCPUs allowed cluster-wide. Matches the server default when omitted.",
										Validators:  []validator.Int64{int64validator.AtLeast(0)},
									},
								},
							},
						},
					},
				},
			},
			FieldAutoscalerPoliciesNodeDownscaler: schema.ListNestedBlock{
				Description: "Node Downscaler defines policies for removing nodes based on the configured conditions. node_downscaler { empty_nodes_enabled = true, empty_nodes_delay = \"300s\" }.",
				Validators:  []validator.List{listvalidator.SizeAtMost(1)},
				NestedObject: schema.NestedBlockObject{
					Attributes: map[string]schema.Attribute{
						FieldNodeDownscalerEmptyNodesEnabled: schema.BoolAttribute{
							Optional:    true,
							Computed:    true,
							Default:     booldefault.StaticBool(false),
							Description: "Enable downscaling of empty nodes. The server treats absence as false; matching that here keeps plan and apply result in agreement.",
						},
						FieldNodeDownscalerEmptyNodesDelay: schema.StringAttribute{
							Optional:    true,
							Computed:    true,
							Default:     stringdefault.StaticString("300s"),
							Description: "How long a node must be empty before it becomes eligible for downscaling, as a duration in seconds (e.g. \"300s\" for 5 minutes). Matches the server default when omitted.",
							Validators: []validator.String{
								stringvalidator.RegexMatches(wholeSecondsRegex, `must be a whole number of seconds, e.g. "300s"`),
							},
						},
					},
				},
			},
			FieldAutoscalerPoliciesUnschedulablePods: schema.ListNestedBlock{
				Description: "Policy defining autoscaler's behavior when unschedulable pods were detected. unschedulable_pods { enabled = true, partial_template_matching_enabled = false, pod_pinner { enabled = true } }.",
				Validators:  []validator.List{listvalidator.SizeAtMost(1)},
				NestedObject: schema.NestedBlockObject{
					Attributes: map[string]schema.Attribute{
						FieldUnschedulablePodsEnabled: schema.BoolAttribute{
							Optional:    true,
							Computed:    true,
							Default:     booldefault.StaticBool(false),
							Description: "Enable the unschedulable pods policy.",
						},
						FieldUnschedulablePodsPartialTemplateMatching: schema.BoolAttribute{
							Optional:    true,
							Computed:    true,
							Default:     booldefault.StaticBool(false),
							Description: "Use partial template matching when deciding which custom node template to select.",
						},
					},
					Blocks: map[string]schema.Block{
						FieldUnschedulablePodsPodPinner: schema.ListNestedBlock{
							Description: "Pod Pinner component settings.",
							Validators:  []validator.List{listvalidator.SizeAtMost(1)},
							NestedObject: schema.NestedBlockObject{
								Attributes: map[string]schema.Attribute{
									FieldPodPinnerEnabled: schema.BoolAttribute{
										Optional:    true,
										Computed:    true,
										Default:     booldefault.StaticBool(false),
										Description: "Enable the Pod Pinner component.",
									},
								},
							},
						},
					},
				},
			},
			FieldAutoscalerPoliciesStuckPodResizeReconciliation: schema.ListNestedBlock{
				Description: "Stuck pod resize reconciliation execution settings. stuck_pod_resize_reconciliation { disallow_node_creation = true, max_nodes_per_cycle = 5, backoff { initial_delay = \"600s\", max_delay = \"3600s\", factor = 2 } }. Removing this block stops managing the section; the server-side value is retained.",
				Validators:  []validator.List{listvalidator.SizeAtMost(1)},
				NestedObject: schema.NestedBlockObject{
					Attributes: map[string]schema.Attribute{
						FieldStuckPodResizeDisallowNodeCreation: schema.BoolAttribute{
							Optional:    true,
							Computed:    true,
							Default:     booldefault.StaticBool(false),
							Description: "When true, SPR rebalancing plans may only move workloads onto existing nodes and must not create new ones.",
						},
						FieldStuckPodResizeMaxNodesPerCycle: schema.Int64Attribute{
							Optional:    true,
							Computed:    true,
							Default:     int64default.StaticInt64(0),
							Description: "Maximum number of stuck nodes to process in a single SPR cycle. 0 or unset = unlimited. Matches the server default when omitted.",
							Validators: []validator.Int64{
								int64validator.AtLeast(0),
								int64validator.AtMost(2147483647),
							},
						},
					},
					Blocks: map[string]schema.Block{
						FieldStuckPodResizeBackoff: schema.ListNestedBlock{
							Description: "Retry timing for unsuccessful SPR reconciliation attempts. Removing this block stops managing it; the server-side value is retained.",
							Validators:  []validator.List{listvalidator.SizeAtMost(1)},
							NestedObject: schema.NestedBlockObject{
								Attributes: map[string]schema.Attribute{
									FieldStuckPodResizeBackoffInitialDelay: schema.StringAttribute{
										Optional:    true,
										Computed:    true,
										Default:     stringdefault.StaticString("600s"),
										Description: "Delay after the first unsuccessful reconciliation attempt. Matches the server default when omitted.",
										Validators: []validator.String{
											stringvalidator.RegexMatches(wholeSecondsRegex, `must be a whole number of seconds, e.g. "600s"`),
										},
									},
									FieldStuckPodResizeBackoffMaxDelay: schema.StringAttribute{
										Optional:    true,
										Computed:    true,
										Default:     stringdefault.StaticString("3600s"),
										Description: "Upper limit for every retry delay. Matches the server default when omitted.",
										Validators: []validator.String{
											stringvalidator.RegexMatches(wholeSecondsRegex, `must be a whole number of seconds, e.g. "3600s"`),
										},
									},
									FieldStuckPodResizeBackoffFactor: schema.Float64Attribute{
										Optional:    true,
										Computed:    true,
										Default:     float64default.StaticFloat64(2),
										Description: "Growth factor between consecutive failed reconciliation attempts. Matches the server default when omitted.",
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

func (r *autoscalerPoliciesResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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

func (r *autoscalerPoliciesResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan autoscalerPoliciesModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	clusterID := plan.ClusterID.ValueString()

	policies, diags := r.upsert(ctx, clusterID, &plan)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	// Plan must mirror state for sections (core rejects mismatched block
	// counts); computed attributes come from the server response.
	state := stateFromResponse(clusterID, policies, plan)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *autoscalerPoliciesResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var prior autoscalerPoliciesModel
	resp.Diagnostics.Append(req.State.Get(ctx, &prior)...)
	if resp.Diagnostics.HasError() {
		return
	}

	// Fall back to the resource id (import passthrough) when cluster_id is not
	// yet in state; the id equals the cluster id.
	clusterID := prior.ClusterID.ValueString()
	if clusterID == "" {
		clusterID = prior.ID.ValueString()
	}
	if clusterID == "" {
		resp.Diagnostics.AddError(
			"Missing cluster id",
			"Cannot read autoscaler policies: both cluster_id and id are missing from state. "+
				"The state may be corrupted; consider re-importing the resource.",
		)
		return
	}

	policies, found, diags := r.readPolicies(ctx, clusterID)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	if !found {
		tflog.Info(ctx, "Autoscaler policies not found, removing from state", map[string]interface{}{"cluster_id": clusterID})
		resp.State.RemoveResource(ctx)
		return
	}

	// Filter the always-materialized response against the prior state's
	// declared shape so server-defaulted values don't leak into state and
	// server drift on managed fields stays visible.
	state := refreshedState(clusterID, policies, prior)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *autoscalerPoliciesResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan autoscalerPoliciesModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	var state autoscalerPoliciesModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	// The version changes on every write, so it stays unknown in the plan.
	// Carry the version observed in the prior state into the update request
	// for optimistic locking.
	if plan.Version.IsNull() || plan.Version.ValueString() == "" {
		plan.Version = state.Version
	}

	var config autoscalerPoliciesModel
	if !req.Config.Raw.IsNull() {
		resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
		if resp.Diagnostics.HasError() {
			return
		}

		// Config drives tri-state omission: a config-omitted attribute stays out
		// of the payload even when UseStateForUnknown carries prior state.
		if config.SoftZonalTopologySpreadingEnabled.IsNull() {
			plan.SoftZonalTopologySpreadingEnabled = types.BoolNull()
		}
	}

	clusterID := plan.ClusterID.ValueString()

	policies, diags := r.upsert(ctx, clusterID, &plan)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	newState := stateFromResponse(clusterID, policies, plan)
	resp.Diagnostics.Append(resp.State.Set(ctx, &newState)...)
}

func (r *autoscalerPoliciesResource) Delete(ctx context.Context, _ resource.DeleteRequest, resp *resource.DeleteResponse) {
	tflog.Info(ctx, "Autoscaler policies V2 resource deletion is a no-op. Removing from state.")
	resp.State.RemoveResource(ctx)
}

func (r *autoscalerPoliciesResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root(FieldAutoscalerPoliciesID), req, resp)
}

// ModifyPlan settles the version when nothing else changes: the framework
// marks computed attributes with null configuration as unknown whenever it
// detects any change between the proposed and prior state — including the
// transient inner-field changes the section plan modifiers settle
// afterwards. Without settling it back, a converged configuration would
// plan a change on every run, even though the server does not bump the
// version for identical content.
func (r *autoscalerPoliciesResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.Plan.Raw.IsNull() || req.State.Raw.IsNull() {
		return
	}

	var plan, state autoscalerPoliciesModel
	if diags := req.Plan.Get(ctx, &plan); diags.HasError() {
		return
	}
	if diags := req.State.Get(ctx, &state); diags.HasError() {
		return
	}

	if plan.Version.IsUnknown() &&
		plan.ID.Equal(state.ID) &&
		plan.ClusterID.Equal(state.ClusterID) &&
		plan.Enabled.Equal(state.Enabled) &&
		plan.ScopedMode.Equal(state.ScopedMode) &&
		plan.SoftZonalTopologySpreadingEnabled.Equal(state.SoftZonalTopologySpreadingEnabled) &&
		equalNestedSections(plan.ClusterLimits, state.ClusterLimits) &&
		equalNestedSections(plan.NodeDownscaler, state.NodeDownscaler) &&
		equalNestedSections(plan.UnschedulablePods, state.UnschedulablePods) &&
		equalNestedSections(plan.StuckPodResizeReconciliation, state.StuckPodResizeReconciliation) {
		plan.Version = state.Version
		resp.Diagnostics.Append(resp.Plan.Set(ctx, plan)...)
	}
}

// equalNestedSections returns true when both slice-shaped sections are equal
// in length and content. Used in ModifyPlan to compare typed nested structs
// without dereferencing nil pointers (the typed model uses slices since the
// schema uses ListNestedBlock). The inner fields are framework types
// (types.Bool, types.Int64, etc.) and slices of nested structs, all of which
// reflect.DeepEqual handles correctly.
func equalNestedSections[T any](a, b []T) bool {
	return reflect.DeepEqual(a, b)
}

// upsert pushes the plan to the API and returns the stored policies from
// the update response. The version for optimistic locking comes from the
// plan on updates and is fetched first on create, where the server rejects
// a duplicate insert without it.
func (r *autoscalerPoliciesResource) upsert(ctx context.Context, clusterID string, plan *autoscalerPoliciesModel) (*cluster_autoscaler_v2.PoliciesV2, diag.Diagnostics) {
	var diags diag.Diagnostics

	policies := policiesFromModel(plan)

	if policies.Version == nil {
		current, found, readDiags := r.readPolicies(ctx, clusterID)
		diags.Append(readDiags...)
		if diags.HasError() {
			return nil, diags
		}
		if found && current.Version != nil {
			policies.Version = current.Version
		}
	}

	client := r.client.clusterAutoscalerV2Client
	apiResp, err := client.PoliciesV2APIUpdateClusterPoliciesWithResponse(ctx, clusterID, *policies)
	if err != nil {
		diags.AddError("Failed to update autoscaler policies", err.Error())
		return nil, diags
	}
	if apiResp.StatusCode() != http.StatusOK {
		diags.AddError(
			"Failed to update autoscaler policies",
			fmt.Sprintf("unexpected status code: %d, body: %s", apiResp.StatusCode(), string(apiResp.Body)),
		)
		return nil, diags
	}
	if apiResp.JSON200 == nil {
		diags.AddError(
			"Failed to update autoscaler policies",
			fmt.Sprintf("received empty policies response after update for cluster %s", clusterID),
		)
		return nil, diags
	}

	// A backend that omits or clamps the field would otherwise fail with an
	// opaque inconsistent-apply-result error; confirm with a read first.
	if policies.SoftZonalTopologySpreadingEnabled != nil {
		sent := *policies.SoftZonalTopologySpreadingEnabled
		echoed := apiResp.JSON200.SoftZonalTopologySpreadingEnabled
		if echoed == nil || *echoed != sent {
			stored, found, readDiags := r.readPolicies(ctx, clusterID)
			diags.Append(readDiags...)
			if diags.HasError() {
				return nil, diags
			}
			if !found || stored.SoftZonalTopologySpreadingEnabled == nil || *stored.SoftZonalTopologySpreadingEnabled != sent {
				diags.AddError(
					"Failed to update autoscaler policies",
					"the API did not persist soft_zonal_topology_spreading_enabled (the update response and the read-back both omit or disagree on it); the cluster API may predate the field",
				)
				return nil, diags
			}
			// Adopt only the guarded field; the PATCH response stays authoritative.
			apiResp.JSON200.SoftZonalTopologySpreadingEnabled = stored.SoftZonalTopologySpreadingEnabled
		}
	}

	if policies.StuckPodResizeReconciliation != nil {
		if mismatch := stuckPodResizeReconciliationMismatch(policies.StuckPodResizeReconciliation, apiResp.JSON200.StuckPodResizeReconciliation); mismatch != "" {
			stored, found, readDiags := r.readPolicies(ctx, clusterID)
			diags.Append(readDiags...)
			if diags.HasError() {
				return nil, diags
			}
			if !found || stuckPodResizeReconciliationMismatch(policies.StuckPodResizeReconciliation, stored.StuckPodResizeReconciliation) != "" {
				diags.AddError(
					"Failed to update autoscaler policies",
					fmt.Sprintf("the API did not persist %s (the update response and the read-back both omit or disagree on it); the cluster API may predate the field or have it disabled behind a feature flag", mismatch),
				)
				return nil, diags
			}
			apiResp.JSON200.StuckPodResizeReconciliation = stored.StuckPodResizeReconciliation
		}
	}

	// The update response carries the stored policies, including the new
	// version; the guards above may substitute the read-back field values.
	return apiResp.JSON200, diags
}

// readPolicies fetches the cluster policies. The second return value reports
// whether the policies were found (false on 404).
func (r *autoscalerPoliciesResource) readPolicies(ctx context.Context, clusterID string) (*cluster_autoscaler_v2.PoliciesV2, bool, diag.Diagnostics) {
	var diags diag.Diagnostics

	client := r.client.clusterAutoscalerV2Client
	apiResp, err := client.PoliciesV2APIGetClusterPoliciesWithResponse(ctx, clusterID)
	if err != nil {
		diags.AddError("Failed to read autoscaler policies", err.Error())
		return nil, false, diags
	}
	if apiResp.StatusCode() == http.StatusNotFound {
		return nil, false, diags
	}
	if apiResp.StatusCode() != http.StatusOK {
		diags.AddError(
			"Failed to read autoscaler policies",
			fmt.Sprintf("unexpected status code: %d, body: %s", apiResp.StatusCode(), string(apiResp.Body)),
		)
		return nil, false, diags
	}
	if apiResp.JSON200 == nil {
		diags.AddError(
			"Failed to read autoscaler policies",
			fmt.Sprintf("received empty policies response for cluster %s", clusterID),
		)
		return nil, false, diags
	}

	return apiResp.JSON200, true, diags
}

func stuckPodResizeReconciliationMismatch(sent, echoed *cluster_autoscaler_v2.StuckPodResizeReconciliationPolicy) string {
	if sent == nil {
		return ""
	}
	if echoed == nil {
		return FieldAutoscalerPoliciesStuckPodResizeReconciliation
	}
	if sent.DisallowNodeCreation != nil {
		if echoed.DisallowNodeCreation == nil || *echoed.DisallowNodeCreation != *sent.DisallowNodeCreation {
			return FieldStuckPodResizeDisallowNodeCreation
		}
	}
	if sent.MaxNodesPerCycle != nil {
		echoedMax := int32(0)
		if echoed.MaxNodesPerCycle != nil {
			echoedMax = *echoed.MaxNodesPerCycle
		}
		if echoedMax != *sent.MaxNodesPerCycle {
			return FieldStuckPodResizeMaxNodesPerCycle
		}
	}
	if sent.Backoff != nil {
		if echoed.Backoff == nil {
			return FieldStuckPodResizeBackoff
		}
		if sent.Backoff.InitialDelay != nil {
			if echoed.Backoff.InitialDelay == nil || *echoed.Backoff.InitialDelay != *sent.Backoff.InitialDelay {
				return FieldStuckPodResizeBackoff + "." + FieldStuckPodResizeBackoffInitialDelay
			}
		}
		if sent.Backoff.MaxDelay != nil {
			if echoed.Backoff.MaxDelay == nil || *echoed.Backoff.MaxDelay != *sent.Backoff.MaxDelay {
				return FieldStuckPodResizeBackoff + "." + FieldStuckPodResizeBackoffMaxDelay
			}
		}
		if sent.Backoff.Factor != nil {
			if echoed.Backoff.Factor == nil || *echoed.Backoff.Factor != *sent.Backoff.Factor {
				return FieldStuckPodResizeBackoff + "." + FieldStuckPodResizeBackoffFactor
			}
		}
	}
	return ""
}

// policiesFromModel converts the Terraform plan model to the SDK policies payload.
// Empty / nil section slices produce nil SDK pointers; defaulted inner fields
// stay populated because the framework fills them at plan time.
func policiesFromModel(m *autoscalerPoliciesModel) *cluster_autoscaler_v2.PoliciesV2 {
	policies := &cluster_autoscaler_v2.PoliciesV2{}

	if !m.Enabled.IsNull() {
		policies.Enabled = lo.ToPtr(m.Enabled.ValueBool())
	}

	if !m.ScopedMode.IsNull() {
		policies.ScopedMode = lo.ToPtr(m.ScopedMode.ValueBool())
	}

	// Sticky server-side field: the create-time unknown plan value must not
	// serialize as false.
	if !m.SoftZonalTopologySpreadingEnabled.IsNull() && !m.SoftZonalTopologySpreadingEnabled.IsUnknown() {
		policies.SoftZonalTopologySpreadingEnabled = lo.ToPtr(m.SoftZonalTopologySpreadingEnabled.ValueBool())
	}

	policies.ClusterLimits = clusterLimitsFromModel(m.ClusterLimits)
	policies.NodeDownscaler = nodeDownscalerFromModel(m.NodeDownscaler)
	policies.UnschedulablePods = unschedulablePodsFromModel(m.UnschedulablePods)
	policies.StuckPodResizeReconciliation = stuckPodResizeReconciliationFromModel(m.StuckPodResizeReconciliation)

	// Include version from plan for optimistic locking on updates.
	if !m.Version.IsNull() && m.Version.ValueString() != "" {
		policies.Version = lo.ToPtr(m.Version.ValueString())
	}

	return policies
}

func clusterLimitsFromModel(s []clusterLimitsModel) *cluster_autoscaler_v2.ClusterLimitsPolicy {
	if len(s) == 0 {
		return nil
	}
	m := s[0]
	out := &cluster_autoscaler_v2.ClusterLimitsPolicy{}

	if !m.Enabled.IsNull() {
		out.Enabled = lo.ToPtr(m.Enabled.ValueBool())
	}
	out.Cpu = cpuFromModel(m.Cpu)

	return out
}

func cpuFromModel(s []cpuModel) *cluster_autoscaler_v2.ClusterLimitsCpu {
	if len(s) == 0 {
		return nil
	}
	m := s[0]
	cpu := &cluster_autoscaler_v2.ClusterLimitsCpu{}

	if !m.MaxCores.IsNull() {
		cpu.MaxCores = int32(m.MaxCores.ValueInt64())
	}
	if !m.MinCores.IsNull() {
		cpu.MinCores = lo.ToPtr(int32(m.MinCores.ValueInt64()))
	}

	return cpu
}

func nodeDownscalerFromModel(s []nodeDownscalerModel) *cluster_autoscaler_v2.NodeDownscalerPolicy {
	if len(s) == 0 {
		return nil
	}
	m := s[0]
	out := &cluster_autoscaler_v2.NodeDownscalerPolicy{}

	if !m.EmptyNodesEnabled.IsNull() {
		out.EmptyNodesEnabled = lo.ToPtr(m.EmptyNodesEnabled.ValueBool())
	}
	if !m.EmptyNodesDelay.IsNull() && m.EmptyNodesDelay.ValueString() != "" {
		out.EmptyNodesDelay = lo.ToPtr(m.EmptyNodesDelay.ValueString())
	}

	return out
}

func unschedulablePodsFromModel(s []unschedulablePodsModel) *cluster_autoscaler_v2.UnschedulablePodsPolicy {
	if len(s) == 0 {
		return nil
	}
	m := s[0]
	out := &cluster_autoscaler_v2.UnschedulablePodsPolicy{}

	if !m.Enabled.IsNull() {
		out.Enabled = lo.ToPtr(m.Enabled.ValueBool())
	}
	if !m.PartialTemplateMatchingEnabled.IsNull() {
		out.PartialTemplateMatchingEnabled = lo.ToPtr(m.PartialTemplateMatchingEnabled.ValueBool())
	}
	out.PodPinner = podPinnerFromModel(m.PodPinner)

	return out
}

func podPinnerFromModel(s []podPinnerModel) *cluster_autoscaler_v2.PodPinner {
	if len(s) == 0 {
		return nil
	}
	m := s[0]
	out := &cluster_autoscaler_v2.PodPinner{}

	if !m.Enabled.IsNull() {
		out.Enabled = lo.ToPtr(m.Enabled.ValueBool())
	}

	return out
}

func stuckPodResizeReconciliationFromModel(s []stuckPodResizeReconciliationModel) *cluster_autoscaler_v2.StuckPodResizeReconciliationPolicy {
	if len(s) == 0 {
		return nil
	}
	m := s[0]
	out := &cluster_autoscaler_v2.StuckPodResizeReconciliationPolicy{}

	if !m.DisallowNodeCreation.IsNull() {
		out.DisallowNodeCreation = lo.ToPtr(m.DisallowNodeCreation.ValueBool())
	}
	if !m.MaxNodesPerCycle.IsNull() {
		out.MaxNodesPerCycle = lo.ToPtr(int32(m.MaxNodesPerCycle.ValueInt64()))
	}
	out.Backoff = stuckPodResizeBackoffFromModel(m.Backoff)

	return out
}

func stuckPodResizeBackoffFromModel(s []stuckPodResizeBackoffModel) *cluster_autoscaler_v2.StuckPodResizeBackoffPolicy {
	if len(s) == 0 {
		return nil
	}
	m := s[0]
	out := &cluster_autoscaler_v2.StuckPodResizeBackoffPolicy{}

	if !m.InitialDelay.IsNull() && m.InitialDelay.ValueString() != "" {
		out.InitialDelay = lo.ToPtr(m.InitialDelay.ValueString())
	}
	if !m.MaxDelay.IsNull() && m.MaxDelay.ValueString() != "" {
		out.MaxDelay = lo.ToPtr(m.MaxDelay.ValueString())
	}
	if !m.Factor.IsNull() {
		out.Factor = lo.ToPtr(m.Factor.ValueFloat64())
	}

	return out
}

// policiesToModel converts the SDK policies response to the Terraform state
// model used by tests that don't exercise the plan-aware helpers below.
// Production code paths use stateFromResponse (post-apply) and refreshedState
// (post-Read) instead.
func (r *autoscalerPoliciesResource) policiesToModel(clusterID string, policies *cluster_autoscaler_v2.PoliciesV2) autoscalerPoliciesModel {
	return stateFromResponse(clusterID, policies, autoscalerPoliciesModel{
		ID:        types.StringValue(clusterID),
		ClusterID: types.StringValue(clusterID),
	})
}

// stateFromResponse produces post-apply state. Computed attributes come from
// the server response; sections are taken verbatim from the plan because
// Terraform core enforces plan block count == apply result block count.
// Sections the plan omitted stay absent in state, so the server's
// always-materialized response does not leak unmanaged values into state.
func stateFromResponse(clusterID string, policies *cluster_autoscaler_v2.PoliciesV2, plan autoscalerPoliciesModel) autoscalerPoliciesModel {
	return autoscalerPoliciesModel{
		ID:                                types.StringValue(clusterID),
		ClusterID:                         types.StringValue(clusterID),
		Enabled:                           boolPtrToValue(policies.Enabled),
		ScopedMode:                        boolPtrToValue(policies.ScopedMode),
		SoftZonalTopologySpreadingEnabled: boolPtrToValue(policies.SoftZonalTopologySpreadingEnabled),
		Version:                           stringPtrToValue(policies.Version),
		ClusterLimits:                     plan.ClusterLimits,
		NodeDownscaler:                    plan.NodeDownscaler,
		UnschedulablePods:                 plan.UnschedulablePods,
		StuckPodResizeReconciliation:      plan.StuckPodResizeReconciliation,
	}
}

// refreshedState produces post-Read state. The server always returns fully
// materialized policies; this helper filters the response against the prior
// state's declared shape so server-defaulted values don't pollute state for
// sections and nested blocks the user is not managing.
//
// Rules:
//   - Computed attributes (id, cluster_id, enabled, scoped_mode,
//     soft_zonal_topology_spreading_enabled, version) come from the response.
//   - A section the prior state declared adopts the response's values for
//     fields the user is managing — server-side drift stays visible on
//     refresh.
//   - A section the prior state did not declare is dropped from state even
//     if the server materialized it.
//   - A declared section missing from a sparse response is carried over
//     verbatim from prior state.
//   - The same rules recurse into nested blocks (cluster_limits.cpu,
//     unschedulable_pods.pod_pinner).
//   - When prior state has no cluster_id (the post-import shape, with only
//     id set), there is no declared shape to filter against — adopt the
//     full response so the user can run the documented import-then-plan
//     flow.
func refreshedState(clusterID string, policies *cluster_autoscaler_v2.PoliciesV2, prior autoscalerPoliciesModel) autoscalerPoliciesModel {
	out := autoscalerPoliciesModel{
		ID:                                types.StringValue(clusterID),
		ClusterID:                         types.StringValue(clusterID),
		Enabled:                           boolPtrToValue(policies.Enabled),
		ScopedMode:                        boolPtrToValue(policies.ScopedMode),
		SoftZonalTopologySpreadingEnabled: boolPtrToValue(policies.SoftZonalTopologySpreadingEnabled),
		Version:                           stringPtrToValue(policies.Version),
	}

	if isImportOnlyState(prior) {
		out.ClusterLimits = clusterLimitsFromResponse(policies.ClusterLimits)
		out.NodeDownscaler = nodeDownscalerFromResponse(policies.NodeDownscaler)
		out.UnschedulablePods = unschedulablePodsFromResponse(policies.UnschedulablePods)
		out.StuckPodResizeReconciliation = stuckPodResizeReconciliationFromResponse(policies.StuckPodResizeReconciliation)
		return out
	}

	if len(prior.ClusterLimits) > 0 {
		out.ClusterLimits = clusterLimitsRefreshed(policies.ClusterLimits, prior.ClusterLimits[0])
	}
	if len(prior.NodeDownscaler) > 0 {
		out.NodeDownscaler = nodeDownscalerRefreshed(policies.NodeDownscaler, prior.NodeDownscaler[0])
	}
	if len(prior.UnschedulablePods) > 0 {
		out.UnschedulablePods = unschedulablePodsRefreshed(policies.UnschedulablePods, prior.UnschedulablePods[0])
	}
	if len(prior.StuckPodResizeReconciliation) > 0 {
		out.StuckPodResizeReconciliation = stuckPodResizeReconciliationRefreshed(policies.StuckPodResizeReconciliation, prior.StuckPodResizeReconciliation[0])
	}
	return out
}

// isImportOnlyState reports whether prior state came from ImportStatePassthroughID:
// id is set (to the cluster id) but cluster_id is empty, and the user has
// not yet committed a configuration. The refresh path adopts the full
// response so the subsequent plan can show the user a stable diff against
// their config.
func isImportOnlyState(prior autoscalerPoliciesModel) bool {
	if !prior.ID.IsNull() && prior.ID.ValueString() != "" &&
		(prior.ClusterID.IsNull() || prior.ClusterID.ValueString() == "") {
		return true
	}
	return false
}

// clusterLimitsFromResponse / nodeDownscalerFromResponse / unschedulablePodsFromResponse
// flatten the API response without filtering — used only by the import path
// and by tests that exercise the response shape directly.
func clusterLimitsFromResponse(in *cluster_autoscaler_v2.ClusterLimitsPolicy) []clusterLimitsModel {
	if in == nil || (in.Enabled == nil && in.Cpu == nil) {
		return nil
	}
	return []clusterLimitsModel{{
		Enabled: boolPtrToAttr(in.Enabled),
		Cpu:     cpuFromResponse(in.Cpu),
	}}
}

func cpuFromResponse(in *cluster_autoscaler_v2.ClusterLimitsCpu) []cpuModel {
	if in == nil {
		return nil
	}
	return []cpuModel{{
		MaxCores: types.Int64Value(int64(in.MaxCores)),
		MinCores: int32PtrToInt64Value(in.MinCores),
	}}
}

func nodeDownscalerFromResponse(in *cluster_autoscaler_v2.NodeDownscalerPolicy) []nodeDownscalerModel {
	if in == nil || (in.EmptyNodesDelay == nil && in.EmptyNodesEnabled == nil) {
		return nil
	}
	return []nodeDownscalerModel{{
		EmptyNodesEnabled: boolPtrToAttr(in.EmptyNodesEnabled),
		EmptyNodesDelay:   stringPtrToAttr(in.EmptyNodesDelay),
	}}
}

func unschedulablePodsFromResponse(in *cluster_autoscaler_v2.UnschedulablePodsPolicy) []unschedulablePodsModel {
	if in == nil || (in.Enabled == nil && in.PartialTemplateMatchingEnabled == nil && in.PodPinner == nil) {
		return nil
	}
	return []unschedulablePodsModel{{
		Enabled:                        boolPtrToAttr(in.Enabled),
		PartialTemplateMatchingEnabled: boolPtrToAttr(in.PartialTemplateMatchingEnabled),
		PodPinner:                      podPinnerFromResponse(in.PodPinner),
	}}
}

func podPinnerFromResponse(in *cluster_autoscaler_v2.PodPinner) []podPinnerModel {
	if in == nil {
		return nil
	}
	return []podPinnerModel{{
		Enabled: boolPtrToAttr(in.Enabled),
	}}
}

func stuckPodResizeReconciliationFromResponse(in *cluster_autoscaler_v2.StuckPodResizeReconciliationPolicy) []stuckPodResizeReconciliationModel {
	if in == nil {
		return nil
	}
	return []stuckPodResizeReconciliationModel{{
		DisallowNodeCreation: boolPtrToDefaultAttr(in.DisallowNodeCreation, false),
		MaxNodesPerCycle:     int32PtrToDefaultAttr(in.MaxNodesPerCycle, 0),
		Backoff:              stuckPodResizeBackoffFromResponse(in.Backoff),
	}}
}

func stuckPodResizeBackoffFromResponse(in *cluster_autoscaler_v2.StuckPodResizeBackoffPolicy) []stuckPodResizeBackoffModel {
	if in == nil {
		return nil
	}
	return []stuckPodResizeBackoffModel{{
		InitialDelay: stringPtrToDefaultAttr(in.InitialDelay, "600s"),
		MaxDelay:     stringPtrToDefaultAttr(in.MaxDelay, "3600s"),
		Factor:       float64PtrToDefaultAttr(in.Factor, 2),
	}}
}

// clusterLimitsRefreshed / nodeDownscalerRefreshed / unschedulablePodsRefreshed
// filter the always-materialized response against the prior state's
// declared shape.
func clusterLimitsRefreshed(in *cluster_autoscaler_v2.ClusterLimitsPolicy, prior clusterLimitsModel) []clusterLimitsModel {
	if in == nil {
		return []clusterLimitsModel{prior}
	}
	out := clusterLimitsModel{Enabled: boolPtrToAttr(in.Enabled)}
	if len(prior.Cpu) > 0 {
		out.Cpu = cpuRefreshed(in.Cpu, prior.Cpu[0])
	}
	return []clusterLimitsModel{out}
}

func cpuRefreshed(in *cluster_autoscaler_v2.ClusterLimitsCpu, prior cpuModel) []cpuModel {
	if in == nil {
		return []cpuModel{prior}
	}
	return []cpuModel{{
		MaxCores: types.Int64Value(int64(in.MaxCores)),
		MinCores: int32PtrToInt64Value(in.MinCores),
	}}
}

func nodeDownscalerRefreshed(in *cluster_autoscaler_v2.NodeDownscalerPolicy, prior nodeDownscalerModel) []nodeDownscalerModel {
	if in == nil {
		return []nodeDownscalerModel{prior}
	}
	return []nodeDownscalerModel{{
		EmptyNodesEnabled: boolPtrToAttr(in.EmptyNodesEnabled),
		EmptyNodesDelay:   stringPtrToAttr(in.EmptyNodesDelay),
	}}
}

func unschedulablePodsRefreshed(in *cluster_autoscaler_v2.UnschedulablePodsPolicy, prior unschedulablePodsModel) []unschedulablePodsModel {
	if in == nil {
		return []unschedulablePodsModel{prior}
	}
	out := unschedulablePodsModel{
		Enabled:                        boolPtrToAttr(in.Enabled),
		PartialTemplateMatchingEnabled: boolPtrToAttr(in.PartialTemplateMatchingEnabled),
	}
	if len(prior.PodPinner) > 0 {
		out.PodPinner = podPinnerRefreshed(in.PodPinner, prior.PodPinner[0])
	}
	return []unschedulablePodsModel{out}
}

func podPinnerRefreshed(in *cluster_autoscaler_v2.PodPinner, prior podPinnerModel) []podPinnerModel {
	if in == nil {
		return []podPinnerModel{prior}
	}
	return []podPinnerModel{{
		Enabled: boolPtrToAttr(in.Enabled),
	}}
}

func stuckPodResizeReconciliationRefreshed(in *cluster_autoscaler_v2.StuckPodResizeReconciliationPolicy, prior stuckPodResizeReconciliationModel) []stuckPodResizeReconciliationModel {
	if in == nil {
		return []stuckPodResizeReconciliationModel{prior}
	}
	out := stuckPodResizeReconciliationModel{
		DisallowNodeCreation: boolPtrToDefaultAttr(in.DisallowNodeCreation, false),
		MaxNodesPerCycle:     int32PtrToDefaultAttr(in.MaxNodesPerCycle, 0),
	}
	if len(prior.Backoff) > 0 {
		out.Backoff = stuckPodResizeBackoffRefreshed(in.Backoff, prior.Backoff[0])
	}
	return []stuckPodResizeReconciliationModel{out}
}

func stuckPodResizeBackoffRefreshed(in *cluster_autoscaler_v2.StuckPodResizeBackoffPolicy, prior stuckPodResizeBackoffModel) []stuckPodResizeBackoffModel {
	if in == nil {
		return []stuckPodResizeBackoffModel{prior}
	}
	return []stuckPodResizeBackoffModel{{
		InitialDelay: stringPtrToDefaultAttr(in.InitialDelay, "600s"),
		MaxDelay:     stringPtrToDefaultAttr(in.MaxDelay, "3600s"),
		Factor:       float64PtrToDefaultAttr(in.Factor, 2),
	}}
}

func boolPtrToAttr(b *bool) types.Bool {
	if b == nil {
		return types.BoolNull()
	}
	return types.BoolValue(*b)
}

func boolPtrToValue(b *bool) types.Bool {
	if b == nil {
		return types.BoolValue(false)
	}
	return types.BoolValue(*b)
}

func stringPtrToAttr(s *string) types.String {
	if s == nil {
		return types.StringNull()
	}
	return types.StringValue(*s)
}

func stringPtrToValue(s *string) types.String {
	if s == nil {
		return types.StringValue("")
	}
	return types.StringValue(*s)
}

func int32PtrToInt64Value(v *int32) types.Int64 {
	if v == nil {
		return types.Int64Null()
	}
	return types.Int64Value(int64(*v))
}

func boolPtrToDefaultAttr(b *bool, def bool) types.Bool {
	if b == nil {
		return types.BoolValue(def)
	}
	return types.BoolValue(*b)
}

func int32PtrToDefaultAttr(v *int32, def int32) types.Int64 {
	if v == nil {
		return types.Int64Value(int64(def))
	}
	return types.Int64Value(int64(*v))
}

func stringPtrToDefaultAttr(s *string, def string) types.String {
	if s == nil {
		return types.StringValue(def)
	}
	return types.StringValue(*s)
}

func float64PtrToDefaultAttr(f *float64, def float64) types.Float64 {
	if f == nil {
		return types.Float64Value(def)
	}
	return types.Float64Value(*f)
}
