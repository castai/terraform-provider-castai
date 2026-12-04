package castai

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"testing"
	"time"

	"github.com/golang/mock/gomock"
	"github.com/hashicorp/go-cty/cty"
	"github.com/hashicorp/terraform-plugin-sdk/v2/diag"
	"github.com/hashicorp/terraform-plugin-sdk/v2/terraform"
	"github.com/stretchr/testify/require"

	"github.com/castai/terraform-provider-castai/castai/sdk"
	mock_sdk "github.com/castai/terraform-provider-castai/castai/sdk/mock"
)

const (
	csTestOrgID     = "d09389f9-6a95-46a1-9ded-5aa76e7cbfa5"
	csTestClusterID = "4e4cd9eb-82eb-407e-a926-e5fef81cab50"
)

func csProvider(mockClient *mock_sdk.MockClientInterface) *ProviderConfig {
	return &ProviderConfig{api: &sdk.ClientWithResponses{ClientInterface: mockClient}}
}

func csJSON(status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Body:       io.NopCloser(bytes.NewReader([]byte(body))),
		Header:     map[string][]string{"Content-Type": {"json"}},
	}
}

func csNoContent() *http.Response {
	return &http.Response{StatusCode: http.StatusNoContent, Body: io.NopCloser(bytes.NewReader(nil))}
}

func csResourceConfig(attrs map[string]cty.Value) *terraform.ResourceConfig {
	return terraform.NewResourceConfigShimmed(
		cty.ObjectVal(attrs),
		resourceConfigSyncCredential().CoreConfigSchema(),
	)
}

// csState builds the resource state for the given attributes; unset attributes are left out, as the
// resource is expected to handle both fresh and previously applied state.
func csState(attrs map[string]cty.Value) *terraform.InstanceState {
	base := map[string]cty.Value{
		"cluster_id":      cty.StringVal(csTestClusterID),
		"organization_id": cty.StringVal(csTestOrgID),
		"active":          cty.BoolVal(true),
	}
	for k, v := range attrs {
		base[k] = v
	}
	return terraform.NewInstanceStateShimmedFromValue(cty.ObjectVal(base), 0)
}

// csAppliedState is the state after a successful create.
func csAppliedState() *terraform.InstanceState {
	state := csState(map[string]cty.Value{
		"name":               cty.StringVal("config-sync-" + csTestClusterID),
		"service_account_id": cty.StringVal("sa-1"),
		"role_binding_id":    cty.StringVal("rb-1"),
		"key_id":             cty.StringVal("key-1"),
		"role_id":            cty.StringVal("role-1"),
		"token":              cty.StringVal("secret-token"),
	})
	state.ID = "sa-1"
	return state
}

func csRolesResponse(roles ...string) *http.Response {
	joined := ""
	for i, r := range roles {
		if i > 0 {
			joined += ","
		}
		joined += r
	}
	return csJSON(http.StatusOK, rolesTestPage(joined, ""))
}

// expectCreateUntilBinding sets up the happy-path calls that precede key creation.
func expectCreateUntilBinding(mockClient *mock_sdk.MockClientInterface) []*gomock.Call {
	return []*gomock.Call{
		mockClient.EXPECT().
			RbacServiceAPIListRoles(gomock.Any(), csTestOrgID, gomock.Any()).
			Return(csRolesResponse(
				rolesTestRole("viewer-id", "Viewer", false),
				rolesTestRole("role-1", "Config Sync Operator", false),
			), nil),
		mockClient.EXPECT().
			ServiceAccountsAPICreateServiceAccount(gomock.Any(), csTestOrgID, gomock.Any()).
			Return(csJSON(http.StatusCreated, `{"id":"sa-1","name":"config-sync-`+csTestClusterID+`"}`), nil),
		mockClient.EXPECT().
			RbacServiceAPICreateRoleBindings(gomock.Any(), csTestOrgID, gomock.Any()).
			Return(csJSON(http.StatusOK, `[{"id":"rb-1","definition":{"roleId":"role-1"}}]`), nil),
	}
}

