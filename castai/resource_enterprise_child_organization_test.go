package castai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"testing"
	"time"

	"github.com/golang/mock/gomock"
	"github.com/google/uuid"
	"github.com/hashicorp/go-cty/cty"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	"github.com/samber/lo"
	"github.com/stretchr/testify/require"

	"github.com/castai/terraform-provider-castai/castai/sdk"
	mock_sdk "github.com/castai/terraform-provider-castai/castai/sdk/mock"
	"github.com/castai/terraform-provider-castai/castai/sdk/organization_management"
	mockOrganizationManagement "github.com/castai/terraform-provider-castai/castai/sdk/organization_management/mock"
)

func childOrgResourceData(t *testing.T, enterpriseID, name, id string) *schema.ResourceData {
	t.Helper()
	data := schema.TestResourceDataRaw(t, resourceEnterpriseChildOrganization().Schema, map[string]any{
		FieldEnterpriseChildOrgEnterpriseID: enterpriseID,
		FieldEnterpriseChildOrgName:         name,
	})
	data.SetId(id)
	return data
}

func childOrgOrganization(id, parentID, name string) *sdk.CastaiUsersV1beta1Organization {
	return &sdk.CastaiUsersV1beta1Organization{
		Id:          lo.ToPtr(id),
		Name:        name,
		ParentId:    lo.ToPtr(parentID),
		CreatedAt:   lo.ToPtr(time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)),
		BillingType: lo.ToPtr("usage"),
		Metadata: &sdk.CastaiUsersV1beta1OrganizationMetadata{
			ParentOrganizationId: lo.ToPtr(parentID),
			PartnerTenantId:      lo.ToPtr("tenant-1"),
		},
	}
}

// childOrgRawResponse builds the raw HTTP response the generated parsers consume.
// A nil org produces an empty body, as for 404 and error responses.
func childOrgRawResponse(t *testing.T, status int, org *sdk.CastaiUsersV1beta1Organization) *http.Response {
	t.Helper()
	header := http.Header{}
	var body []byte
	if org != nil {
		var err error
		body, err = json.Marshal(org)
		require.NoError(t, err)
		header.Set("Content-Type", "application/json")
	}
	return &http.Response{
		StatusCode: status,
		Status:     http.StatusText(status),
		Header:     header,
		Body:       io.NopCloser(bytes.NewReader(body)),
	}
}

// editorHeaders runs the request editors on an empty request and returns the headers they set.
func editorHeaders(t *testing.T, editors []sdk.RequestEditorFn) http.Header {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, "http://localhost", nil)
	require.NoError(t, err)
	for _, edit := range editors {
		require.NoError(t, edit(context.Background(), req))
	}
	return req.Header
}

