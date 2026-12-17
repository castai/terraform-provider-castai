package castai

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/golang/mock/gomock"
	"github.com/hashicorp/go-cty/cty"
	"github.com/hashicorp/terraform-plugin-sdk/v2/diag"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	"github.com/hashicorp/terraform-plugin-sdk/v2/terraform"
	"github.com/stretchr/testify/require"

	"github.com/castai/terraform-provider-castai/castai/sdk"
	mock_sdk "github.com/castai/terraform-provider-castai/castai/sdk/mock"
)

const serviceAccountsTestOrganizationID = "d09389f9-6a95-46a1-9ded-5aa76e7cbfa5"

func serviceAccountsTestSingularState(t *testing.T, name string) *terraform.InstanceState {
	t.Helper()

	return terraform.NewInstanceStateShimmedFromValue(cty.ObjectVal(map[string]cty.Value{
		FieldServiceAccountOrganizationID: cty.StringVal(serviceAccountsTestOrganizationID),
		FieldServiceAccountName:           cty.StringVal(name),
	}), 0)
}

func serviceAccountsTestPluralState(t *testing.T) *terraform.InstanceState {
	t.Helper()

	return terraform.NewInstanceStateShimmedFromValue(cty.ObjectVal(map[string]cty.Value{
		FieldServiceAccountsOrganizationID: cty.StringVal(serviceAccountsTestOrganizationID),
	}), 0)
}

func serviceAccountsTestResponse(t *testing.T, accounts string, nextPageCursor string) *http.Response {
	t.Helper()

	nextPage := ""
	if nextPageCursor != "" {
		nextPage = fmt.Sprintf(`,"nextPage":{"cursor":%q,"limit":"100"}`, nextPageCursor)
	}
	return &http.Response{
		StatusCode: http.StatusOK,
		Body:       io.NopCloser(bytes.NewReader([]byte(fmt.Sprintf(`{"serviceAccounts":[%s]%s}`, accounts, nextPage)))),
		Header:     map[string][]string{"Content-Type": {"json"}},
	}
}

func serviceAccountsTestAccount(id, name, description string, extra ...string) string {
	email := fmt.Sprintf("%s@sa.cast.ai", name)
	managedBy := "console"
	accessModel := "ACCESS_MODEL_ROLE_BASED"
	keysCount := 1
	createdAt := "2026-01-02T03:04:05Z"
	authorKind := "user"
	if len(extra) > 0 {
		email = extra[0]
	}
	if len(extra) > 1 {
		managedBy = extra[1]
	}
	if len(extra) > 2 {
		accessModel = extra[2]
	}
	return fmt.Sprintf(`{
		"id": %q,
		"name": %q,
		"description": %q,
		"email": %q,
		"managedBy": %q,
		"accessModel": %q,
		"keysCount": %d,
		"createdAt": %q,
		"author": {"id": "author-1", "email": "owner@cast.ai", "kind": %q}
	}`, id, name, description, email, managedBy, accessModel, keysCount, createdAt, authorKind)
}

func serviceAccountsTestRead(t *testing.T, resource *schema.Resource, state *terraform.InstanceState, mockClient *mock_sdk.MockClientInterface) (*schema.ResourceData, diag.Diagnostics) {
	t.Helper()

	data := resource.Data(state)
	result := resource.ReadContext(context.Background(), data, &ProviderConfig{
		api: &sdk.ClientWithResponses{ClientInterface: mockClient},
	})

	return data, result
}

func serviceAccountsTestFromState(t *testing.T, data *schema.ResourceData) []map[string]any {
	t.Helper()

	raw, ok := data.Get(FieldServiceAccountsList).([]interface{})
	require.True(t, ok, "service_accounts should be a list")

	accounts := make([]map[string]any, 0, len(raw))
	for _, item := range raw {
		account, ok := item.(map[string]any)
		require.True(t, ok, "service account should be a map")
		accounts = append(accounts, account)
	}
	return accounts
}