func TestConfigSyncCredential_Create(t *testing.T) {
	t.Parallel()

	t.Run("creates the service account, binds the role at cluster scope and issues the key", func(t *testing.T) {
		r := require.New(t)
		mockClient := mock_sdk.NewMockClientInterface(gomock.NewController(t))

		roleCall := mockClient.EXPECT().
			RbacServiceAPIListRoles(gomock.Any(), csTestOrgID, gomock.Any()).
			DoAndReturn(func(_ context.Context, _ string, params *sdk.RbacServiceAPIListRolesParams, _ ...sdk.RequestEditorFn) (*http.Response, error) {
				r.NotNil(params.Type)
				r.Equal("DEFAULT", string(*params.Type))
				return csRolesResponse(
					rolesTestRole("viewer-id", "Viewer", false),
					rolesTestRole("role-1", "Config Sync Operator", false),
				), nil
			})

		saCall := mockClient.EXPECT().
			ServiceAccountsAPICreateServiceAccount(gomock.Any(), csTestOrgID, gomock.Any()).
			DoAndReturn(func(_ context.Context, _ string, body sdk.ServiceAccountsAPICreateServiceAccountJSONRequestBody, _ ...sdk.RequestEditorFn) (*http.Response, error) {
				r.Equal("config-sync-"+csTestClusterID, body.Name)
				r.NotNil(body.Description)
				r.Contains(*body.Description, csTestClusterID)
				return csJSON(http.StatusCreated, `{"id":"sa-1","name":"config-sync-`+csTestClusterID+`"}`), nil
			})

		bindingCall := mockClient.EXPECT().
			RbacServiceAPICreateRoleBindings(gomock.Any(), csTestOrgID, gomock.Any()).
			DoAndReturn(func(_ context.Context, _ string, body sdk.RbacServiceAPICreateRoleBindingsJSONRequestBody, _ ...sdk.RequestEditorFn) (*http.Response, error) {
				r.Len(body, 1)
				r.Equal("role-1", body[0].Definition.RoleId)
				r.Equal("config-sync-"+csTestClusterID, body[0].Name)

				r.NotNil(body[0].Definition.Scopes)
				scopes := *body[0].Definition.Scopes
				r.Len(scopes, 1)
				r.NotNil(scopes[0].Cluster)
				r.Equal(csTestClusterID, scopes[0].Cluster.Id)
				r.Nil(scopes[0].Organization)

				r.NotNil(body[0].Definition.Subjects)
				subjects := *body[0].Definition.Subjects
				r.Len(subjects, 1)
				r.NotNil(subjects[0].ServiceAccount)
				r.Equal("sa-1", subjects[0].ServiceAccount.Id)
				r.Nil(subjects[0].User)
				r.Nil(subjects[0].Group)

				return csJSON(http.StatusOK, `[{"id":"rb-1","definition":{"roleId":"role-1"}}]`), nil
			})

		keyCall := mockClient.EXPECT().
			ServiceAccountsAPICreateServiceAccountKey(gomock.Any(), csTestOrgID, "sa-1", gomock.Any()).
			DoAndReturn(func(_ context.Context, _ string, _ string, body sdk.ServiceAccountsAPICreateServiceAccountKeyJSONRequestBody, _ ...sdk.RequestEditorFn) (*http.Response, error) {
				r.Equal("config-sync-"+csTestClusterID, body.Key.Name)
				r.NotNil(body.Key.Active)
				r.True(*body.Key.Active)
				r.NotNil(body.Key.ExpiresAt, "an unset expires_at must fall back to a computed default, because the API requires a key to expire")
				expectedDefault := time.Now().UTC().Add(365 * 24 * time.Hour)
				r.WithinDuration(expectedDefault, *body.Key.ExpiresAt, time.Minute)
				r.False(body.Key.ExpiresAt.After(time.Now().UTC().Add(366 * 24 * time.Hour)))
				return csJSON(http.StatusCreated, `{"id":"key-1","token":"secret-token","active":true}`), nil
			})

		gomock.InOrder(roleCall, saCall, bindingCall, keyCall)

		resource := resourceConfigSyncCredential()
		data := resource.Data(csState(nil))

		result := resource.CreateContext(context.Background(), data, csProvider(mockClient))

		r.False(result.HasError(), "unexpected diagnostics: %v", result)
		r.Equal("sa-1", data.Id())
		r.Equal("sa-1", data.Get("service_account_id"))
		r.Equal("rb-1", data.Get("role_binding_id"))
		r.Equal("key-1", data.Get("key_id"))
		r.Equal("role-1", data.Get("role_id"))
		r.Equal("secret-token", data.Get("token"))
		r.Equal("config-sync-"+csTestClusterID, data.Get("name"))
		r.Equal(csTestOrgID, data.Get("organization_id"))
		r.NotEmpty(data.Get("expires_at"))
		r.WithinDuration(time.Now().UTC().Add(365*24*time.Hour), mustParseExpiry(t, data.Get("expires_at").(string)), time.Minute, "unset expires_at must record the computed default")
	})

	t.Run("uses the configured name and forwards expires_at", func(t *testing.T) {
		r := require.New(t)
		mockClient := mock_sdk.NewMockClientInterface(gomock.NewController(t))

		mockClient.EXPECT().
			RbacServiceAPIListRoles(gomock.Any(), csTestOrgID, gomock.Any()).
			Return(csRolesResponse(rolesTestRole("role-1", "Config Sync Operator", false)), nil)
		mockClient.EXPECT().
			ServiceAccountsAPICreateServiceAccount(gomock.Any(), csTestOrgID, gomock.Any()).
			DoAndReturn(func(_ context.Context, _ string, body sdk.ServiceAccountsAPICreateServiceAccountJSONRequestBody, _ ...sdk.RequestEditorFn) (*http.Response, error) {
				r.Equal("my-operator", body.Name)
				return csJSON(http.StatusCreated, `{"id":"sa-1"}`), nil
			})
		mockClient.EXPECT().
			RbacServiceAPICreateRoleBindings(gomock.Any(), csTestOrgID, gomock.Any()).
			Return(csJSON(http.StatusOK, `[{"id":"rb-1","definition":{"roleId":"role-1"}}]`), nil)
		mockClient.EXPECT().
			ServiceAccountsAPICreateServiceAccountKey(gomock.Any(), csTestOrgID, "sa-1", gomock.Any()).
			DoAndReturn(func(_ context.Context, _ string, _ string, body sdk.ServiceAccountsAPICreateServiceAccountKeyJSONRequestBody, _ ...sdk.RequestEditorFn) (*http.Response, error) {
				r.Equal("my-operator", body.Key.Name)
				r.NotNil(body.Key.ExpiresAt)
				r.True(body.Key.ExpiresAt.Equal(time.Date(2027, 1, 2, 3, 4, 5, 0, time.UTC)))
				return csJSON(http.StatusCreated, `{"id":"key-1","token":"secret-token","active":true,"expiresAt":"2027-01-02T03:04:05Z"}`), nil
			})

		resource := resourceConfigSyncCredential()
		data := resource.Data(csState(map[string]cty.Value{
			"name":       cty.StringVal("my-operator"),
			"expires_at": cty.StringVal("2027-01-02T03:04:05Z"),
		}))

		result := resource.CreateContext(context.Background(), data, csProvider(mockClient))

		r.False(result.HasError(), "unexpected diagnostics: %v", result)
		r.Equal("2027-01-02T03:04:05Z", data.Get("expires_at"))
	})

	t.Run("a server expiry in another format does not override the configured expires_at", func(t *testing.T) {
		r := require.New(t)
		mockClient := mock_sdk.NewMockClientInterface(gomock.NewController(t))

		mockClient.EXPECT().
			RbacServiceAPIListRoles(gomock.Any(), csTestOrgID, gomock.Any()).
			Return(csRolesResponse(rolesTestRole("role-1", "Config Sync Operator", false)), nil)
		mockClient.EXPECT().
			ServiceAccountsAPICreateServiceAccount(gomock.Any(), csTestOrgID, gomock.Any()).
			Return(csJSON(http.StatusCreated, `{"id":"sa-1"}`), nil)
		mockClient.EXPECT().
			RbacServiceAPICreateRoleBindings(gomock.Any(), csTestOrgID, gomock.Any()).
			Return(csJSON(http.StatusOK, `[{"id":"rb-1","definition":{"roleId":"role-1"}}]`), nil)
		mockClient.EXPECT().
			ServiceAccountsAPICreateServiceAccountKey(gomock.Any(), csTestOrgID, "sa-1", gomock.Any()).
			Return(csJSON(http.StatusCreated, `{"id":"key-1","token":"secret-token","active":true,"expiresAt":"2027-01-02T03:04:05.000Z"}`), nil)

		resource := resourceConfigSyncCredential()
		data := resource.Data(csState(map[string]cty.Value{"expires_at": cty.StringVal("2027-01-02T05:04:05+02:00")}))

		result := resource.CreateContext(context.Background(), data, csProvider(mockClient))

		r.False(result.HasError(), "unexpected diagnostics: %v", result)
		r.Equal("2027-01-02T05:04:05+02:00", data.Get("expires_at"), "the configured value must be kept when it is the same instant")
	})

	t.Run("a missing role fails before anything is created", func(t *testing.T) {
		r := require.New(t)
		mockClient := mock_sdk.NewMockClientInterface(gomock.NewController(t))

		// Only the role lookup is expected: any create call fails the test.
		mockClient.EXPECT().
			RbacServiceAPIListRoles(gomock.Any(), csTestOrgID, gomock.Any()).
			Return(csRolesResponse(rolesTestRole("viewer-id", "Viewer", false)), nil)

		resource := resourceConfigSyncCredential()
		data := resource.Data(csState(nil))

		result := resource.CreateContext(context.Background(), data, csProvider(mockClient))

		r.True(result.HasError())
		r.Contains(result[0].Summary, "Config Sync Operator")
		r.Empty(data.Id())
	})

	t.Run("an ambiguous role name fails before anything is created", func(t *testing.T) {
		r := require.New(t)
		mockClient := mock_sdk.NewMockClientInterface(gomock.NewController(t))

		mockClient.EXPECT().
			RbacServiceAPIListRoles(gomock.Any(), csTestOrgID, gomock.Any()).
			Return(csRolesResponse(
				rolesTestRole("role-1", "Config Sync Operator", false),
				rolesTestRole("role-2", "Config Sync Operator", false),
			), nil)

		resource := resourceConfigSyncCredential()
		data := resource.Data(csState(nil))

		result := resource.CreateContext(context.Background(), data, csProvider(mockClient))

		r.True(result.HasError())
		r.Contains(result[0].Summary, "Config Sync Operator")
		r.Empty(data.Id())
	})

	t.Run("a custom role with the same name as the predefined role is refused", func(t *testing.T) {
		r := require.New(t)
		mockClient := mock_sdk.NewMockClientInterface(gomock.NewController(t))

		// An org admin could create an org-scoped role with the same name; only the predefined (default) role
		// must be bound. Such a custom role is returned with default: false.
		mockClient.EXPECT().
			RbacServiceAPIListRoles(gomock.Any(), csTestOrgID, gomock.Any()).
			Return(csJSON(http.StatusOK, rolesTestPage(`{
				"id": "custom-role-id", "name": "Config Sync Operator", "default": false, "deprecated": false
			}`, "")), nil)
		// No create calls may follow.

		resource := resourceConfigSyncCredential()
		data := resource.Data(csState(nil))

		result := resource.CreateContext(context.Background(), data, csProvider(mockClient))

		r.True(result.HasError())
		r.Contains(result[0].Summary, "not a predefined role")
		r.Empty(data.Id())
	})

	t.Run("the predefined role is accepted alongside an unrelated custom role", func(t *testing.T) {
		r := require.New(t)
		mockClient := mock_sdk.NewMockClientInterface(gomock.NewController(t))

		mockClient.EXPECT().
			RbacServiceAPIListRoles(gomock.Any(), csTestOrgID, gomock.Any()).
			Return(csJSON(http.StatusOK, rolesTestPage(`{
				"id": "custom-role-id", "name": "Config Sync Operator Custom", "default": false
			}, { "id": "role-1", "name": "Config Sync Operator", "default": true }`, "")), nil)
		mockClient.EXPECT().
			ServiceAccountsAPICreateServiceAccount(gomock.Any(), csTestOrgID, gomock.Any()).
			Return(csJSON(http.StatusCreated, `{"id":"sa-1"}`), nil)
		mockClient.EXPECT().
			RbacServiceAPICreateRoleBindings(gomock.Any(), csTestOrgID, gomock.Any()).
			DoAndReturn(func(_ context.Context, _ string, body sdk.RbacServiceAPICreateRoleBindingsJSONRequestBody, _ ...sdk.RequestEditorFn) (*http.Response, error) {
				r.Equal("role-1", body[0].Definition.RoleId)
				return csJSON(http.StatusOK, `[{"id":"rb-1","definition":{"roleId":"role-1"}}]`), nil
			})
		mockClient.EXPECT().
			ServiceAccountsAPICreateServiceAccountKey(gomock.Any(), csTestOrgID, "sa-1", gomock.Any()).
			Return(csJSON(http.StatusCreated, `{"id":"key-1","token":"secret-token","active":true}`), nil)

		resource := resourceConfigSyncCredential()
		data := resource.Data(csState(nil))

		result := resource.CreateContext(context.Background(), data, csProvider(mockClient))

		r.False(result.HasError(), "unexpected diagnostics: %v", result)
		r.Equal("role-1", data.Get("role_id"))
	})

	t.Run("a failing binding keeps the service account recorded so destroy can clean it up", func(t *testing.T) {
		r := require.New(t)
		mockClient := mock_sdk.NewMockClientInterface(gomock.NewController(t))

		mockClient.EXPECT().
			RbacServiceAPIListRoles(gomock.Any(), csTestOrgID, gomock.Any()).
			Return(csRolesResponse(rolesTestRole("role-1", "Config Sync Operator", false)), nil)
		mockClient.EXPECT().
			ServiceAccountsAPICreateServiceAccount(gomock.Any(), csTestOrgID, gomock.Any()).
			Return(csJSON(http.StatusCreated, `{"id":"sa-1"}`), nil)
		mockClient.EXPECT().
			RbacServiceAPICreateRoleBindings(gomock.Any(), csTestOrgID, gomock.Any()).
			Return(csJSON(http.StatusInternalServerError, `{"message":"boom"}`), nil)
		// No key call is expected.

		resource := resourceConfigSyncCredential()
		data := resource.Data(csState(nil))

		result := resource.CreateContext(context.Background(), data, csProvider(mockClient))

		r.True(result.HasError())
		r.Equal("sa-1", data.Id(), "the ID must stay set so the tainted resource is destroyed")
		r.Equal("sa-1", data.Get("service_account_id"))
		r.Empty(data.Get("role_binding_id"))
		r.Empty(data.Get("key_id"))
		r.Empty(data.Get("token"))
	})

	t.Run("a failing key keeps the service account and binding recorded", func(t *testing.T) {
		r := require.New(t)
		mockClient := mock_sdk.NewMockClientInterface(gomock.NewController(t))

		calls := expectCreateUntilBinding(mockClient)
		keyCall := mockClient.EXPECT().
			ServiceAccountsAPICreateServiceAccountKey(gomock.Any(), csTestOrgID, "sa-1", gomock.Any()).
			Return(csJSON(http.StatusBadRequest, `{"message":"expires_at is required"}`), nil)
		gomock.InOrder(append(calls, keyCall)...)

		resource := resourceConfigSyncCredential()
		data := resource.Data(csState(nil))

		result := resource.CreateContext(context.Background(), data, csProvider(mockClient))

		r.True(result.HasError())
		r.Contains(result[0].Summary, "unexpected HTTP status 400", "the credential-bearing response body must not appear in the diagnostic")
		r.Equal("sa-1", data.Id())
		r.Equal("rb-1", data.Get("role_binding_id"))
		r.Empty(data.Get("key_id"))
		r.Empty(data.Get("token"))
	})

	t.Run("a key response without a token is refused but the key stays recorded for revocation", func(t *testing.T) {
		r := require.New(t)
		mockClient := mock_sdk.NewMockClientInterface(gomock.NewController(t))

		calls := expectCreateUntilBinding(mockClient)
		keyCall := mockClient.EXPECT().
			ServiceAccountsAPICreateServiceAccountKey(gomock.Any(), csTestOrgID, "sa-1", gomock.Any()).
			Return(csJSON(http.StatusCreated, `{"id":"key-1","token":"","active":true}`), nil)
		gomock.InOrder(append(calls, keyCall)...)

		resource := resourceConfigSyncCredential()
		data := resource.Data(csState(nil))

		result := resource.CreateContext(context.Background(), data, csProvider(mockClient))

		r.True(result.HasError())
		r.Contains(result[0].Summary, "token")
		r.Equal("key-1", data.Get("key_id"))
		r.Empty(data.Get("token"))
	})
}

