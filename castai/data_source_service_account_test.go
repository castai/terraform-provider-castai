package castai

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/golang/mock/gomock"
	"github.com/stretchr/testify/require"

	"github.com/castai/terraform-provider-castai/castai/sdk"
	mock_sdk "github.com/castai/terraform-provider-castai/castai/sdk/mock"
)

func TestServiceAccountDataSource_MatchingNameReturnsServiceAccount(t *testing.T) {
	t.Parallel()

	r := require.New(t)
	ctrl := gomock.NewController(t)
	mockClient := mock_sdk.NewMockClientInterface(ctrl)

	mockClient.EXPECT().
		ServiceAccountsAPIListServiceAccounts(gomock.Any(), serviceAccountsTestOrganizationID, gomock.Any()).
		DoAndReturn(func(_ context.Context, _ string, _ *sdk.ServiceAccountsAPIListServiceAccountsParams, _ ...sdk.RequestEditorFn) (*http.Response, error) {
			return serviceAccountsTestResponse(t,
				serviceAccountsTestAccount("sa-1", "ci-deployer", "CI deployments", "ci@cast.ai", "terraform", "ACCESS_MODEL_FINE_GRAINED"),
				"",
			), nil
		})

	data, result := serviceAccountsTestRead(t, dataSourceServiceAccount(), serviceAccountsTestSingularState(t, "ci-deployer"), mockClient)
	r.False(result.HasError(), "unexpected diagnostics: %v", result)

	// The resolved id must be exposed through the SDK-managed resource id:
	// schema declares no top-level "id" attribute, d.SetId is the single
	// source of truth for data.castai_service_account.<alias>.id.
	r.Equal("sa-1", data.Id())
	state := data.State()
	r.NotNil(state)
	r.Equal("sa-1", state.ID)
	r.Equal("sa-1", state.Attributes["id"])

	r.Equal("ci-deployer", data.Get(FieldServiceAccountLookupName).(string))
	r.Equal("CI deployments", data.Get(FieldServiceAccountDescription).(string))
	r.Equal("ci@cast.ai", data.Get(FieldServiceAccountEmail).(string))
	r.Equal("terraform", data.Get(FieldServiceAccountManagedBy).(string))
	r.Equal("ACCESS_MODEL_FINE_GRAINED", data.Get(FieldServiceAccountAccessModel).(string))
	r.Equal(1, data.Get(FieldServiceAccountKeysCount).(int))
	r.Equal("2026-01-02T03:04:05Z", data.Get(FieldServiceAccountCreatedAt).(string))

	author, ok := data.Get(FieldServiceAccountAuthor).([]any)
	r.True(ok, "author should be a list")
	r.Len(author, 1)
	authorMap, ok := author[0].(map[string]any)
	r.True(ok, "author should be a map")
	r.Equal("author-1", authorMap[FieldServiceAccountAuthorID])
}

// TestServiceAccountDataSource_NamePassedThroughAsServiceAccountName locks in
// the server-side narrowing: the lookup name must reach the API as the
// serviceAccountName query parameter.
func TestServiceAccountDataSource_NamePassedThroughAsServiceAccountName(t *testing.T) {
	t.Parallel()

	r := require.New(t)
	ctrl := gomock.NewController(t)
	mockClient := mock_sdk.NewMockClientInterface(ctrl)

	var capturedParams *sdk.ServiceAccountsAPIListServiceAccountsParams
	mockClient.EXPECT().
		ServiceAccountsAPIListServiceAccounts(gomock.Any(), serviceAccountsTestOrganizationID, gomock.Any()).
		DoAndReturn(func(_ context.Context, _ string, params *sdk.ServiceAccountsAPIListServiceAccountsParams, _ ...sdk.RequestEditorFn) (*http.Response, error) {
			capturedParams = params
			return serviceAccountsTestResponse(t,
				serviceAccountsTestAccount("sa-1", "ci-deployer", ""),
				"",
			), nil
		})

	_, result := serviceAccountsTestRead(t, dataSourceServiceAccount(), serviceAccountsTestSingularState(t, "ci-deployer"), mockClient)
	r.False(result.HasError(), "unexpected diagnostics: %v", result)

	r.NotNil(capturedParams)
	r.NotNil(capturedParams.ServiceAccountName)
	r.Equal("ci-deployer", *capturedParams.ServiceAccountName)
}