func TestServiceAccountsDataSource_ReturnsAll(t *testing.T) {
	t.Parallel()

	r := require.New(t)
	ctrl := gomock.NewController(t)
	mockClient := mock_sdk.NewMockClientInterface(ctrl)

	mockClient.EXPECT().
		ServiceAccountsAPIListServiceAccounts(gomock.Any(), serviceAccountsTestOrganizationID, gomock.Any()).
		DoAndReturn(func(_ context.Context, _ string, _ *sdk.ServiceAccountsAPIListServiceAccountsParams, _ ...sdk.RequestEditorFn) (*http.Response, error) {
			return serviceAccountsTestResponse(t, strings.Join([]string{
				serviceAccountsTestAccount("sa-b", "ci-deployer", "CI deployments"),
				serviceAccountsTestAccount("sa-a", "monitoring", "Monitoring"),
			}, ","), ""), nil
		})

	data, result := serviceAccountsTestRead(t, dataSourceServiceAccounts(), serviceAccountsTestPluralState(t), mockClient)
	r.False(result.HasError(), "unexpected diagnostics: %v", result)

	accounts := serviceAccountsTestFromState(t, data)
	r.Len(accounts, 2)
	// Sorted by id regardless of the API order.
	r.Equal("sa-a", accounts[0]["id"])
	r.Equal("sa-b", accounts[1]["id"])

	ci := accounts[1]
	r.Equal("ci-deployer", ci["name"])
	r.Equal("CI deployments", ci["description"])
	r.Equal("ci-deployer@sa.cast.ai", ci["email"])
	r.Equal("console", ci["managed_by"])
	r.Equal("ACCESS_MODEL_ROLE_BASED", ci["access_model"])
	r.Equal(1, ci["keys_count"])
	r.Equal("2026-01-02T03:04:05Z", ci["created_at"])
	author, ok := ci["author"].([]any)
	r.True(ok, "author should be a list")
	r.Len(author, 1)
	authorMap, ok := author[0].(map[string]any)
	r.True(ok, "author should be a map")
	r.Equal("author-1", authorMap[FieldServiceAccountAuthorID])
	r.Equal("owner@cast.ai", authorMap[FieldServiceAccountAuthorEmail])
	r.Equal("user", authorMap[FieldServiceAccountAuthorKind])
}

func TestServiceAccountsDataSource_NoResultsIsEmptyNotError(t *testing.T) {
	t.Parallel()

	r := require.New(t)
	ctrl := gomock.NewController(t)
	mockClient := mock_sdk.NewMockClientInterface(ctrl)

	mockClient.EXPECT().
		ServiceAccountsAPIListServiceAccounts(gomock.Any(), serviceAccountsTestOrganizationID, gomock.Any()).
		DoAndReturn(func(_ context.Context, _ string, _ *sdk.ServiceAccountsAPIListServiceAccountsParams, _ ...sdk.RequestEditorFn) (*http.Response, error) {
			return serviceAccountsTestResponse(t, "", ""), nil
		})

	data, result := serviceAccountsTestRead(t, dataSourceServiceAccounts(), serviceAccountsTestPluralState(t), mockClient)
	r.False(result.HasError(), "unexpected diagnostics: %v", result)

	accounts := serviceAccountsTestFromState(t, data)
	r.Empty(accounts)
}

func TestServiceAccountsDataSource_CursorPagination(t *testing.T) {
	t.Parallel()

	r := require.New(t)
	ctrl := gomock.NewController(t)
	mockClient := mock_sdk.NewMockClientInterface(ctrl)

	var capturedCursors []*string
	mockClient.EXPECT().
		ServiceAccountsAPIListServiceAccounts(gomock.Any(), serviceAccountsTestOrganizationID, gomock.Any()).
		DoAndReturn(func(_ context.Context, _ string, params *sdk.ServiceAccountsAPIListServiceAccountsParams, _ ...sdk.RequestEditorFn) (*http.Response, error) {
			capturedCursors = append(capturedCursors, params.PageCursor)
			return serviceAccountsTestResponse(t, serviceAccountsTestAccount("sa-1", "first", ""), "cursor-page2"), nil
		})
	mockClient.EXPECT().
		ServiceAccountsAPIListServiceAccounts(gomock.Any(), serviceAccountsTestOrganizationID, gomock.Any()).
		DoAndReturn(func(_ context.Context, _ string, params *sdk.ServiceAccountsAPIListServiceAccountsParams, _ ...sdk.RequestEditorFn) (*http.Response, error) {
			capturedCursors = append(capturedCursors, params.PageCursor)
			return serviceAccountsTestResponse(t, serviceAccountsTestAccount("sa-2", "second", ""), ""), nil
		})

	data, result := serviceAccountsTestRead(t, dataSourceServiceAccounts(), serviceAccountsTestPluralState(t), mockClient)
	r.False(result.HasError(), "unexpected diagnostics: %v", result)

	accounts := serviceAccountsTestFromState(t, data)
	r.Len(accounts, 2)
	r.Equal("sa-1", accounts[0]["id"])
	r.Equal("sa-2", accounts[1]["id"])

	r.Len(capturedCursors, 2)
	r.Nil(capturedCursors[0], "first request should not carry a cursor")
	r.NotNil(capturedCursors[1])
	r.Equal("cursor-page2", *capturedCursors[1])
}

