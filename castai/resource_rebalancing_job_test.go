package castai

import (
	"bytes"
	"context"
	"fmt"
	"github.com/castai/terraform-provider-castai/castai/sdk"
	mock_sdk "github.com/castai/terraform-provider-castai/castai/sdk/mock"
	"github.com/golang/mock/gomock"
	"github.com/hashicorp/go-cty/cty"
	"github.com/hashicorp/terraform-plugin-sdk/v2/terraform"
	"github.com/samber/lo"
	"github.com/stretchr/testify/require"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestRebalancingJobResourceReadContext(t *testing.T) {
	r := require.New(t)
	mockctrl := gomock.NewController(t)
	mockClient := mock_sdk.NewMockClientInterface(mockctrl)

	ctx := context.Background()
	provider := &ProviderConfig{
		api: &sdk.ClientWithResponses{
			ClientInterface: mockClient,
		},
	}

	id := "abc4192d-a400-48ed-9b22-5fcc9e045258"
	clusterId := "b6bfc074-a267-400f-b8f1-db0850c369b1"
	rebalancingScheduleId := "8155d717-ee9c-43b0-973f-55610beaf8c2"
	body := io.NopCloser(bytes.NewReader([]byte(`
		{
		  "id": "abc4192d-a400-48ed-9b22-5fcc9e045258",
		  "clusterId": "b6bfc074-a267-400f-b8f1-db0850c369b17",
		  "rebalancingScheduleId": "8155d717-ee9c-43b0-973f-55610beaf8c2",
		  "rebalancingPlanId": "87111656-1c69-4316-91a2-7bd5513641b3",
		  "enabled": true,
		  "lastTriggerAt": "2024-04-19T11:30:05.277333Z",
		  "nextTriggerAt": "2024-04-19T11:31:00Z",
		  "status": "JobStatusFailed"
		}
	`)))
	mockClient.EXPECT().
		ScheduledRebalancingAPIGetRebalancingJob(gomock.Any(), clusterId, id).
		Return(&http.Response{StatusCode: 200, Body: body, Header: map[string][]string{"Content-Type": {"json"}}}, nil)

	resource := resourceRebalancingJob()
	val := cty.ObjectVal(map[string]cty.Value{
		FieldClusterId:            cty.StringVal(clusterId),
		"rebalancing_schedule_id": cty.StringVal(rebalancingScheduleId),
		"id":                      cty.StringVal(id),
	})
	state := terraform.NewInstanceStateShimmedFromValue(val, 0)
	state.ID = id

	data := resource.Data(state)
	result := resource.ReadContext(ctx, data, provider)
	r.Nil(result)
	r.False(result.HasError())
	r.ElementsMatch(strings.Split(`ID = abc4192d-a400-48ed-9b22-5fcc9e045258
cluster_id = b6bfc074-a267-400f-b8f1-db0850c369b17
enabled = true
rebalancing_schedule_id = 8155d717-ee9c-43b0-973f-55610beaf8c2
Tainted = false
`, "\n"),
		strings.Split(data.State().String(), "\n"))
}

func TestRebalancingJobResourceReadContext_ByScheduledID(t *testing.T) {
	r := require.New(t)
	mockctrl := gomock.NewController(t)
	mockClient := mock_sdk.NewMockClientInterface(mockctrl)

	ctx := context.Background()
	provider := &ProviderConfig{
		api: &sdk.ClientWithResponses{
			ClientInterface: mockClient,
		},
	}

	id := "abc4192d-a400-48ed-9b22-5fcc9e045258"
	clusterId := "b6bfc074-a267-400f-b8f1-db0850c369b1"
	rebalancingScheduleId := "8155d717-ee9c-43b0-973f-55610beaf8c2"
	body := io.NopCloser(bytes.NewReader([]byte(`
		{
		  "jobs": [
			{
			  "id": "abc4192d-a400-48ed-9b22-5fcc9e045258",
			  "clusterId": "b6bfc074-a267-400f-b8f1-db0850c369b1",
			  "rebalancingScheduleId": "8155d717-ee9c-43b0-973f-55610beaf8c2",
			  "rebalancingPlanId": "67f30f59-4eab-4f9c-b59e-8753ac5d6ed1",
			  "enabled": true,
			  "lastTriggerAt": "2024-04-19T11:24:07.501531Z",
			  "nextTriggerAt": "2024-04-19T11:25:00Z",
			  "status": "JobStatusFailed"
			}
		  ]
		}
	`)))
	mockClient.EXPECT().
		ScheduledRebalancingAPIGetRebalancingJob(gomock.Any(), clusterId, id).
		Return(&http.Response{StatusCode: 404, Body: io.NopCloser(bytes.NewReader([]byte{})), Header: map[string][]string{"Content-Type": {"json"}}}, nil)
	mockClient.EXPECT().
		ScheduledRebalancingAPIListRebalancingJobs(gomock.Any(), clusterId, &sdk.ScheduledRebalancingAPIListRebalancingJobsParams{RebalancingScheduleId: lo.ToPtr(rebalancingScheduleId)}).
		Return(&http.Response{StatusCode: 200, Body: body, Header: map[string][]string{"Content-Type": {"json"}}}, nil)

	resource := resourceRebalancingJob()
	val := cty.ObjectVal(map[string]cty.Value{
		FieldClusterId:            cty.StringVal(clusterId),
		"rebalancing_schedule_id": cty.StringVal(rebalancingScheduleId),
		"id":                      cty.StringVal(id),
	})
	state := terraform.NewInstanceStateShimmedFromValue(val, 0)
	state.ID = id

	data := resource.Data(state)
	result := resource.ReadContext(ctx, data, provider)
	r.Nil(result)
	r.False(result.HasError())
	r.ElementsMatch(strings.Split(`ID = abc4192d-a400-48ed-9b22-5fcc9e045258
cluster_id = b6bfc074-a267-400f-b8f1-db0850c369b1
enabled = true
rebalancing_schedule_id = 8155d717-ee9c-43b0-973f-55610beaf8c2
Tainted = false
`, "\n"),
		strings.Split(data.State().String(), "\n"))
}

func TestRebalancingJobScheduleChangeStaysInPlace(t *testing.T) {
	r := require.New(t)

	clusterID := "b6bfc074-a267-400f-b8f1-db0850c369b1"
	scheduleA := "8155d717-ee9c-43b0-973f-55610beaf8c2"
	scheduleB := "7d1c59e1-5e3a-4d15-9d29-1f0a3d9f1b0e"
	jobID := "abc4192d-a400-48ed-9b22-5fcc9e045258"

	priorState := terraform.NewInstanceStateShimmedFromValue(cty.ObjectVal(map[string]cty.Value{
		FieldClusterId:            cty.StringVal(clusterID),
		"rebalancing_schedule_id": cty.StringVal(scheduleA),
		"enabled":                 cty.BoolVal(true),
		"id":                      cty.StringVal(jobID),
	}), 0)
	priorState.ID = jobID

	config := func(scheduleID string, enabled bool) *terraform.ResourceConfig {
		return terraform.NewResourceConfigRaw(map[string]interface{}{
			FieldClusterId:            clusterID,
			"rebalancing_schedule_id": scheduleID,
			"enabled":                 enabled,
		})
	}

	t.Run("schedule change stays in-place", func(t *testing.T) {
		diff, err := resourceRebalancingJob().SimpleDiff(context.Background(), priorState, config(scheduleB, true), nil)
		r.NoError(err)
		r.NotNil(diff.Attributes["rebalancing_schedule_id"], "a schedule change must produce a diff")
		r.False(diff.RequiresNew(), "a schedule change must not force replacement")
	})

	t.Run("enabled-only change stays in-place", func(t *testing.T) {
		diff, err := resourceRebalancingJob().SimpleDiff(context.Background(), priorState, config(scheduleA, false), nil)
		r.NoError(err)
		r.False(diff.RequiresNew(), "an enabled-only change must not force replacement")
	})
}

func TestRebalancingJobUpdateSendsScheduleId(t *testing.T) {
	r := require.New(t)
	mockctrl := gomock.NewController(t)
	mockClient := mock_sdk.NewMockClientInterface(mockctrl)
	provider := &ProviderConfig{
		api: &sdk.ClientWithResponses{ClientInterface: mockClient},
	}

	jobID := "abc4192d-a400-48ed-9b22-5fcc9e045258"
	clusterID := "b6bfc074-a267-400f-b8f1-db0850c369b1"
	scheduleID := "7d1c59e1-5e3a-4d15-9d29-1f0a3d9f1b0e"
	apiScheduleID := "7d1c59e1-1111-4111-8111-1f0a3d9f1b0e"
	newBody := func(scheduleID string) io.ReadCloser {
		return io.NopCloser(bytes.NewReader([]byte(fmt.Sprintf(`{
		"id": "abc4192d-a400-48ed-9b22-5fcc9e045258",
		"clusterId": "b6bfc074-a267-400f-b8f1-db0850c369b1",
		"rebalancingScheduleId": %q,
		"enabled": true
	}`, scheduleID))))
	}

	mockClient.EXPECT().
		ScheduledRebalancingAPIUpdateRebalancingJob(gomock.Any(), clusterID, jobID, sdk.ScheduledrebalancingV1RebalancingJob{
			Enabled:               lo.ToPtr(true),
			RebalancingScheduleId: scheduleID,
		}).
		Return(&http.Response{StatusCode: 200, Body: newBody(scheduleID), Header: map[string][]string{"Content-Type": {"json"}}}, nil)
	mockClient.EXPECT().
		ScheduledRebalancingAPIGetRebalancingJob(gomock.Any(), clusterID, jobID).
		Return(&http.Response{StatusCode: 200, Body: newBody(apiScheduleID), Header: map[string][]string{"Content-Type": {"json"}}}, nil)

	resource := resourceRebalancingJob()
	state := terraform.NewInstanceStateShimmedFromValue(cty.ObjectVal(map[string]cty.Value{
		FieldClusterId:            cty.StringVal(clusterID),
		"rebalancing_schedule_id": cty.StringVal(scheduleID),
		"enabled":                 cty.BoolVal(true),
		"id":                      cty.StringVal(jobID),
	}), 0)
	state.ID = jobID

	data := resource.Data(state)
	result := resource.UpdateContext(context.Background(), data, provider)
	r.False(result.HasError(), "update failed: %#v", result)
	r.Equal(apiScheduleID, data.Get("rebalancing_schedule_id"))
}