func TestConfigSyncCredential_RoleFoundOnSecondPage(t *testing.T) {
	t.Parallel()

	r := require.New(t)
	mockClient := mock_sdk.NewMockClientInterface(gomock.NewController(t))

	next := "next-cursor"
	mockClient.EXPECT().
		RbacServiceAPIListRoles(gomock.Any(), csTestOrgID, gomock.Any()).
		DoAndReturn(func(_ context.Context, _ string, params *sdk.RbacServiceAPIListRolesParams, _ ...sdk.RequestEditorFn) (*http.Response, error) {
			if params.PageCursor == nil {
				return csJSON(http.StatusOK, rolesTestPage(rolesTestRole("viewer-id", "Viewer", false), next)), nil
			}
			r.Equal(next, *params.PageCursor)
			return csJSON(http.StatusOK, rolesTestPage(rolesTestRole("role-1", "Config Sync Operator", false), "")), nil
		}).Times(2)
	mockClient.EXPECT().
		ServiceAccountsAPICreateServiceAccount(gomock.Any(), csTestOrgID, gomock.Any()).
		Return(csJSON(http.StatusCreated, `{"id":"sa-1"}`), nil)
	mockClient.EXPECT().
		RbacServiceAPICreateRoleBindings(gomock.Any(), csTestOrgID, gomock.Any()).
		Return(csJSON(http.StatusOK, `[{"id":"rb-1","definition":{"roleId":"role-1"}}]`), nil)
	mockClient.EXPECT().
		ServiceAccountsAPICreateServiceAccountKey(gomock.Any(), csTestOrgID, "sa-1", gomock.Any()).
		Return(csJSON(http.StatusCreated, `{"id":"key-1","token":"secret-token","active":true}`), nil)

	resource := resourceConfigSyncCredential()
	data := resource.Data(csState(nil))

	result := resource.CreateContext(context.Background(), data, csProvider(mockClient))

	r.False(result.HasError(), "unexpected diagnostics: %v", result)
	r.Equal("role-1", data.Get("role_id"))
}

