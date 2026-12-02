package castai

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/golang/mock/gomock"
	"github.com/google/uuid"
	"github.com/hashicorp/terraform-plugin-sdk/v2/diag"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	"github.com/samber/lo"
	"github.com/stretchr/testify/require"

	"github.com/castai/terraform-provider-castai/castai/sdk/organization_management"
	mockOrganizationManagement "github.com/castai/terraform-provider-castai/castai/sdk/organization_management/mock"
)

const childOrgChildType = organization_management.ListChildrenOrganizationsResponseChildOrganizationTypeORGANIZATIONTYPECHILD

func childOrgItem(id, name string, orgType organization_management.ListChildrenOrganizationsResponseChildOrganizationType) organization_management.ListChildrenOrganizationsResponseChildOrganization {
	return organization_management.ListChildrenOrganizationsResponseChildOrganization{
		Id:         lo.ToPtr(id),
		Name:       lo.ToPtr(name),
		Type:       lo.ToPtr(orgType),
		CreateTime: lo.ToPtr(time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)),
		Counters: &organization_management.ChildOrganizationOrganizationCounters{
			Clusters:     lo.ToPtr(int32(2)),
			Users:        lo.ToPtr(int32(3)),
			Groups:       lo.ToPtr(int32(4)),
			RoleBindings: lo.ToPtr(int32(5)),
		},
	}
}

func listChildResp(items []organization_management.ListChildrenOrganizationsResponseChildOrganization, next string) *organization_management.EnterpriseAPIListChildrenOrganizationsResponse {
	body := organization_management.ListChildrenOrganizationsResponse{Items: items}
	if next != "" {
		body.NextPageCursor = lo.ToPtr(next)
	}
	return &organization_management.EnterpriseAPIListChildrenOrganizationsResponse{
		HTTPResponse: &http.Response{StatusCode: http.StatusOK},
		JSON200:      &body,
	}
}

type diagnosticsResult struct {
	hasError bool
	summary  string
}

func readChildOrgDataSource(t *testing.T, client organization_management.ClientWithResponsesInterface, enterpriseID, name string) (*schema.ResourceData, diagnosticsResult) {
	t.Helper()
	res := dataSourceEnterpriseChildOrganization()
	data := schema.TestResourceDataRaw(t, res.Schema, map[string]any{
		FieldEnterpriseChildOrgEnterpriseID: enterpriseID,
		FieldEnterpriseChildOrgName:         name,
	})
	provider := &ProviderConfig{organizationManagementClient: client}
	diags := res.ReadContext(context.Background(), data, provider)
	return data, diagnosticsResult{hasError: diags.HasError(), summary: diagsSummary(diags)}
}

func diagsSummary(diags diag.Diagnostics) string {
	if len(diags) == 0 {
		return ""
	}
	return diags[0].Summary
}