// TestServiceAccountDataSource_ExactMatchAppliedClientSide covers the case
// where the server-side filter is not an exact match (e.g. prefix or
// substring): the helper must narrow the result to the exact name, so the
// singular lookup never surfaces partial matches.
func TestServiceAccountDataSource_ExactMatchAppliedClientSide(t *testing.T) {
	t.Parallel()

	r := require.New(t)
	ctrl := gomock.NewController(t)
	mockClient := mock_sdk.NewMockClientInterface(ctrl)

	var capturedParams *sdk.ServiceAccountsAPIListServiceAccountsParams
	mockClient.EXPECT().
		ServiceAccountsAPIListServiceAccounts(gomock.Any(), serviceAccountsTestOrganizationID, gomock.Any()).
		DoAndReturn(func(_ context.Context, _ string, params *sdk.ServiceAccountsAPIListServiceAccountsParams, _ ...sdk.RequestEditorFn) (*http.Response, error) {
			capturedParams = params
			// Simulate a non-exact (prefix-style) server filter: both the
			// exact name and a longer name come back for "ci-deployer".
			return serviceAccountsTestResponse(t, strings.Join([]string{
				serviceAccountsTestAccount("sa-1", "ci-deployer", ""),
				serviceAccountsTestAccount("sa-2", "ci-deployer-2", ""),
			}, ","), ""), nil
		})

	data, result := serviceAccountsTestRead(t, dataSourceServiceAccount(), serviceAccountsTestSingularState(t, "ci-deployer"), mockClient)
	r.False(result.HasError(), "unexpected diagnostics: %v", result)

	r.NotNil(capturedParams)
	r.NotNil(capturedParams.ServiceAccountName)
	r.Equal("ci-deployer", *capturedParams.ServiceAccountName)

	r.Equal("sa-1", data.Id(), "only the exact name match should be returned")
}

func TestServiceAccountDataSource_NoMatchReturnsNotFound(t *testing.T) {
	t.Parallel()

	r := require.New(t)
	ctrl := gomock.NewController(t)
	mockClient := mock_sdk.NewMockClientInterface(ctrl)

	mockClient.EXPECT().
		ServiceAccountsAPIListServiceAccounts(gomock.Any(), serviceAccountsTestOrganizationID, gomock.Any()).
		DoAndReturn(func(_ context.Context, _ string, _ *sdk.ServiceAccountsAPIListServiceAccountsParams, _ ...sdk.RequestEditorFn) (*http.Response, error) {
			return serviceAccountsTestResponse(t, "", ""), nil
		})

	data, result := serviceAccountsTestRead(t, dataSourceServiceAccount(), serviceAccountsTestSingularState(t, "missing-sa"), mockClient)
	r.True(result.HasError())
	r.Contains(result[0].Summary, `no service account with name "missing-sa" found`)
	r.Empty(data.Id(), "no id should be set when the service account is not found")
}

func TestServiceAccountDataSource_MoreThanOneMatchReturnsError(t *testing.T) {
	t.Parallel()

	r := require.New(t)
	ctrl := gomock.NewController(t)
	mockClient := mock_sdk.NewMockClientInterface(ctrl)

	mockClient.EXPECT().
		ServiceAccountsAPIListServiceAccounts(gomock.Any(), serviceAccountsTestOrganizationID, gomock.Any()).
		DoAndReturn(func(_ context.Context, _ string, _ *sdk.ServiceAccountsAPIListServiceAccountsParams, _ ...sdk.RequestEditorFn) (*http.Response, error) {
			// Two service accounts sharing the exact same name: the backend
			// enforces uniqueness, so this should never happen, but the
			// lookup must fail rather than pick one.
			return serviceAccountsTestResponse(t, strings.Join([]string{
				serviceAccountsTestAccount("sa-1", "ci-deployer", ""),
				serviceAccountsTestAccount("sa-2", "ci-deployer", ""),
			}, ","), ""), nil
		})

	data, result := serviceAccountsTestRead(t, dataSourceServiceAccount(), serviceAccountsTestSingularState(t, "ci-deployer"), mockClient)
	r.True(result.HasError())
	r.Contains(result[0].Summary, `expected a single service account with name "ci-deployer"`)
	r.Empty(data.Id(), "no id should be set when the lookup is ambiguous")
}