func TestConfigSyncCredential_Read(t *testing.T) {
	t.Parallel()

	serviceAccountOK := func(mockClient *mock_sdk.MockClientInterface) *gomock.Call {
		return mockClient.EXPECT().
			ServiceAccountsAPIGetServiceAccount(gomock.Any(), csTestOrgID, "sa-1").
			Return(csJSON(http.StatusOK, `{"serviceAccount":{"id":"sa-1","name":"config-sync-`+csTestClusterID+`"}}`), nil)
	}
	bindingOK := func(mockClient *mock_sdk.MockClientInterface) *gomock.Call {
		return mockClient.EXPECT().
			RbacServiceAPIGetRoleBinding(gomock.Any(), csTestOrgID, "rb-1").
			Return(csJSON(http.StatusOK, `{"id":"rb-1","definition":{"roleId":"role-1"}}`), nil)
	}

	t.Run("keeps the state, including the token, when everything still exists", func(t *testing.T) {
		r := require.New(t)
		mockClient := mock_sdk.NewMockClientInterface(gomock.NewController(t))

		keyCall := mockClient.EXPECT().
			ServiceAccountsAPIGetServiceAccountKey(gomock.Any(), csTestOrgID, "sa-1", "key-1").
			Return(csJSON(http.StatusOK, `{"key":{"id":"key-1","name":"n","active":true}}`), nil)
		gomock.InOrder(serviceAccountOK(mockClient), bindingOK(mockClient), keyCall)

		resource := resourceConfigSyncCredential()
		data := resource.Data(csAppliedState())

		result := resource.ReadContext(context.Background(), data, csProvider(mockClient))

		r.False(result.HasError(), "unexpected diagnostics: %v", result)
		r.Equal("sa-1", data.Id())
		r.Equal("secret-token", data.Get("token"))
		r.Equal(true, data.Get("active"))
	})

	t.Run("picks up a key that was deactivated outside Terraform", func(t *testing.T) {
		r := require.New(t)
		mockClient := mock_sdk.NewMockClientInterface(gomock.NewController(t))

		keyCall := mockClient.EXPECT().
			ServiceAccountsAPIGetServiceAccountKey(gomock.Any(), csTestOrgID, "sa-1", "key-1").
			Return(csJSON(http.StatusOK, `{"key":{"id":"key-1","name":"n","active":false}}`), nil)
		gomock.InOrder(serviceAccountOK(mockClient), bindingOK(mockClient), keyCall)

		resource := resourceConfigSyncCredential()
		data := resource.Data(csAppliedState())

		result := resource.ReadContext(context.Background(), data, csProvider(mockClient))

		r.False(result.HasError(), "unexpected diagnostics: %v", result)
		r.Equal(false, data.Get("active"))
		r.Equal("secret-token", data.Get("token"))
	})

	t.Run("a deleted service account surfaces an error without deleting anything else", func(t *testing.T) {
		r := require.New(t)
		mockClient := mock_sdk.NewMockClientInterface(gomock.NewController(t))

		mockClient.EXPECT().
			ServiceAccountsAPIGetServiceAccount(gomock.Any(), csTestOrgID, "sa-1").
			Return(csJSON(http.StatusNotFound, `{"message":"not found"}`), nil)

		resource := resourceConfigSyncCredential()
		data := resource.Data(csAppliedState())

		result := resource.ReadContext(context.Background(), data, csProvider(mockClient))

		r.True(result.HasError())
		r.Equal("sa-1", data.Id(), "a read/refresh must not drop or mutate state")
	})

	t.Run("a deleted role binding errors instead of deleting the key and service account during refresh", func(t *testing.T) {
		r := require.New(t)
		mockClient := mock_sdk.NewMockClientInterface(gomock.NewController(t))

		// Only the two reads are expected: a refresh must never revoke anything.
		bindingGone := mockClient.EXPECT().
			RbacServiceAPIGetRoleBinding(gomock.Any(), csTestOrgID, "rb-1").
			Return(csJSON(http.StatusNotFound, `{"message":"not found"}`), nil)
		gomock.InOrder(serviceAccountOK(mockClient), bindingGone)

		resource := resourceConfigSyncCredential()
		data := resource.Data(csAppliedState())

		result := resource.ReadContext(context.Background(), data, csProvider(mockClient))

		r.True(result.HasError())
		r.Contains(result[0].Summary, "role binding no longer exists")
		r.Contains(result[0].Detail, "apply -replace")
		r.Equal("sa-1", data.Id())
	})

	t.Run("a deleted key errors instead of revoking the surviving binding and service account during refresh", func(t *testing.T) {
		r := require.New(t)
		mockClient := mock_sdk.NewMockClientInterface(gomock.NewController(t))

		keyGone := mockClient.EXPECT().
			ServiceAccountsAPIGetServiceAccountKey(gomock.Any(), csTestOrgID, "sa-1", "key-1").
			Return(csJSON(http.StatusNotFound, `{"message":"not found"}`), nil)
		gomock.InOrder(serviceAccountOK(mockClient), bindingOK(mockClient), keyGone)

		resource := resourceConfigSyncCredential()
		data := resource.Data(csAppliedState())

		result := resource.ReadContext(context.Background(), data, csProvider(mockClient))

		r.True(result.HasError())
		r.Contains(result[0].Summary, "service account key no longer exists")
		r.Equal("sa-1", data.Id())
	})

	t.Run("a deleted role binding errors instead of deleting the key and service account during refresh", func(t *testing.T) {
		r := require.New(t)
		mockClient := mock_sdk.NewMockClientInterface(gomock.NewController(t))

		// Only the two reads are expected: a refresh must never revoke anything.
		bindingGone := mockClient.EXPECT().
			RbacServiceAPIGetRoleBinding(gomock.Any(), csTestOrgID, "rb-1").
			Return(csJSON(http.StatusNotFound, `{"message":"not found"}`), nil)
		gomock.InOrder(serviceAccountOK(mockClient), bindingGone)

		resource := resourceConfigSyncCredential()
		data := resource.Data(csAppliedState())

		result := resource.ReadContext(context.Background(), data, csProvider(mockClient))

		r.True(result.HasError())
		r.Contains(result[0].Summary, "role binding no longer exists")
		r.Contains(result[0].Detail, "apply -replace")
		r.Equal("sa-1", data.Id())
	})

	t.Run("a deleted role binding errors instead of deleting the key and service account during refresh", func(t *testing.T) {
		r := require.New(t)
		mockClient := mock_sdk.NewMockClientInterface(gomock.NewController(t))

		// Only the two reads are expected: a refresh must never revoke anything.
		bindingGone := mockClient.EXPECT().
			RbacServiceAPIGetRoleBinding(gomock.Any(), csTestOrgID, "rb-1").
			Return(csJSON(http.StatusNotFound, `{"message":"not found"}`), nil)
		gomock.InOrder(serviceAccountOK(mockClient), bindingGone)

		resource := resourceConfigSyncCredential()
		data := resource.Data(csAppliedState())

		result := resource.ReadContext(context.Background(), data, csProvider(mockClient))

		r.True(result.HasError())
		r.Contains(result[0].Summary, "role binding no longer exists")
		r.Contains(result[0].Detail, "apply -replace")
		r.Equal("sa-1", data.Id())
	})

	t.Run("a 200 with an unreadable key body is an error, not a panic", func(t *testing.T) {
		r := require.New(t)
		mockClient := mock_sdk.NewMockClientInterface(gomock.NewController(t))

		// The body is not JSON the client can decode, so the parsed key is nil.
		keyCall := mockClient.EXPECT().
			ServiceAccountsAPIGetServiceAccountKey(gomock.Any(), csTestOrgID, "sa-1", "key-1").
			Return(&http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(bytes.NewReader([]byte("not json"))),
				Header:     map[string][]string{"Content-Type": {"text/plain"}},
			}, nil)
		gomock.InOrder(serviceAccountOK(mockClient), bindingOK(mockClient), keyCall)

		resource := resourceConfigSyncCredential()
		data := resource.Data(csAppliedState())

		var result diag.Diagnostics
		r.NotPanics(func() {
			result = resource.ReadContext(context.Background(), data, csProvider(mockClient))
		})

		r.True(result.HasError())
		r.Contains(result[0].Summary, "service account key")
		r.Equal("sa-1", data.Id(), "an unreadable response must not drop the resource from state")
	})

	t.Run("a server-side expiry that is the same instant in another format does not change the state", func(t *testing.T) {
		r := require.New(t)
		mockClient := mock_sdk.NewMockClientInterface(gomock.NewController(t))

		// The configured value uses a +02:00 offset; the server returns the same instant in UTC with fractional
		// seconds. Normalising to UTC would turn the ForceNew argument into a diff.
		keyCall := mockClient.EXPECT().
			ServiceAccountsAPIGetServiceAccountKey(gomock.Any(), csTestOrgID, "sa-1", "key-1").
			Return(csJSON(http.StatusOK, `{"key":{"id":"key-1","name":"n","active":true,"expiresAt":"2027-01-02T03:04:05.000Z"}}`), nil)
		gomock.InOrder(serviceAccountOK(mockClient), bindingOK(mockClient), keyCall)

		state := csAppliedState()
		state.Attributes["expires_at"] = "2027-01-02T05:04:05+02:00"

		resource := resourceConfigSyncCredential()
		data := resource.Data(state)

		result := resource.ReadContext(context.Background(), data, csProvider(mockClient))

		r.False(result.HasError(), "unexpected diagnostics: %v", result)
		r.Equal("2027-01-02T05:04:05+02:00", data.Get("expires_at"))
	})

	t.Run("a different server-side expiry is recorded", func(t *testing.T) {
		r := require.New(t)
		mockClient := mock_sdk.NewMockClientInterface(gomock.NewController(t))

		keyCall := mockClient.EXPECT().
			ServiceAccountsAPIGetServiceAccountKey(gomock.Any(), csTestOrgID, "sa-1", "key-1").
			Return(csJSON(http.StatusOK, `{"key":{"id":"key-1","name":"n","active":true,"expiresAt":"2028-05-06T07:08:09Z"}}`), nil)
		gomock.InOrder(serviceAccountOK(mockClient), bindingOK(mockClient), keyCall)

		state := csAppliedState()
		state.Attributes["expires_at"] = "2027-01-02T03:04:05Z"

		resource := resourceConfigSyncCredential()
		data := resource.Data(state)

		result := resource.ReadContext(context.Background(), data, csProvider(mockClient))

		r.False(result.HasError(), "unexpected diagnostics: %v", result)
		r.Equal("2028-05-06T07:08:09Z", data.Get("expires_at"))
	})

	t.Run("a server error is returned and the state is kept", func(t *testing.T) {
		r := require.New(t)
		mockClient := mock_sdk.NewMockClientInterface(gomock.NewController(t))

		mockClient.EXPECT().
			ServiceAccountsAPIGetServiceAccount(gomock.Any(), csTestOrgID, "sa-1").
			Return(csJSON(http.StatusInternalServerError, `{"message":"boom"}`), nil)

		resource := resourceConfigSyncCredential()
		data := resource.Data(csAppliedState())

		result := resource.ReadContext(context.Background(), data, csProvider(mockClient))

		r.True(result.HasError())
		r.Equal("sa-1", data.Id())
	})
}

