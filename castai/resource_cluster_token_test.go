package castai

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"testing"

	"github.com/golang/mock/gomock"
	"github.com/hashicorp/go-cty/cty"
	"github.com/hashicorp/terraform-plugin-sdk/v2/diag"
	"github.com/hashicorp/terraform-plugin-sdk/v2/terraform"
	"github.com/stretchr/testify/require"

	"github.com/castai/terraform-provider-castai/castai/sdk"
	mock_sdk "github.com/castai/terraform-provider-castai/castai/sdk/mock"
)

func newClusterTokenProvider(mockClient *mock_sdk.MockClientInterface) *ProviderConfig {
	return &ProviderConfig{
		api: &sdk.ClientWithResponses{
			ClientInterface: mockClient,
		},
	}
}

func clusterTokenStateValue(clusterID, tokenType string, rotate bool) cty.Value {
	return cty.ObjectVal(map[string]cty.Value{
		FieldClusterTokenClusterID: cty.StringVal(clusterID),
		FieldClusterTokenType:      cty.StringVal(tokenType),
		FieldClusterTokenRotate:    cty.BoolVal(rotate),
	})
}

// clusterTokenResourceConfig builds the plan-time configuration through the
// SDK's own shim (the path Terraform core uses to hand a cty plan value to
// the provider), so values that are unknown until apply time are real cty
// unknowns instead of a hand-copied sentinel constant.
func clusterTokenResourceConfig(clusterID string, tokenType, rotate cty.Value) *terraform.ResourceConfig {
	return terraform.NewResourceConfigShimmed(
		cty.ObjectVal(map[string]cty.Value{
			FieldClusterTokenClusterID: cty.StringVal(clusterID),
			FieldClusterTokenType:      tokenType,
			FieldClusterTokenRotate:    rotate,
		}),
		resourceClusterToken().CoreConfigSchema(),
	)
}

func clusterTokenJSONResponse(token, tokenType string) io.ReadCloser {
	return io.NopCloser(bytes.NewReader([]byte(`{"token": "` + token + `", "tokenType": "` + tokenType + `"}`)))
}

func clusterTokenJSONBody(body string) io.ReadCloser {
	return io.NopCloser(bytes.NewReader([]byte(body)))
}