func TestEnterpriseChildOrganizationCreateAndRead(t *testing.T) {
	t.Parallel()

	t.Run("create sets id and read populates name and create_time", func(t *testing.T) {
		t.Parallel()
		r := require.New(t)
		orgMgmt := mockOrganizationManagement.NewMockClientWithResponsesInterface(gomock.NewController(t))
		api := mock_sdk.NewMockClientWithResponsesInterface(gomock.NewController(t))
		enterpriseID := uuid.NewString()
		childID := uuid.NewString()

		orgMgmt.EXPECT().
			EnterpriseAPICreateChildOrganizationWithResponse(gomock.Any(), enterpriseID, organization_management.CreateChildOrganizationRequestChildOrganization{Name: "team-a"}).
			Return(&organization_management.EnterpriseAPICreateChildOrganizationResponse{
				HTTPResponse: &http.Response{StatusCode: http.StatusOK},
				JSON200:      &organization_management.CreateChildOrganizationResponse{OrganizationId: lo.ToPtr(childID)},
			}, nil)
		api.EXPECT().
			UsersAPIGetOrganization(gomock.Any(), childID, gomock.Any()).
			Return(childOrgRawResponse(t, http.StatusOK, childOrgOrganization(childID, enterpriseID, "team-a")), nil)

		data := childOrgResourceData(t, enterpriseID, "team-a", "")
		provider := &ProviderConfig{api: api, organizationManagementClient: orgMgmt}
		diags := resourceEnterpriseChildOrganization().CreateContext(context.Background(), data, provider)

		r.False(diags.HasError(), diags)
		r.Equal(childID, data.Id())
		r.Equal("team-a", data.Get(FieldEnterpriseChildOrgName))
		r.Equal("2026-01-02T03:04:05Z", data.Get(FieldEnterpriseChildOrgCreateTime))
	})

	t.Run("create API error is returned", func(t *testing.T) {
		t.Parallel()
		r := require.New(t)
		orgMgmt := mockOrganizationManagement.NewMockClientWithResponsesInterface(gomock.NewController(t))
		enterpriseID := uuid.NewString()

		orgMgmt.EXPECT().
			EnterpriseAPICreateChildOrganizationWithResponse(gomock.Any(), enterpriseID, gomock.Any()).
			Return(nil, errors.New("network error"))

		data := childOrgResourceData(t, enterpriseID, "team-a", "")
		provider := &ProviderConfig{organizationManagementClient: orgMgmt}
		diags := resourceEnterpriseChildOrganization().CreateContext(context.Background(), data, provider)

		r.True(diags.HasError())
		r.Contains(diags[0].Summary, "network error")
	})
}

func TestEnterpriseChildOrganizationRead(t *testing.T) {
	t.Parallel()

	t.Run("sends the child ID in X-castai-organization-id", func(t *testing.T) {
		t.Parallel()
		r := require.New(t)
		api := mock_sdk.NewMockClientWithResponsesInterface(gomock.NewController(t))
		enterpriseID := uuid.NewString()
		childID := uuid.NewString()

		api.EXPECT().
			UsersAPIGetOrganization(gomock.Any(), childID, gomock.Any()).
			DoAndReturn(func(_ context.Context, _ string, editors ...sdk.RequestEditorFn) (*http.Response, error) {
				r.Equal(childID, editorHeaders(t, editors).Get(headerCastaiOrganizationID))
				return childOrgRawResponse(t, http.StatusOK, childOrgOrganization(childID, enterpriseID, "team-a")), nil
			})

		data := childOrgResourceData(t, enterpriseID, "team-a", childID)
		provider := &ProviderConfig{api: api}
		diags := resourceEnterpriseChildOrganization().ReadContext(context.Background(), data, provider)

		r.False(diags.HasError(), diags)
	})

	t.Run("404 removes the resource from state", func(t *testing.T) {
		t.Parallel()
		r := require.New(t)
		api := mock_sdk.NewMockClientWithResponsesInterface(gomock.NewController(t))
		childID := uuid.NewString()

		api.EXPECT().
			UsersAPIGetOrganization(gomock.Any(), childID, gomock.Any()).
			Return(childOrgRawResponse(t, http.StatusNotFound, nil), nil)

		data := childOrgResourceData(t, uuid.NewString(), "team-a", childID)
		provider := &ProviderConfig{api: api}
		diags := resourceEnterpriseChildOrganization().ReadContext(context.Background(), data, provider)

		r.False(diags.HasError(), diags)
		r.Empty(data.Id())
	})

	t.Run("parentId different from enterprise_id is an error", func(t *testing.T) {
		t.Parallel()
		r := require.New(t)
		api := mock_sdk.NewMockClientWithResponsesInterface(gomock.NewController(t))
		childID := uuid.NewString()

		api.EXPECT().
			UsersAPIGetOrganization(gomock.Any(), childID, gomock.Any()).
			Return(childOrgRawResponse(t, http.StatusOK, childOrgOrganization(childID, uuid.NewString(), "team-a")), nil)

		data := childOrgResourceData(t, uuid.NewString(), "team-a", childID)
		provider := &ProviderConfig{api: api}
		diags := resourceEnterpriseChildOrganization().ReadContext(context.Background(), data, provider)

		r.True(diags.HasError())
		r.Contains(diags[0].Summary, "is not a child of enterprise")
	})

	t.Run("GET 400 is returned as an error", func(t *testing.T) {
		t.Parallel()
		r := require.New(t)
		api := mock_sdk.NewMockClientWithResponsesInterface(gomock.NewController(t))
		childID := uuid.NewString()

		api.EXPECT().
			UsersAPIGetOrganization(gomock.Any(), childID, gomock.Any()).
			Return(childOrgRawResponse(t, http.StatusBadRequest, nil), nil)

		data := childOrgResourceData(t, uuid.NewString(), "team-a", childID)
		provider := &ProviderConfig{api: api}
		diags := resourceEnterpriseChildOrganization().ReadContext(context.Background(), data, provider)

		r.True(diags.HasError())
		r.Contains(diags[0].Summary, "reading child organization")
		r.Equal(childID, data.Id())
	})
}