func mustParseExpiry(t *testing.T, s string) time.Time {
	t.Helper()
	parsed, err := time.Parse(time.RFC3339, s)
	require.NoError(t, err)
	return parsed
}

func TestConfigSyncCredential_KeyResponseBodyIsNeverInDiagnostics(t *testing.T) {
	t.Parallel()

	r := require.New(t)
	mockClient := mock_sdk.NewMockClientInterface(gomock.NewController(t))

	calls := expectCreateUntilBinding(mockClient)
	keyCall := mockClient.EXPECT().
		ServiceAccountsAPICreateServiceAccountKey(gomock.Any(), csTestOrgID, "sa-1", gomock.Any()).
		Return(csJSON(http.StatusBadRequest, `{"id":"key-1","token":"SECRET-THAT-MUST-NOT-LEAK"}`), nil)
	gomock.InOrder(append(calls, keyCall)...)

	resource := resourceConfigSyncCredential()
	data := resource.Data(csState(nil))

	result := resource.CreateContext(context.Background(), data, csProvider(mockClient))

	r.True(result.HasError())
	r.NotContains(result[0].Summary, "SECRET-THAT-MUST-NOT-LEAK", "the create-key response body may contain the secret and must never reach the diagnostic")
}

func TestConfigSyncCredential_CreateEmptyBindingID(t *testing.T) {
	t.Parallel()

	r := require.New(t)
	mockClient := mock_sdk.NewMockClientInterface(gomock.NewController(t))

	roleCall := mockClient.EXPECT().
		RbacServiceAPIListRoles(gomock.Any(), csTestOrgID, gomock.Any()).
		Return(csRolesResponse(rolesTestRole("role-1", "Config Sync Operator", false)), nil)
	saCall := mockClient.EXPECT().
		ServiceAccountsAPICreateServiceAccount(gomock.Any(), csTestOrgID, gomock.Any()).
		Return(csJSON(http.StatusCreated, `{"id":"sa-1"}`), nil)
	bindingCall := mockClient.EXPECT().
		RbacServiceAPICreateRoleBindings(gomock.Any(), csTestOrgID, gomock.Any()).
		Return(csJSON(http.StatusOK, `[{"id":"","definition":{"roleId":"role-1"}}]`), nil)
	gomock.InOrder(roleCall, saCall, bindingCall)
	// No key call: an empty binding ID can never be revoked correctly later, so Create must stop.

	resource := resourceConfigSyncCredential()
	data := resource.Data(csState(nil))

	result := resource.CreateContext(context.Background(), data, csProvider(mockClient))

	r.True(result.HasError())
	r.Empty(data.Get("role_binding_id"))
}