func TestClusterToken_CreateContext(t *testing.T) {
	t.Parallel()

	clusterID := "4e4cd9eb-82eb-407e-a926-e5fef81cab50"

	okResponse := func(token, tokenType string) func() (*http.Response, error) {
		return func() (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusOK,
				Body:       clusterTokenJSONResponse(token, tokenType),
				Header:     map[string][]string{"Content-Type": {"json"}},
			}, nil
		}
	}

	type clusterTokenCreateCase struct {
		name      string
		tokenType string
		rotate    bool
		// respond builds the mock HTTP response; when nil, NO API call is
		// expected (gomock fails the test on any unexpected call).
		respond func() (*http.Response, error)
		wantErr string // exact expected diag summary; empty means success
		// wantRotate, when set, also asserts the params forwarded to the API.
		wantRotate *bool
		wantToken  string // for success cases: the token stored in state
		fullState  string // optional: full state-string assertion
	}

	boolPtr := func(b bool) *bool { return &b }

	cases := []clusterTokenCreateCase{
		{
			name:       "minting a CONFIG_SYNC token populates the state and passes the requested type",
			tokenType:  ClusterTokenTypeConfigSync,
			respond:    okResponse("secret", ClusterTokenTypeConfigSync),
			wantRotate: boolPtr(false),
			wantToken:  "secret",
			fullState: `ID = ` + clusterID + `-CONFIG_SYNC
cluster_id = ` + clusterID + `
rotate = false
token = secret
token_type = CONFIG_SYNC
Tainted = false
`,
		},
		{
			name:       "rotating a CONFIG_SYNC token forwards rotate to the API",
			tokenType:  ClusterTokenTypeConfigSync,
			rotate:     true,
			respond:    okResponse("rotated-secret", ClusterTokenTypeConfigSync),
			wantRotate: boolPtr(true),
			wantToken:  "rotated-secret",
		},
		{
			name:      "the API echoing a different token type is refused",
			tokenType: ClusterTokenTypeConfigSync,
			respond:   okResponse("secret", ClusterTokenTypeDefault),
			wantErr:   "creating cluster token: requested CONFIG_SYNC but the API issued DEFAULT, refusing to store it; a new credential may have been issued server-side",
		},
		{
			name:      "an in-use token surfaces the API error",
			tokenType: ClusterTokenTypeConfigSync,
			respond: func() (*http.Response, error) {
				return &http.Response{
					StatusCode: http.StatusConflict,
					Body:       clusterTokenJSONBody("token is already in use"),
				}, nil
			},
			wantErr: "creating cluster token: expected status code 200, received: status=409 body=token is already in use; if the token is already in use, set rotate = true to replace it",
		},
		{
			name:      "an in-use token surfaces the hint when the gateway maps the failure to 400",
			tokenType: ClusterTokenTypeConfigSync,
			respond: func() (*http.Response, error) {
				return &http.Response{
					StatusCode: http.StatusBadRequest,
					Body:       clusterTokenJSONBody("token is already in use"),
				}, nil
			},
			wantErr: "creating cluster token: expected status code 200, received: status=400 body=token is already in use; if the token is already in use, set rotate = true to replace it",
		},
		{
			name:      "an auth failure surfaces the plain error without the rotation hint",
			tokenType: ClusterTokenTypeConfigSync,
			respond: func() (*http.Response, error) {
				return &http.Response{
					StatusCode: http.StatusUnauthorized,
					Body:       clusterTokenJSONBody("unauthorized"),
				}, nil
			},
			wantErr: "creating cluster token: expected status code 200, received: status=401 body=unauthorized",
		},
		{
			name:      "a server error surfaces the plain error without the rotation hint",
			tokenType: ClusterTokenTypeConfigSync,
			respond: func() (*http.Response, error) {
				return &http.Response{
					StatusCode: http.StatusInternalServerError,
					Body:       clusterTokenJSONBody("server error"),
				}, nil
			},
			wantErr: "creating cluster token: expected status code 200, received: status=500 body=server error",
		},
		{
			name:      "an in-use DEFAULT token surfaces the plain error: rotation does not apply to it",
			tokenType: ClusterTokenTypeDefault,
			respond: func() (*http.Response, error) {
				return &http.Response{
					StatusCode: http.StatusConflict,
					Body:       clusterTokenJSONBody("token is already in use"),
				}, nil
			},
			wantErr: "creating cluster token: expected status code 200, received: status=409 body=token is already in use",
		},
		{
			name:      "a failed rotation surfaces the plain error without the rotation hint",
			tokenType: ClusterTokenTypeConfigSync,
			rotate:    true,
			respond: func() (*http.Response, error) {
				return &http.Response{
					StatusCode: http.StatusConflict,
					Body:       clusterTokenJSONBody("token is already in use"),
				}, nil
			},
			wantErr: "creating cluster token: expected status code 200, received: status=409 body=token is already in use",
		},
		{
			name:      "a transport failure surfaces the error without the rotation hint",
			tokenType: ClusterTokenTypeConfigSync,
			respond: func() (*http.Response, error) {
				return nil, fmt.Errorf("mock network error")
			},
			wantErr: "creating cluster token: mock network error",
		},
		{
			name:      "an empty JSON body is refused",
			tokenType: ClusterTokenTypeConfigSync,
			respond: func() (*http.Response, error) {
				return &http.Response{
					StatusCode: http.StatusOK,
					Body:       clusterTokenJSONBody(`{}`),
					Header:     map[string][]string{"Content-Type": {"json"}},
				}, nil
			},
			wantErr: "creating cluster token: response contained no token; a credential may have been issued server-side and is not stored in state",
		},
		{
			name:      "a response with an empty token is refused",
			tokenType: ClusterTokenTypeConfigSync,
			respond: func() (*http.Response, error) {
				return &http.Response{
					StatusCode: http.StatusOK,
					Body:       clusterTokenJSONBody(`{"token": "", "tokenType": "CONFIG_SYNC"}`),
					Header:     map[string][]string{"Content-Type": {"json"}},
				}, nil
			},
			wantErr: "creating cluster token: response contained no token; a credential may have been issued server-side and is not stored in state",
		},
		{
			name:      "a response with no token type is refused",
			tokenType: ClusterTokenTypeConfigSync,
			respond: func() (*http.Response, error) {
				return &http.Response{
					StatusCode: http.StatusOK,
					Body:       clusterTokenJSONBody(`{"token": "secret"}`),
					Header:     map[string][]string{"Content-Type": {"json"}},
				}, nil
			},
			wantErr: "creating cluster token: response carries no token type, refusing to store an unverified credential",
		},
		{
			name:      "rotating a DEFAULT token is refused before any API call",
			tokenType: ClusterTokenTypeDefault,
			rotate:    true,
			// respond is nil: no API call may happen.
			wantErr: "rotate applies to CONFIG_SYNC tokens only",
		},
	}

	for _, tc := range cases {
		tc := tc

		t.Run(tc.name, func(t *testing.T) {
			r := require.New(t)
			mockClient := mock_sdk.NewMockClientInterface(gomock.NewController(t))
			provider := newClusterTokenProvider(mockClient)

			var gotParams *sdk.ExternalClusterAPICreateClusterTokenParams
			if tc.respond != nil {
				call := mockClient.EXPECT().
					ExternalClusterAPICreateClusterToken(gomock.Any(), clusterID, gomock.Any())
				if tc.wantRotate == nil {
					call.Return(tc.respond())
				} else {
					call.DoAndReturn(func(_ context.Context, _ string, params *sdk.ExternalClusterAPICreateClusterTokenParams, _ ...sdk.RequestEditorFn) (*http.Response, error) {
						gotParams = params
						return tc.respond()
					})
				}
			}

			resource := resourceClusterToken()
			state := terraform.NewInstanceStateShimmedFromValue(clusterTokenStateValue(clusterID, tc.tokenType, tc.rotate), 0)
			data := resource.Data(state)

			result := resource.CreateContext(context.Background(), data, provider)

			if tc.wantErr != "" {
				r.NotNil(result)
				r.True(result.HasError())
				r.Len(result, 1)
				r.Equal(tc.wantErr, result[0].Summary)
				r.Empty(data.Id())
				return
			}

			r.Nil(result)
			r.Equal(clusterID+"-"+tc.tokenType, data.Id())
			if tc.wantRotate != nil {
				r.Equal(sdk.ExternalClusterAPICreateClusterTokenParamsTokenType(tc.tokenType), *gotParams.TokenType)
				r.Equal(*tc.wantRotate, *gotParams.Rotate)
			}
			r.Equal(tc.wantToken, data.Get(FieldClusterTokenToken))
			if tc.fullState != "" {
				r.Equal(tc.fullState, data.State().String())
			}
		})
	}
}