func TestEnterpriseChildOrganizationUpdate(t *testing.T) {
	t.Parallel()

	t.Run("rename is in place and keeps parentId, metadata and billingType", func(t *testing.T) {
		t.Parallel()
		r := require.New(t)
		api := mock_sdk.NewMockClientWithResponsesInterface(gomock.NewController(t))
		enterpriseID := uuid.NewString()
		childID := uuid.NewString()

		gomock.InOrder(
			api.EXPECT().
				UsersAPIGetOrganization(gomock.Any(), childID, gomock.Any()).
				Return(childOrgRawResponse(t, http.StatusOK, childOrgOrganization(childID, enterpriseID, "team-a")), nil),
			api.EXPECT().
				UsersAPIEditOrganization(gomock.Any(), childID, gomock.Any(), gomock.Any()).
				DoAndReturn(func(_ context.Context, id string, body sdk.UsersAPIEditOrganizationJSONRequestBody, editors ...sdk.RequestEditorFn) (*http.Response, error) {
					r.Equal(childID, editorHeaders(t, editors).Get(headerCastaiOrganizationID))
					r.Equal("team-b", body.Name)
					r.Equal(enterpriseID, lo.FromPtr(body.ParentId))
					r.Equal("usage", lo.FromPtr(body.BillingType))
					r.Equal("tenant-1", lo.FromPtr(body.Metadata.PartnerTenantId))
					r.Equal(enterpriseID, lo.FromPtr(body.Metadata.ParentOrganizationId))
					return childOrgRawResponse(t, http.StatusOK, childOrgOrganization(childID, enterpriseID, "team-b")), nil
				}),
			api.EXPECT().
				UsersAPIGetOrganization(gomock.Any(), childID, gomock.Any()).
				Return(childOrgRawResponse(t, http.StatusOK, childOrgOrganization(childID, enterpriseID, "team-b")), nil),
		)

		data := childOrgResourceData(t, enterpriseID, "team-b", childID)
		provider := &ProviderConfig{api: api}
		diags := resourceEnterpriseChildOrganization().UpdateContext(context.Background(), data, provider)

		r.False(diags.HasError(), diags)
		r.Equal("team-b", data.Get(FieldEnterpriseChildOrgName))
	})
}