func TestConfigSyncCredential_Update(t *testing.T) {
	t.Parallel()

	r := require.New(t)
	mockClient := mock_sdk.NewMockClientInterface(gomock.NewController(t))

	// Only the key update is expected: no other call may happen.
	mockClient.EXPECT().
		ServiceAccountsAPIUpdateServiceAccountKey(gomock.Any(), csTestOrgID, "sa-1", "key-1", gomock.Any()).
		DoAndReturn(func(_ context.Context, _ string, _ string, _ string, body sdk.ServiceAccountsAPIUpdateServiceAccountKeyJSONRequestBody, _ ...sdk.RequestEditorFn) (*http.Response, error) {
			r.False(body.Active)
			return csJSON(http.StatusOK, `{"key":{"id":"key-1","active":false}}`), nil
		})

	state := csAppliedState()
	state.Attributes["active"] = "false"

	resource := resourceConfigSyncCredential()
	data := resource.Data(state)

	result := resource.UpdateContext(context.Background(), data, csProvider(mockClient))

	r.False(result.HasError(), "unexpected diagnostics: %v", result)
	r.Equal("secret-token", data.Get("token"))
}

func expectKeyList(mockClient *mock_sdk.MockClientInterface) *gomock.Call {
	return mockClient.EXPECT().
		ServiceAccountsAPIListServiceAccountKeys(gomock.Any(), csTestOrgID, "sa-1", gomock.Any()).
		Return(csJSON(http.StatusOK, `{"keys":[{"id":"key-1","active":true}]}`), nil)
}

