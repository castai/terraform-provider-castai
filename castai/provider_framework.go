package castai

import (
	"context"
	"fmt"
	"os"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	tfprovider "github.com/hashicorp/terraform-plugin-framework/provider"
	"github.com/hashicorp/terraform-plugin-framework/provider/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/castai/terraform-provider-castai/castai/sdk"
	"github.com/castai/terraform-provider-castai/castai/sdk/ai_optimizer"
	"github.com/castai/terraform-provider-castai/castai/sdk/cluster_autoscaler"
	"github.com/castai/terraform-provider-castai/castai/sdk/cluster_autoscaler_v2"
	"github.com/castai/terraform-provider-castai/castai/sdk/notifications"
	omnisdk "github.com/castai/terraform-provider-castai/castai/sdk/omni"
	"github.com/castai/terraform-provider-castai/castai/sdk/organization_management"
	"github.com/castai/terraform-provider-castai/castai/sdk/pricing"
)

var _ tfprovider.Provider = (*frameworkProvider)(nil)

type frameworkProvider struct {
	version string
}

type frameworkProviderModel struct {
	APIUrl         types.String `tfsdk:"api_url"`
	APIToken       types.String `tfsdk:"api_token"`
	OrganizationID types.String `tfsdk:"organization_id"`
}

func NewFrameworkProvider(version string) tfprovider.Provider {
	return &frameworkProvider{
		version: version,
	}
}

func (p *frameworkProvider) Metadata(_ context.Context, _ tfprovider.MetadataRequest, resp *tfprovider.MetadataResponse) {
	resp.TypeName = "castai"
}

func (p *frameworkProvider) Schema(_ context.Context, _ tfprovider.SchemaRequest, resp *tfprovider.SchemaResponse) {
	resp.Schema = schema.Schema{
		Attributes: map[string]schema.Attribute{
			"api_url": schema.StringAttribute{
				Optional:    true,
				Description: "CAST.AI API url.",
			},
			"api_token": schema.StringAttribute{
				Optional:    true,
				Sensitive:   true,
				Description: "The token used to connect to CAST AI API.",
			},
			"organization_id": schema.StringAttribute{
				Optional:    true,
				Description: "CAST AI organization ID. Required when the API token has access to multiple organizations.",
			},
		},
	}
}

func (p *frameworkProvider) Configure(ctx context.Context, req tfprovider.ConfigureRequest, resp *tfprovider.ConfigureResponse) {
	var config frameworkProviderModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}

	apiURL := config.APIUrl.ValueString()
	if apiURL == "" {
		apiURL = os.Getenv("CASTAI_API_URL")
		if apiURL == "" {
			apiURL = "https://api.cast.ai"
		}
	}

	apiToken := config.APIToken.ValueString()
	if apiToken == "" {
		apiToken = os.Getenv("CASTAI_API_TOKEN")
	}

	if apiToken == "" {
		resp.Diagnostics.AddError(
			"Missing API Token Configuration",
			"The provider cannot create the CAST AI API client as there is a missing or empty value for the API token. "+
				"Set the api_token value in the configuration or use the CASTAI_API_TOKEN environment variable. "+
				"If either is already set, ensure the value is not empty.",
		)
		return
	}

	agent := fmt.Sprintf("castai-terraform-provider/%v", p.version)
	if addUA := os.Getenv("CASTAI_ADDITIONAL_USER_AGENT"); addUA != "" {
		agent = fmt.Sprintf("%s %s", agent, addUA)
	}

	client, err := sdk.CreateClient(apiURL, apiToken, agent)
	if err != nil {
		resp.Diagnostics.AddError("Failed to create API client", err.Error())
		return
	}

	clusterAutoscalerClient, err := cluster_autoscaler.CreateClient(apiURL, apiToken, agent)
	if err != nil {
		resp.Diagnostics.AddError("Failed to create cluster autoscaler client", err.Error())
		return
	}

	clusterAutoscalerV2Client, err := cluster_autoscaler_v2.CreateClient(apiURL, apiToken, agent)
	if err != nil {
		resp.Diagnostics.AddError("Failed to create cluster autoscaler V2 client", err.Error())
		return
	}

	organizationManagementClient, err := organization_management.CreateClient(apiURL, apiToken, agent)
	if err != nil {
		resp.Diagnostics.AddError("Failed to create organization management client", err.Error())
		return
	}

	omniClient, err := omnisdk.CreateClient(apiURL, apiToken, agent)
	if err != nil {
		resp.Diagnostics.AddError("Failed to create omni client", err.Error())
		return
	}

	aiOptimizerClient, err := ai_optimizer.CreateClient(apiURL, apiToken, agent)
	if err != nil {
		resp.Diagnostics.AddError("Failed to create ai optimizer client", err.Error())
		return
	}

	pricingClient, err := pricing.CreateClient(apiURL, apiToken, agent)
	if err != nil {
		resp.Diagnostics.AddError("Failed to create pricing client", err.Error())
		return
	}

	notificationsClient, err := notifications.CreateClient(apiURL, apiToken, agent)
	if err != nil {
		resp.Diagnostics.AddError("Failed to create notifications client", err.Error())
		return
	}

	organizationID := config.OrganizationID.ValueString()
	if organizationID == "" {
		organizationID = os.Getenv("CASTAI_ORGANIZATION_ID")
	}

	providerConfig := &ProviderConfig{
		api:                          client,
		clusterAutoscalerClient:      clusterAutoscalerClient,
		clusterAutoscalerV2Client:    clusterAutoscalerV2Client,
		organizationManagementClient: organizationManagementClient,
		omniAPI:                      omniClient,
		aiOptimizerClient:            aiOptimizerClient,
		pricingClient:                pricingClient,
		notificationsClient:          notificationsClient,
		organizationID:               organizationID,
	}

	resp.DataSourceData = providerConfig
	resp.ResourceData = providerConfig
}

func (p *frameworkProvider) Resources(_ context.Context) []func() resource.Resource {
	return []func() resource.Resource{
		newEdgeLocationResource,
		newOmniClusterResource,
		newEdgeConfigurationResource,
		newEdgeConfigurationDefaultResource,
		newCommitmentResource,
		newAutoscalerPoliciesResource,
		newNotificationWebhookResource,
	}
}

func (p *frameworkProvider) DataSources(_ context.Context) []func() datasource.DataSource {
	return []func() datasource.DataSource{
		newOmniClusterDataSource,
		newEdgeConfigurationDataSource,
	}
}