func TestEnterpriseChildOrganizationDelete(t *testing.T) {
	t.Parallel()

	t.Run("backend refusal returns a clear error and keeps the resource", func(t *testing.T) {
		t.Parallel()
		r := require.New(t)
		orgMgmt := mockOrganizationManagement.NewMockClientWithResponsesInterface(gomock.NewController(t))
		enterpriseID := uuid.NewString()
		childID := uuid.NewString()

		orgMgmt.EXPECT().
			EnterpriseAPIDeleteChildOrganizationWithResponse(gomock.Any(), enterpriseID, childID).
			Return(&organization_management.EnterpriseAPIDeleteChildOrganizationResponse{
				HTTPResponse: &http.Response{StatusCode: http.StatusConflict},
				Body:         []byte(`{"message":"organization has clusters"}`),
			}, nil)

		data := childOrgResourceData(t, enterpriseID, "team-a", childID)
		provider := &ProviderConfig{organizationManagementClient: orgMgmt}
		diags := resourceEnterpriseChildOrganization().DeleteContext(context.Background(), data, provider)

		r.True(diags.HasError())
		r.Contains(diags[0].Summary, `child organization "team-a" could not be deleted (status 409)`)
		r.Contains(diags[0].Summary, "organization has clusters")
		r.Equal(childID, data.Id())
	})

	t.Run("successful delete returns no error", func(t *testing.T) {
		t.Parallel()
		r := require.New(t)
		orgMgmt := mockOrganizationManagement.NewMockClientWithResponsesInterface(gomock.NewController(t))
		enterpriseID := uuid.NewString()
		childID := uuid.NewString()

		orgMgmt.EXPECT().
			EnterpriseAPIDeleteChildOrganizationWithResponse(gomock.Any(), enterpriseID, childID).
			Return(&organization_management.EnterpriseAPIDeleteChildOrganizationResponse{
				HTTPResponse: &http.Response{StatusCode: http.StatusNoContent},
			}, nil)

		data := childOrgResourceData(t, enterpriseID, "team-a", childID)
		provider := &ProviderConfig{organizationManagementClient: orgMgmt}
		diags := resourceEnterpriseChildOrganization().DeleteContext(context.Background(), data, provider)

		r.False(diags.HasError(), diags)
	})
}

func TestEnterpriseChildOrganizationImport(t *testing.T) {
	t.Parallel()

	t.Run("parses <enterprise_id>/<child_org_id>", func(t *testing.T) {
		t.Parallel()
		r := require.New(t)
		enterpriseID := uuid.NewString()
		childID := uuid.NewString()

		data := childOrgResourceData(t, uuid.NewString(), "x", enterpriseID+"/"+childID)
		out, err := resourceEnterpriseChildOrganizationImport(context.Background(), data, nil)

		r.NoError(err)
		r.Len(out, 1)
		r.Equal(enterpriseID, data.Get(FieldEnterpriseChildOrgEnterpriseID))
		r.Equal(childID, data.Id())
	})

	t.Run("malformed ID returns an error", func(t *testing.T) {
		t.Parallel()
		for _, id := range []string{"just-one-part", "a/b/c", "/child", "enterprise/"} {
			data := childOrgResourceData(t, uuid.NewString(), "x", id)
			_, err := resourceEnterpriseChildOrganizationImport(context.Background(), data, nil)
			require.Error(t, err, id)
		}
	})
}