func TestConfigSyncCredential_Delete(t *testing.T) {
	t.Parallel()

	t.Run("revokes the key, then removes the binding, then the service account", func(t *testing.T) {
		r := require.New(t)
		mockClient := mock_sdk.NewMockClientInterface(gomock.NewController(t))

		keyListCall := expectKeyList(mockClient)
		keyCall := mockClient.EXPECT().
			ServiceAccountsAPIDeleteServiceAccountKey(gomock.Any(), csTestOrgID, "sa-1", "key-1").
			Return(csNoContent(), nil)
		bindingCall := mockClient.EXPECT().
			RbacServiceAPIDeleteRoleBinding(gomock.Any(), csTestOrgID, "rb-1").
			Return(csJSON(http.StatusOK, `{}`), nil)
		saCall := mockClient.EXPECT().
			ServiceAccountsAPIDeleteServiceAccount(gomock.Any(), csTestOrgID, "sa-1").
			Return(csNoContent(), nil)
		gomock.InOrder(keyListCall, keyCall, bindingCall, saCall)

		resource := resourceConfigSyncCredential()
		data := resource.Data(csAppliedState())

		result := resource.DeleteContext(context.Background(), data, csProvider(mockClient))

		r.False(result.HasError(), "unexpected diagnostics: %v", result)
		r.Empty(data.Id())
	})

	t.Run("keys on a second page are revoked too", func(t *testing.T) {
		r := require.New(t)
		mockClient := mock_sdk.NewMockClientInterface(gomock.NewController(t))

		next := "next-cursor"
		listCall := mockClient.EXPECT().
			ServiceAccountsAPIListServiceAccountKeys(gomock.Any(), csTestOrgID, "sa-1", gomock.Any()).
			DoAndReturn(func(_ context.Context, _ string, _ string, params *sdk.ServiceAccountsAPIListServiceAccountKeysParams, _ ...sdk.RequestEditorFn) (*http.Response, error) {
				if params.PageCursor == nil {
					return csJSON(http.StatusOK, `{"keys":[{"id":"key-1","active":true}],"nextPage":{"cursor":"next-cursor"}}`), nil
				}
				r.Equal(next, *params.PageCursor)
				return csJSON(http.StatusOK, `{"keys":[{"id":"key-page-2","active":true}]}`), nil
			}).Times(2)

		deleteOne := mockClient.EXPECT().
			ServiceAccountsAPIDeleteServiceAccountKey(gomock.Any(), csTestOrgID, "sa-1", "key-1").
			Return(csNoContent(), nil)
		deleteTwo := mockClient.EXPECT().
			ServiceAccountsAPIDeleteServiceAccountKey(gomock.Any(), csTestOrgID, "sa-1", "key-page-2").
			Return(csNoContent(), nil)
		deleteBinding := mockClient.EXPECT().
			RbacServiceAPIDeleteRoleBinding(gomock.Any(), csTestOrgID, "rb-1").
			Return(csJSON(http.StatusOK, `{}`), nil)
		deleteSA := mockClient.EXPECT().
			ServiceAccountsAPIDeleteServiceAccount(gomock.Any(), csTestOrgID, "sa-1").
			Return(csNoContent(), nil)
		gomock.InOrder(listCall, deleteOne, deleteTwo, deleteBinding, deleteSA)

		resource := resourceConfigSyncCredential()
		data := resource.Data(csAppliedState())

		result := resource.DeleteContext(context.Background(), data, csProvider(mockClient))

		r.False(result.HasError(), "unexpected diagnostics: %v", result)
		r.Empty(data.Id())
	})

	t.Run("delete accepts a 200 success as documented in the generated client", func(t *testing.T) {
		r := require.New(t)
		mockClient := mock_sdk.NewMockClientInterface(gomock.NewController(t))

		keyListCall := expectKeyList(mockClient)
		keyCall := mockClient.EXPECT().
			ServiceAccountsAPIDeleteServiceAccountKey(gomock.Any(), csTestOrgID, "sa-1", "key-1").
			Return(csJSON(http.StatusOK, `{"id":"key-1","active":false}`), nil)
		bindingCall := mockClient.EXPECT().
			RbacServiceAPIDeleteRoleBinding(gomock.Any(), csTestOrgID, "rb-1").
			Return(csJSON(http.StatusOK, `{}`), nil)
		saCall := mockClient.EXPECT().
			ServiceAccountsAPIDeleteServiceAccount(gomock.Any(), csTestOrgID, "sa-1").
			Return(csJSON(http.StatusOK, `{}`), nil)
		gomock.InOrder(keyListCall, keyCall, bindingCall, saCall)

		resource := resourceConfigSyncCredential()
		data := resource.Data(csAppliedState())

		result := resource.DeleteContext(context.Background(), data, csProvider(mockClient))

		r.False(result.HasError(), "unexpected diagnostics: %v", result)
		r.Empty(data.Id())
	})

	t.Run("objects that are already gone do not fail the delete", func(t *testing.T) {
		r := require.New(t)
		mockClient := mock_sdk.NewMockClientInterface(gomock.NewController(t))

		keyListCall := expectKeyList(mockClient)
		keyCall := mockClient.EXPECT().
			ServiceAccountsAPIDeleteServiceAccountKey(gomock.Any(), csTestOrgID, "sa-1", "key-1").
			Return(&http.Response{StatusCode: http.StatusNotFound, Body: io.NopCloser(bytes.NewReader(nil))}, nil)
		bindingCall := mockClient.EXPECT().
			RbacServiceAPIDeleteRoleBinding(gomock.Any(), csTestOrgID, "rb-1").
			Return(csJSON(http.StatusNotFound, `{"message":"not found"}`), nil)
		saCall := mockClient.EXPECT().
			ServiceAccountsAPIDeleteServiceAccount(gomock.Any(), csTestOrgID, "sa-1").
			Return(&http.Response{StatusCode: http.StatusNotFound, Body: io.NopCloser(bytes.NewReader(nil))}, nil)
		gomock.InOrder(keyListCall, keyCall, bindingCall, saCall)

		resource := resourceConfigSyncCredential()
		data := resource.Data(csAppliedState())

		result := resource.DeleteContext(context.Background(), data, csProvider(mockClient))

		r.False(result.HasError(), "unexpected diagnostics: %v", result)
		r.Empty(data.Id())
	})

	t.Run("a failing key revocation stops the delete and keeps the resource in state", func(t *testing.T) {
		r := require.New(t)
		mockClient := mock_sdk.NewMockClientInterface(gomock.NewController(t))

		// Neither the binding nor the service account may be touched while the key is still live.
		expectKeyList(mockClient)
		mockClient.EXPECT().
			ServiceAccountsAPIDeleteServiceAccountKey(gomock.Any(), csTestOrgID, "sa-1", "key-1").
			Return(&http.Response{StatusCode: http.StatusInternalServerError, Body: io.NopCloser(bytes.NewReader([]byte("boom")))}, nil)

		resource := resourceConfigSyncCredential()
		data := resource.Data(csAppliedState())

		result := resource.DeleteContext(context.Background(), data, csProvider(mockClient))

		r.True(result.HasError())
		r.Contains(result[0].Summary, "boom", "the API error body must still be readable in the message")
		r.Equal("sa-1", data.Id())
	})

	t.Run("a key created by an API retry, which is not the one recorded in state, is also revoked", func(t *testing.T) {
		r := require.New(t)
		mockClient := mock_sdk.NewMockClientInterface(gomock.NewController(t))

		// A retried POST can create a key whose ID was never seen by this provider. Deleting only the recorded
		// key would leave a live, unrecorded credential behind.
		mockClient.EXPECT().
			ServiceAccountsAPIListServiceAccountKeys(gomock.Any(), csTestOrgID, "sa-1", gomock.Any()).
			Return(csJSON(http.StatusOK, `{"keys":[{"id":"key-1","active":true},{"id":"key-duplicate","active":true}]}`), nil)

		keyCall := mockClient.EXPECT().
			ServiceAccountsAPIDeleteServiceAccountKey(gomock.Any(), csTestOrgID, "sa-1", "key-1").
			Return(csNoContent(), nil)
		duplicateCall := mockClient.EXPECT().
			ServiceAccountsAPIDeleteServiceAccountKey(gomock.Any(), csTestOrgID, "sa-1", "key-duplicate").
			Return(csNoContent(), nil)
		bindingCall := mockClient.EXPECT().
			RbacServiceAPIDeleteRoleBinding(gomock.Any(), csTestOrgID, "rb-1").
			Return(csJSON(http.StatusOK, `{}`), nil)
		saCall := mockClient.EXPECT().
			ServiceAccountsAPIDeleteServiceAccount(gomock.Any(), csTestOrgID, "sa-1").
			Return(csNoContent(), nil)
		gomock.InOrder(keyCall, duplicateCall, bindingCall, saCall)

		resource := resourceConfigSyncCredential()
		data := resource.Data(csAppliedState())

		result := resource.DeleteContext(context.Background(), data, csProvider(mockClient))

		r.False(result.HasError(), "unexpected diagnostics: %v", result)
		r.Empty(data.Id())
	})

	t.Run("delete tolerates a service account that no longer exists while listing keys", func(t *testing.T) {
		r := require.New(t)
		mockClient := mock_sdk.NewMockClientInterface(gomock.NewController(t))

		mockClient.EXPECT().
			ServiceAccountsAPIListServiceAccountKeys(gomock.Any(), csTestOrgID, "sa-1", gomock.Any()).
			Return(csJSON(http.StatusNotFound, `{"message":"not found"}`), nil)
		bindingCall := mockClient.EXPECT().
			RbacServiceAPIDeleteRoleBinding(gomock.Any(), csTestOrgID, "rb-1").
			Return(csJSON(http.StatusNotFound, `{"message":"not found"}`), nil)
		saCall := mockClient.EXPECT().
			ServiceAccountsAPIDeleteServiceAccount(gomock.Any(), csTestOrgID, "sa-1").
			Return(&http.Response{StatusCode: http.StatusNotFound, Body: io.NopCloser(bytes.NewReader(nil))}, nil)
		gomock.InOrder(bindingCall, saCall)

		resource := resourceConfigSyncCredential()
		data := resource.Data(csAppliedState())

		result := resource.DeleteContext(context.Background(), data, csProvider(mockClient))

		r.False(result.HasError(), "unexpected diagnostics: %v", result)
		r.Empty(data.Id())
	})

	t.Run("listing keys fails the delete instead of revoking only the recorded key", func(t *testing.T) {
		r := require.New(t)
		mockClient := mock_sdk.NewMockClientInterface(gomock.NewController(t))

		mockClient.EXPECT().
			ServiceAccountsAPIListServiceAccountKeys(gomock.Any(), csTestOrgID, "sa-1", gomock.Any()).
			Return(csJSON(http.StatusInternalServerError, `{"message":"boom"}`), nil)
		// No deletes are allowed to happen: if the full key set cannot be listed, revoking only one of them
		// could leave an unrecorded live credential.

		resource := resourceConfigSyncCredential()
		data := resource.Data(csAppliedState())

		result := resource.DeleteContext(context.Background(), data, csProvider(mockClient))

		r.True(result.HasError())
		r.Equal("sa-1", data.Id())
	})

	t.Run("a partially created resource only removes what exists", func(t *testing.T) {
		r := require.New(t)
		mockClient := mock_sdk.NewMockClientInterface(gomock.NewController(t))

		// Only the service account was created: no key and no binding calls are expected.
		expectKeyList(mockClient).Return(csJSON(http.StatusOK, `{"keys":[]}`), nil)
		mockClient.EXPECT().
			ServiceAccountsAPIDeleteServiceAccount(gomock.Any(), csTestOrgID, "sa-1").
			Return(csNoContent(), nil)

		state := csState(map[string]cty.Value{"service_account_id": cty.StringVal("sa-1")})
		state.ID = "sa-1"

		resource := resourceConfigSyncCredential()
		data := resource.Data(state)

		result := resource.DeleteContext(context.Background(), data, csProvider(mockClient))

		r.False(result.HasError(), "unexpected diagnostics: %v", result)
		r.Empty(data.Id())
	})
}