func TestClusterToken_ReadContext(t *testing.T) {
	t.Parallel()

	t.Run("read keeps the state as-is without API calls", func(t *testing.T) {
		r := require.New(t)
		mockClient := mock_sdk.NewMockClientInterface(gomock.NewController(t))
		provider := newClusterTokenProvider(mockClient)

		clusterID := "4e4cd9eb-82eb-407e-a926-e5fef81cab50"

		resource := resourceClusterToken()
		state := terraform.NewInstanceStateShimmedFromValue(clusterTokenStateValue(clusterID, ClusterTokenTypeConfigSync, false), 0)
		state.ID = clusterID + "-" + ClusterTokenTypeConfigSync
		data := resource.Data(state)

		result := resource.ReadContext(context.Background(), data, provider)

		r.Nil(result)
		r.Equal(clusterID+"-"+ClusterTokenTypeConfigSync, data.Id())
	})
}

func TestClusterToken_DeleteContext(t *testing.T) {
	t.Parallel()

	t.Run("delete clears the state without API calls and warns that the credential is not revoked", func(t *testing.T) {
		r := require.New(t)
		mockClient := mock_sdk.NewMockClientInterface(gomock.NewController(t))
		provider := newClusterTokenProvider(mockClient)

		clusterID := "4e4cd9eb-82eb-407e-a926-e5fef81cab50"

		resource := resourceClusterToken()
		state := terraform.NewInstanceStateShimmedFromValue(clusterTokenStateValue(clusterID, ClusterTokenTypeConfigSync, false), 0)
		state.ID = clusterID + "-" + ClusterTokenTypeConfigSync
		data := resource.Data(state)

		result := resource.DeleteContext(context.Background(), data, provider)

		r.Len(result, 1)
		r.False(result.HasError())
		r.Equal(diag.Warning, result[0].Severity)
		r.Equal("castai_cluster_token removed from state; the credential is NOT revoked", result[0].Summary)
		r.Contains(result[0].Detail, "The CAST AI API offers no revocation for cluster tokens")
		r.True(data.State().Empty())
	})
}