func TestDataSourceEnterpriseChildOrganization(t *testing.T) {
	t.Parallel()

	t.Run("found: maps id, create_time and counters", func(t *testing.T) {
		t.Parallel()
		r := require.New(t)
		mockClient := mockOrganizationManagement.NewMockClientWithResponsesInterface(gomock.NewController(t))
		enterpriseID := uuid.NewString()
		childID := uuid.NewString()

		mockClient.EXPECT().
			EnterpriseAPIListChildrenOrganizationsWithResponse(gomock.Any(), enterpriseID, gomock.Any()).
			Return(listChildResp([]organization_management.ListChildrenOrganizationsResponseChildOrganization{
				childOrgItem(childID, "team-b", childOrgChildType),
			}, ""), nil)

		data, res := readChildOrgDataSource(t, mockClient, enterpriseID, "team-b")
		r.False(res.hasError, res.summary)
		r.Equal(childID, data.Id())
		r.Equal("2026-01-02T03:04:05Z", data.Get(FieldEnterpriseChildOrgCreateTime))
		counters := data.Get(FieldEnterpriseChildOrgCounters).([]any)
		r.Len(counters, 1)
		c := counters[0].(map[string]any)
		r.Equal(2, c[FieldEnterpriseChildOrgCountersClusters])
		r.Equal(3, c[FieldEnterpriseChildOrgCountersUsers])
		r.Equal(4, c[FieldEnterpriseChildOrgCountersGroups])
		r.Equal(5, c[FieldEnterpriseChildOrgCountersRoleBindings])
	})

	t.Run("name is passed to the API as a server filter", func(t *testing.T) {
		t.Parallel()
		r := require.New(t)
		mockClient := mockOrganizationManagement.NewMockClientWithResponsesInterface(gomock.NewController(t))
		enterpriseID := uuid.NewString()

		var captured *organization_management.EnterpriseAPIListChildrenOrganizationsParams
		mockClient.EXPECT().
			EnterpriseAPIListChildrenOrganizationsWithResponse(gomock.Any(), enterpriseID, gomock.Any()).
			DoAndReturn(func(_ context.Context, _ string, params *organization_management.EnterpriseAPIListChildrenOrganizationsParams) (*organization_management.EnterpriseAPIListChildrenOrganizationsResponse, error) {
				captured = params
				return listChildResp([]organization_management.ListChildrenOrganizationsResponseChildOrganization{
					childOrgItem(uuid.NewString(), "team-b", childOrgChildType),
				}, ""), nil
			})

		_, res := readChildOrgDataSource(t, mockClient, enterpriseID, "team-b")
		r.False(res.hasError, res.summary)
		r.NotNil(captured)
		r.Equal("team-b", lo.FromPtr(captured.OrganizationName))
	})

	t.Run("no match: error naming enterprise and name", func(t *testing.T) {
		t.Parallel()
		r := require.New(t)
		mockClient := mockOrganizationManagement.NewMockClientWithResponsesInterface(gomock.NewController(t))
		enterpriseID := uuid.NewString()

		mockClient.EXPECT().
			EnterpriseAPIListChildrenOrganizationsWithResponse(gomock.Any(), enterpriseID, gomock.Any()).
			Return(listChildResp(nil, ""), nil)

		_, res := readChildOrgDataSource(t, mockClient, enterpriseID, "team-b")
		r.True(res.hasError)
		r.Equal(fmt.Sprintf("child organization %q not found in enterprise %s", "team-b", enterpriseID), res.summary)
	})

	t.Run("duplicates: error instead of picking one", func(t *testing.T) {
		t.Parallel()
		r := require.New(t)
		mockClient := mockOrganizationManagement.NewMockClientWithResponsesInterface(gomock.NewController(t))
		enterpriseID := uuid.NewString()

		mockClient.EXPECT().
			EnterpriseAPIListChildrenOrganizationsWithResponse(gomock.Any(), enterpriseID, gomock.Any()).
			Return(listChildResp([]organization_management.ListChildrenOrganizationsResponseChildOrganization{
				childOrgItem(uuid.NewString(), "team-b", childOrgChildType),
				childOrgItem(uuid.NewString(), "team-b", childOrgChildType),
			}, ""), nil)

		_, res := readChildOrgDataSource(t, mockClient, enterpriseID, "team-b")
		r.True(res.hasError)
		r.Contains(res.summary, "API returned 2 duplicates")
	})

	t.Run("API error is returned", func(t *testing.T) {
		t.Parallel()
		r := require.New(t)
		mockClient := mockOrganizationManagement.NewMockClientWithResponsesInterface(gomock.NewController(t))
		enterpriseID := uuid.NewString()

		mockClient.EXPECT().
			EnterpriseAPIListChildrenOrganizationsWithResponse(gomock.Any(), enterpriseID, gomock.Any()).
			Return(nil, errors.New("network error"))

		_, res := readChildOrgDataSource(t, mockClient, enterpriseID, "team-b")
		r.True(res.hasError)
		r.Contains(res.summary, "network error")
	})
}