func TestEnterpriseChildOrganizationReviewFixes(t *testing.T) {
	t.Parallel()

	t.Run("delete of an already removed organization succeeds", func(t *testing.T) {
		t.Parallel()
		r := require.New(t)
		orgMgmt := mockOrganizationManagement.NewMockClientWithResponsesInterface(gomock.NewController(t))
		enterpriseID := uuid.NewString()
		childID := uuid.NewString()

		orgMgmt.EXPECT().
			EnterpriseAPIDeleteChildOrganizationWithResponse(gomock.Any(), enterpriseID, childID).
			Return(&organization_management.EnterpriseAPIDeleteChildOrganizationResponse{
				HTTPResponse: &http.Response{StatusCode: http.StatusNotFound},
			}, nil)

		data := childOrgResourceData(t, enterpriseID, "team-a", childID)
		provider := &ProviderConfig{organizationManagementClient: orgMgmt}
		diags := resourceEnterpriseChildOrganization().DeleteContext(context.Background(), data, provider)

		r.False(diags.HasError(), diags)
	})

	t.Run("server error on delete is reported without the cluster hint", func(t *testing.T) {
		t.Parallel()
		r := require.New(t)
		orgMgmt := mockOrganizationManagement.NewMockClientWithResponsesInterface(gomock.NewController(t))
		enterpriseID := uuid.NewString()
		childID := uuid.NewString()

		orgMgmt.EXPECT().
			EnterpriseAPIDeleteChildOrganizationWithResponse(gomock.Any(), enterpriseID, childID).
			Return(&organization_management.EnterpriseAPIDeleteChildOrganizationResponse{
				HTTPResponse: &http.Response{StatusCode: http.StatusInternalServerError},
				Body:         []byte(`{"message":"boom"}`),
			}, nil)

		data := childOrgResourceData(t, enterpriseID, "team-a", childID)
		provider := &ProviderConfig{organizationManagementClient: orgMgmt}
		diags := resourceEnterpriseChildOrganization().DeleteContext(context.Background(), data, provider)

		r.True(diags.HasError())
		r.Contains(diags[0].Summary, "(status 500)")
		r.NotContains(diags[0].Summary, "still has clusters")
	})

	t.Run("create retries the read-back until the organization is visible", func(t *testing.T) {
		t.Parallel()
		r := require.New(t)
		orgMgmt := mockOrganizationManagement.NewMockClientWithResponsesInterface(gomock.NewController(t))
		api := mock_sdk.NewMockClientWithResponsesInterface(gomock.NewController(t))
		enterpriseID := uuid.NewString()
		childID := uuid.NewString()

		orgMgmt.EXPECT().
			EnterpriseAPICreateChildOrganizationWithResponse(gomock.Any(), enterpriseID, gomock.Any()).
			Return(&organization_management.EnterpriseAPICreateChildOrganizationResponse{
				HTTPResponse: &http.Response{StatusCode: http.StatusOK},
				JSON200:      &organization_management.CreateChildOrganizationResponse{OrganizationId: lo.ToPtr(childID)},
			}, nil)
		// The org is not visible to the first read, then appears.
		gomock.InOrder(
			api.EXPECT().
				UsersAPIGetOrganization(gomock.Any(), childID, gomock.Any()).
				Return(childOrgRawResponse(t, http.StatusNotFound, nil), nil),
			api.EXPECT().
				UsersAPIGetOrganization(gomock.Any(), childID, gomock.Any()).
				Return(childOrgRawResponse(t, http.StatusOK, childOrgOrganization(childID, enterpriseID, "team-a")), nil),
		)

		data := childOrgResourceData(t, enterpriseID, "team-a", "")
		provider := &ProviderConfig{api: api, organizationManagementClient: orgMgmt}
		// The retry loop waits 500ms between attempts, so the deadline has to outlast
		// at least one wait for the second read to happen.
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		diags := resourceEnterpriseChildOrganization().CreateContext(ctx, data, provider)

		r.False(diags.HasError(), diags)
		r.Equal(childID, data.Id())
		r.Equal("team-a", data.Get(FieldEnterpriseChildOrgName))
	})

	t.Run("create keeps the ID when the organization is never readable", func(t *testing.T) {
		t.Parallel()
		r := require.New(t)
		orgMgmt := mockOrganizationManagement.NewMockClientWithResponsesInterface(gomock.NewController(t))
		api := mock_sdk.NewMockClientWithResponsesInterface(gomock.NewController(t))
		enterpriseID := uuid.NewString()
		childID := uuid.NewString()

		orgMgmt.EXPECT().
			EnterpriseAPICreateChildOrganizationWithResponse(gomock.Any(), enterpriseID, gomock.Any()).
			Return(&organization_management.EnterpriseAPICreateChildOrganizationResponse{
				HTTPResponse: &http.Response{StatusCode: http.StatusOK},
				JSON200:      &organization_management.CreateChildOrganizationResponse{OrganizationId: lo.ToPtr(childID)},
			}, nil)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		// The organization stays unreadable, so the read-back keeps failing. The
		// loop has to stop on the cancelled context instead of polling again,
		// hence the read is expected exactly once.
		api.EXPECT().
			UsersAPIGetOrganization(gomock.Any(), childID, gomock.Any()).
			DoAndReturn(func(context.Context, string, ...sdk.RequestEditorFn) (*http.Response, error) {
				// End the retry loop: the organization stays unreadable.
				cancel()
				return childOrgRawResponse(t, http.StatusNotFound, nil), nil
			}).
			Times(1)

		data := childOrgResourceData(t, enterpriseID, "team-a", "")
		provider := &ProviderConfig{api: api, organizationManagementClient: orgMgmt}
		diags := resourceEnterpriseChildOrganization().CreateContext(ctx, data, provider)

		r.True(diags.HasError())
		r.Contains(diags[0].Summary, "could not be read")
		r.Equal(childID, data.Id())
	})

	t.Run("create reports a read that fails on a cancelled context", func(t *testing.T) {
		t.Parallel()
		r := require.New(t)
		orgMgmt := mockOrganizationManagement.NewMockClientWithResponsesInterface(gomock.NewController(t))
		api := mock_sdk.NewMockClientWithResponsesInterface(gomock.NewController(t))
		enterpriseID := uuid.NewString()
		childID := uuid.NewString()

		orgMgmt.EXPECT().
			EnterpriseAPICreateChildOrganizationWithResponse(gomock.Any(), enterpriseID, gomock.Any()).
			Return(&organization_management.EnterpriseAPICreateChildOrganizationResponse{
				HTTPResponse: &http.Response{StatusCode: http.StatusOK},
				JSON200:      &organization_management.CreateChildOrganizationResponse{OrganizationId: lo.ToPtr(childID)},
			}, nil)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		// A client whose context is cancelled fails the request with the context
		// error instead of returning a response.
		api.EXPECT().
			UsersAPIGetOrganization(gomock.Any(), childID, gomock.Any()).
			DoAndReturn(func(ctx context.Context, _ string, _ ...sdk.RequestEditorFn) (*http.Response, error) {
				cancel()
				return nil, ctx.Err()
			}).
			Times(1)

		data := childOrgResourceData(t, enterpriseID, "team-a", "")
		provider := &ProviderConfig{api: api, organizationManagementClient: orgMgmt}
		diags := resourceEnterpriseChildOrganization().CreateContext(ctx, data, provider)

		r.True(diags.HasError())
		r.Contains(diags[0].Summary, "could not be read")
		r.Contains(diags[0].Summary, "context canceled")
		r.Equal(childID, data.Id())
	})

	t.Run("update of a missing organization returns an error", func(t *testing.T) {
		t.Parallel()
		r := require.New(t)
		api := mock_sdk.NewMockClientWithResponsesInterface(gomock.NewController(t))
		childID := uuid.NewString()

		api.EXPECT().
			UsersAPIGetOrganization(gomock.Any(), childID, gomock.Any()).
			Return(childOrgRawResponse(t, http.StatusNotFound, nil), nil)

		data := childOrgResourceData(t, uuid.NewString(), "team-b", childID)
		provider := &ProviderConfig{api: api}
		diags := resourceEnterpriseChildOrganization().UpdateContext(context.Background(), data, provider)

		r.True(diags.HasError())
		r.Contains(diags[0].Summary, "no longer exists")
	})

	t.Run("empty name fails validation", func(t *testing.T) {
		t.Parallel()
		r := require.New(t)
		validate := resourceEnterpriseChildOrganization().Schema[FieldEnterpriseChildOrgName].ValidateDiagFunc
		r.NotEmpty(validate("", cty.Path{}))
		r.Empty(validate("team-a", cty.Path{}))
	})
}