func TestClusterToken_PlanValidation(t *testing.T) {
	t.Parallel()

	clusterID := "4e4cd9eb-82eb-407e-a926-e5fef81cab50"

	t.Run("rotate with DEFAULT is rejected at plan time via the CustomizeDiff hook", func(t *testing.T) {
		r := require.New(t)

		diff, err := resourceClusterToken().Diff(context.Background(), nil,
			clusterTokenResourceConfig(clusterID,
				cty.StringVal(ClusterTokenTypeDefault),
				cty.BoolVal(true)), nil)

		r.Nil(diff)
		r.ErrorContains(err, "rotate applies to CONFIG_SYNC tokens only")
	})

	t.Run("rotate with CONFIG_SYNC passes plan-time validation", func(t *testing.T) {
		r := require.New(t)

		diff, err := resourceClusterToken().Diff(context.Background(), nil,
			clusterTokenResourceConfig(clusterID,
				cty.StringVal(ClusterTokenTypeConfigSync),
				cty.BoolVal(true)), nil)

		r.NoError(err)
		r.NotNil(diff)
	})

	t.Run("flipping rotate back to false after a rotation plans no replacement", func(t *testing.T) {
		r := require.New(t)

		state := terraform.NewInstanceStateShimmedFromValue(clusterTokenStateValue(clusterID, ClusterTokenTypeConfigSync, true), 0)
		state.ID = clusterID + "-" + ClusterTokenTypeConfigSync

		diff, err := resourceClusterToken().Diff(context.Background(), state,
			clusterTokenResourceConfig(clusterID,
				cty.StringVal(ClusterTokenTypeConfigSync),
				cty.BoolVal(false)), nil)

		r.NoError(err)
		if diff != nil {
			r.False(diff.RequiresNew())
			r.NotContains(diff.Attributes, FieldClusterTokenRotate)
		}
	})

	t.Run("setting rotate to true still forces the replacement that re-mints", func(t *testing.T) {
		r := require.New(t)

		state := terraform.NewInstanceStateShimmedFromValue(clusterTokenStateValue(clusterID, ClusterTokenTypeConfigSync, false), 0)
		state.ID = clusterID + "-" + ClusterTokenTypeConfigSync

		diff, err := resourceClusterToken().Diff(context.Background(), state,
			clusterTokenResourceConfig(clusterID,
				cty.StringVal(ClusterTokenTypeConfigSync),
				cty.BoolVal(true)), nil)

		r.NoError(err)
		r.NotNil(diff)
		r.True(diff.RequiresNew())
	})

	t.Run("unknown token type with rotate skips plan-time validation", func(t *testing.T) {
		r := require.New(t)

		diff, err := resourceClusterToken().Diff(context.Background(), nil,
			clusterTokenResourceConfig(clusterID,
				cty.UnknownVal(cty.String),
				cty.BoolVal(true)), nil)

		r.NoError(err)
		r.NotNil(diff)
	})

	t.Run("unknown rotate with DEFAULT skips plan-time validation", func(t *testing.T) {
		r := require.New(t)

		diff, err := resourceClusterToken().Diff(context.Background(), nil,
			clusterTokenResourceConfig(clusterID,
				cty.StringVal(ClusterTokenTypeDefault),
				cty.UnknownVal(cty.Bool)), nil)

		r.NoError(err)
		r.NotNil(diff)
	})
}

func TestClusterToken_Schema(t *testing.T) {
	t.Parallel()

	t.Run("the token attribute is sensitive", func(t *testing.T) {
		r := require.New(t)

		r.True(resourceClusterToken().Schema[FieldClusterTokenToken].Sensitive)
	})
}