func TestListChildOrganizations(t *testing.T) {
	t.Parallel()

	t.Run("follows the cursor across pages and keeps only child organizations", func(t *testing.T) {
		t.Parallel()
		r := require.New(t)
		mockClient := mockOrganizationManagement.NewMockClientWithResponsesInterface(gomock.NewController(t))
		enterpriseID := uuid.NewString()

		gomock.InOrder(
			mockClient.EXPECT().
				EnterpriseAPIListChildrenOrganizationsWithResponse(gomock.Any(), enterpriseID, gomock.Any()).
				DoAndReturn(func(_ context.Context, _ string, params *organization_management.EnterpriseAPIListChildrenOrganizationsParams) (*organization_management.EnterpriseAPIListChildrenOrganizationsResponse, error) {
					r.Nil(params.PageCursor)
					return listChildResp([]organization_management.ListChildrenOrganizationsResponseChildOrganization{
						childOrgItem("b-id", "b", childOrgChildType),
						childOrgItem("enterprise-id", "ent", organization_management.ListChildrenOrganizationsResponseChildOrganizationTypeORGANIZATIONTYPEENTERPRISE),
					}, "page-2"), nil
				}),
			mockClient.EXPECT().
				EnterpriseAPIListChildrenOrganizationsWithResponse(gomock.Any(), enterpriseID, gomock.Any()).
				DoAndReturn(func(_ context.Context, _ string, params *organization_management.EnterpriseAPIListChildrenOrganizationsParams) (*organization_management.EnterpriseAPIListChildrenOrganizationsResponse, error) {
					r.Equal("page-2", lo.FromPtr(params.PageCursor))
					return listChildResp([]organization_management.ListChildrenOrganizationsResponseChildOrganization{
						childOrgItem("a-id", "a", childOrgChildType),
					}, ""), nil
				}),
		)

		children, err := listChildOrganizations(context.Background(), mockClient, enterpriseID, "")
		r.NoError(err)
		r.Equal([]string{"a-id", "b-id"}, lo.Map(children, func(c organization_management.ListChildrenOrganizationsResponseChildOrganization, _ int) string {
			return lo.FromPtr(c.Id)
		}))
	})

	t.Run("deduplicates by id across pages", func(t *testing.T) {
		t.Parallel()
		r := require.New(t)
		mockClient := mockOrganizationManagement.NewMockClientWithResponsesInterface(gomock.NewController(t))
		enterpriseID := uuid.NewString()

		gomock.InOrder(
			mockClient.EXPECT().
				EnterpriseAPIListChildrenOrganizationsWithResponse(gomock.Any(), enterpriseID, gomock.Any()).
				Return(listChildResp([]organization_management.ListChildrenOrganizationsResponseChildOrganization{
					childOrgItem("same", "x", childOrgChildType),
				}, "p2"), nil),
			mockClient.EXPECT().
				EnterpriseAPIListChildrenOrganizationsWithResponse(gomock.Any(), enterpriseID, gomock.Any()).
				Return(listChildResp([]organization_management.ListChildrenOrganizationsResponseChildOrganization{
					childOrgItem("same", "x", childOrgChildType),
					childOrgItem("other", "y", childOrgChildType),
				}, ""), nil),
		)

		children, err := listChildOrganizations(context.Background(), mockClient, enterpriseID, "")
		r.NoError(err)
		r.Len(children, 2)
	})

	t.Run("item without an id is an error", func(t *testing.T) {
		t.Parallel()
		r := require.New(t)
		mockClient := mockOrganizationManagement.NewMockClientWithResponsesInterface(gomock.NewController(t))
		enterpriseID := uuid.NewString()

		mockClient.EXPECT().
			EnterpriseAPIListChildrenOrganizationsWithResponse(gomock.Any(), enterpriseID, gomock.Any()).
			Return(listChildResp([]organization_management.ListChildrenOrganizationsResponseChildOrganization{
				childOrgItem("", "no-id", childOrgChildType),
			}, ""), nil)

		_, err := listChildOrganizations(context.Background(), mockClient, enterpriseID, "")
		r.Error(err)
		r.Contains(err.Error(), `item "no-id" has no id`)
	})

	t.Run("name filter is applied exactly after collection", func(t *testing.T) {
		t.Parallel()
		r := require.New(t)
		mockClient := mockOrganizationManagement.NewMockClientWithResponsesInterface(gomock.NewController(t))
		enterpriseID := uuid.NewString()

		mockClient.EXPECT().
			EnterpriseAPIListChildrenOrganizationsWithResponse(gomock.Any(), enterpriseID, gomock.Any()).
			Return(listChildResp([]organization_management.ListChildrenOrganizationsResponseChildOrganization{
				childOrgItem("1", "team", childOrgChildType),
				childOrgItem("2", "team-b", childOrgChildType),
			}, ""), nil)

		children, err := listChildOrganizations(context.Background(), mockClient, enterpriseID, "team")
		r.NoError(err)
		r.Len(children, 1)
		r.Equal("1", lo.FromPtr(children[0].Id))
	})

	t.Run("repeated cursor terminates", func(t *testing.T) {
		t.Parallel()
		r := require.New(t)
		mockClient := mockOrganizationManagement.NewMockClientWithResponsesInterface(gomock.NewController(t))
		enterpriseID := uuid.NewString()

		gomock.InOrder(
			mockClient.EXPECT().
				EnterpriseAPIListChildrenOrganizationsWithResponse(gomock.Any(), enterpriseID, gomock.Any()).
				Return(listChildResp([]organization_management.ListChildrenOrganizationsResponseChildOrganization{
					childOrgItem("1", "a", childOrgChildType),
				}, "same"), nil),
			mockClient.EXPECT().
				EnterpriseAPIListChildrenOrganizationsWithResponse(gomock.Any(), enterpriseID, gomock.Any()).
				Return(listChildResp([]organization_management.ListChildrenOrganizationsResponseChildOrganization{
					childOrgItem("2", "b", childOrgChildType),
				}, "same"), nil),
		)

		children, err := listChildOrganizations(context.Background(), mockClient, enterpriseID, "")
		r.NoError(err)
		r.Len(children, 2)
	})

	t.Run("page cap triggers an error", func(t *testing.T) {
		t.Parallel()
		r := require.New(t)
		mockClient := mockOrganizationManagement.NewMockClientWithResponsesInterface(gomock.NewController(t))
		enterpriseID := uuid.NewString()

		counter := 0
		mockClient.EXPECT().
			EnterpriseAPIListChildrenOrganizationsWithResponse(gomock.Any(), enterpriseID, gomock.Any()).
			Times(childOrganizationsListMaxPages).
			DoAndReturn(func(_ context.Context, _ string, _ *organization_management.EnterpriseAPIListChildrenOrganizationsParams) (*organization_management.EnterpriseAPIListChildrenOrganizationsResponse, error) {
				counter++
				return listChildResp(nil, fmt.Sprintf("cursor-%d", counter)), nil
			})

		_, err := listChildOrganizations(context.Background(), mockClient, enterpriseID, "")
		r.Error(err)
		r.Contains(err.Error(), fmt.Sprintf("exceeded maximum of %d pages", childOrganizationsListMaxPages))
	})

	t.Run("API 500 is returned as error", func(t *testing.T) {
		t.Parallel()
		r := require.New(t)
		mockClient := mockOrganizationManagement.NewMockClientWithResponsesInterface(gomock.NewController(t))
		enterpriseID := uuid.NewString()

		mockClient.EXPECT().
			EnterpriseAPIListChildrenOrganizationsWithResponse(gomock.Any(), enterpriseID, gomock.Any()).
			Return(&organization_management.EnterpriseAPIListChildrenOrganizationsResponse{
				HTTPResponse: &http.Response{StatusCode: http.StatusInternalServerError, Status: "500 Internal Server Error"},
			}, nil)

		_, err := listChildOrganizations(context.Background(), mockClient, enterpriseID, "")
		r.Error(err)
		r.Contains(err.Error(), "listing child organizations")
	})

	t.Run("transport error is returned as error", func(t *testing.T) {
		t.Parallel()
		r := require.New(t)
		mockClient := mockOrganizationManagement.NewMockClientWithResponsesInterface(gomock.NewController(t))
		enterpriseID := uuid.NewString()

		mockClient.EXPECT().
			EnterpriseAPIListChildrenOrganizationsWithResponse(gomock.Any(), enterpriseID, gomock.Any()).
			Return(nil, errors.New("dial tcp: timeout"))

		_, err := listChildOrganizations(context.Background(), mockClient, enterpriseID, "")
		r.Error(err)
		r.Contains(err.Error(), "dial tcp: timeout")
	})
}