func TestServiceAccountsDataSource_RepeatedCursorTerminates(t *testing.T) {
	t.Parallel()

	r := require.New(t)
	ctrl := gomock.NewController(t)
	mockClient := mock_sdk.NewMockClientInterface(ctrl)

	mockClient.EXPECT().
		ServiceAccountsAPIListServiceAccounts(gomock.Any(), serviceAccountsTestOrganizationID, gomock.Any()).
		DoAndReturn(func(_ context.Context, _ string, _ *sdk.ServiceAccountsAPIListServiceAccountsParams, _ ...sdk.RequestEditorFn) (*http.Response, error) {
			// Fresh response per call: the parser consumes and closes the body.
			return serviceAccountsTestResponse(t, serviceAccountsTestAccount("sa-1", "first", ""), "cursor-1"), nil
		}).
		Times(2) // initial request + one retry with the repeated cursor

	data, result := serviceAccountsTestRead(t, dataSourceServiceAccounts(), serviceAccountsTestPluralState(t), mockClient)
	r.False(result.HasError(), "unexpected diagnostics: %v", result)

	accounts := serviceAccountsTestFromState(t, data)
	r.Len(accounts, 1)
}

// TestServiceAccountsDataSource_TooManyPages covers the page cap: a server
// that keeps returning a fresh cursor must hit serviceAccountsListMaxPages
// and fail with an explicit error instead of looping forever.
func TestServiceAccountsDataSource_TooManyPages(t *testing.T) {
	t.Parallel()

	r := require.New(t)
	ctrl := gomock.NewController(t)
	mockClient := mock_sdk.NewMockClientInterface(ctrl)

	// Every page advertises a next cursor and returns a fresh account, so the
	// only thing that can stop the loop is the page cap. Exactly
	// serviceAccountsListMaxPages calls may happen; one more would fail the
	// gomock expectation.
	page := 0
	mockClient.EXPECT().
		ServiceAccountsAPIListServiceAccounts(gomock.Any(), serviceAccountsTestOrganizationID, gomock.Any()).
		DoAndReturn(func(_ context.Context, _ string, _ *sdk.ServiceAccountsAPIListServiceAccountsParams, _ ...sdk.RequestEditorFn) (*http.Response, error) {
			page++
			return serviceAccountsTestResponse(t,
				serviceAccountsTestAccount(fmt.Sprintf("sa-%d", page), fmt.Sprintf("sa-%d", page), ""),
				fmt.Sprintf("cursor-%d", page),
			), nil
		}).
		Times(serviceAccountsListMaxPages)

	resource := dataSourceServiceAccounts()
	data := resource.Data(serviceAccountsTestPluralState(t))
	result := resource.ReadContext(context.Background(), data, &ProviderConfig{
		api: &sdk.ClientWithResponses{ClientInterface: mockClient},
	})

	r.True(result.HasError())
	r.Contains(result[0].Summary, fmt.Sprintf("exceeded maximum of %d pages", serviceAccountsListMaxPages))
}

func TestServiceAccountsDataSource_APIError(t *testing.T) {
	t.Parallel()

	r := require.New(t)
	ctrl := gomock.NewController(t)
	mockClient := mock_sdk.NewMockClientInterface(ctrl)

	mockClient.EXPECT().
		ServiceAccountsAPIListServiceAccounts(gomock.Any(), serviceAccountsTestOrganizationID, gomock.Any()).
		Return(&http.Response{
			StatusCode: http.StatusInternalServerError,
			Body:       io.NopCloser(bytes.NewReader([]byte(`{"message": "Internal server error"}`))),
			Header:     map[string][]string{"Content-Type": {"json"}},
		}, nil)

	resource := dataSourceServiceAccounts()
	data := resource.Data(serviceAccountsTestPluralState(t))
	result := resource.ReadContext(context.Background(), data, &ProviderConfig{
		api: &sdk.ClientWithResponses{ClientInterface: mockClient},
	})

	r.True(result.HasError())
	r.Contains(result[0].Summary, "listing service accounts")
}

func TestServiceAccountsDataSource_TransportError(t *testing.T) {
	t.Parallel()

	r := require.New(t)
	ctrl := gomock.NewController(t)
	mockClient := mock_sdk.NewMockClientInterface(ctrl)

	mockClient.EXPECT().
		ServiceAccountsAPIListServiceAccounts(gomock.Any(), serviceAccountsTestOrganizationID, gomock.Any()).
		Return(nil, errors.New("connection reset"))

	resource := dataSourceServiceAccounts()
	data := resource.Data(serviceAccountsTestPluralState(t))
	result := resource.ReadContext(context.Background(), data, &ProviderConfig{
		api: &sdk.ClientWithResponses{ClientInterface: mockClient},
	})

	r.True(result.HasError())
	r.Contains(result[0].Summary, "connection reset")
}