func TestConfigSyncCredential_PlanValidation(t *testing.T) {
	t.Parallel()

	t.Run("a past expires_at fails in the plan, before anything is created", func(t *testing.T) {
		r := require.New(t)

		_, err := resourceConfigSyncCredential().Diff(context.Background(), nil,
			csResourceConfig(map[string]cty.Value{
				"cluster_id":      cty.StringVal(csTestClusterID),
				"organization_id": cty.StringVal(csTestOrgID),
				"active":          cty.BoolVal(true),
				"expires_at":      cty.StringVal("2000-01-01T00:00:00Z"),
			}), nil)
		r.ErrorContains(err, "must be in the future")
	})

	t.Run("an expiry more than 366 days ahead fails in the plan", func(t *testing.T) {
		r := require.New(t)

		_, err := resourceConfigSyncCredential().Diff(context.Background(), nil,
			csResourceConfig(map[string]cty.Value{
				"cluster_id":      cty.StringVal(csTestClusterID),
				"organization_id": cty.StringVal(csTestOrgID),
				"active":          cty.BoolVal(true),
				"expires_at":      cty.StringVal("2999-01-01T00:00:00Z"),
			}), nil)
		r.ErrorContains(err, "366 days")
	})

	t.Run("a computed expiry in state must not fail the plan when the config omits expires_at", func(t *testing.T) {
		r := require.New(t)

		state := csAppliedState()
		state.Attributes["expires_at"] = "2000-01-01T00:00:00Z"

		config := csResourceConfig(map[string]cty.Value{
			"cluster_id":      cty.StringVal(csTestClusterID),
			"organization_id": cty.StringVal(csTestOrgID),
			"active":          cty.BoolVal(true),
		})
		_, err := resourceConfigSyncCredential().Diff(context.Background(), state, config, nil)

		r.NoError(err, "the user omitted expires_at: a computed state value cannot fail their plan")
	})

	t.Run("an invalid apply-time expiry is rejected before creating the service account", func(t *testing.T) {
		r := require.New(t)
		mockClient := mock_sdk.NewMockClientInterface(gomock.NewController(t))

		// No calls are expected, including listRoles: the value is resolvable only at apply time and must be
		// validated again then, not only in CustomizeDiff.
		resource := resourceConfigSyncCredential()
		data := resource.Data(csState(map[string]cty.Value{
			"expires_at": cty.StringVal("2999-01-01T00:00:00Z"),
		}))

		result := resource.CreateContext(context.Background(), data, csProvider(mockClient))

		r.True(result.HasError())
		r.Contains(result[0].Summary, "366 days")
		r.Empty(data.Id())
	})

	t.Run("an unknown expires_at skips the check because the value is resolved only at apply time", func(t *testing.T) {
		r := require.New(t)

		diff, err := resourceConfigSyncCredential().Diff(context.Background(), nil,
			csResourceConfig(map[string]cty.Value{
				"cluster_id":      cty.StringVal(csTestClusterID),
				"organization_id": cty.StringVal(csTestOrgID),
				"active":          cty.BoolVal(true),
				"expires_at":      cty.UnknownVal(cty.String),
			}), nil)
		r.NoError(err)
		r.NotNil(diff)
	})
}

func TestConfigSyncCredential_Schema(t *testing.T) {
	t.Parallel()

	schema := resourceConfigSyncCredential().Schema

	t.Run("the token is sensitive and computed", func(t *testing.T) {
		r := require.New(t)

		r.True(schema["token"].Sensitive)
		r.True(schema["token"].Computed)
		r.False(schema["token"].Optional)
	})

	t.Run("only active is updatable in place", func(t *testing.T) {
		r := require.New(t)

		r.True(schema["cluster_id"].ForceNew)
		r.True(schema["organization_id"].ForceNew)
		r.True(schema["name"].ForceNew)
		r.True(schema["expires_at"].ForceNew)
		r.False(schema["active"].ForceNew)
	})

	t.Run("expires_at that is the same instant in another format does not force a replacement at plan time", func(t *testing.T) {
		r := require.New(t)

		schema := resourceConfigSyncCredential().Schema["expires_at"]

		// The server returns the configured instant in another offset, or drops the fractional seconds.
		r.True(schema.DiffSuppressFunc("expires_at", "2027-01-02T05:04:05+02:00", "2027-01-02T03:04:05Z", nil),
			"different notation for the same instant must be suppressed")
		r.True(schema.DiffSuppressFunc("expires_at", "2027-01-02T03:04:05.5Z", "2027-01-02T03:04:05Z", nil),
			"a server that drops fractional seconds must not cause a perpetual replacement loop")

		r.False(schema.DiffSuppressFunc("expires_at", "2027-01-02T05:04:05+02:00", "2028-01-03T06:04:06Z", nil),
			"a different instant is a real change")
		r.False(schema.DiffSuppressFunc("expires_at", "", "2028-01-03T06:04:06Z", nil),
			"an unset config gaining a value is a real change")
	})

	t.Run("the cluster ID is required and must be a UUID", func(t *testing.T) {
		r := require.New(t)

		r.True(schema["cluster_id"].Required)

		var diags diag.Diagnostics
		diags = schema["cluster_id"].ValidateDiagFunc("not-a-uuid", cty.Path{})
		r.True(diags.HasError())
		diags = schema["cluster_id"].ValidateDiagFunc(csTestClusterID, cty.Path{})
		r.False(diags.HasError())
	})

	t.Run("expires_at is optional and accepts RFC3339 or empty", func(t *testing.T) {
		r := require.New(t)

		r.True(schema["expires_at"].Optional)
		r.True(schema["expires_at"].Computed, "the server value must not force a replacement when unset")

		r.True(schema["expires_at"].ValidateDiagFunc("tomorrow", cty.Path{}).HasError())
		r.False(schema["expires_at"].ValidateDiagFunc("2027-01-02T03:04:05Z", cty.Path{}).HasError())
	})

	t.Run("the resource is not marked experimental and documents the revocation", func(t *testing.T) {
		r := require.New(t)

		description := resourceConfigSyncCredential().Description
		r.NotContains(description, "EXPERIMENTAL")
		r.Contains(description, "Config Sync Operator")
	})
}
