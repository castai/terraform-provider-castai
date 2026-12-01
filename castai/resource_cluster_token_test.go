package castai

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"testing"

	"github.com/golang/mock/gomock"
	"github.com/hashicorp/go-cty/cty"
	"github.com/hashicorp/terraform-plugin-sdk/v2/terraform"
	"github.com/stretchr/testify/require"

	"github.com/castai/terraform-provider-castai/castai/sdk"
	mock_sdk "github.com/castai/terraform-provider-castai/castai/sdk/mock"
)

// unknownVariableValue mirrors the SDK's internal hcl2shim.UnknownVariableValue
// sentinel: the placeholder a raw config carries for a value not known until
// apply time, e.g. one derived from a variable or another resource.
const unknownVariableValue = "74D93920-ED26-11E3-AC10-0800200C9A66"

func clusterTokenStateValue(clusterID, tokenType string, rotate bool) cty.Value {
	return cty.ObjectVal(map[string]cty.Value{
		FieldClusterTokenClusterID: cty.StringVal(clusterID),
		FieldClusterTokenType:      cty.StringVal(tokenType),
		FieldClusterTokenRotate:    cty.BoolVal(rotate),
	})
}

func clusterTokenJSONResponse(token, tokenType string) io.ReadCloser {
	return io.NopCloser(bytes.NewReader([]byte(`{"token": "` + token + `", "tokenType": "` + tokenType + `"}`)))
}

func TestClusterToken_CreateContext(t *testing.T) {
	t.Parallel()

	clusterID := "4e4cd9eb-82eb-407e-a926-e5fef81cab50"

	t.Run("when minting a CONFIG_SYNC token then populate the state and pass the requested type", func(t *testing.T) {
		r := require.New(t)
		mockClient := mock_sdk.NewMockClientInterface(gomock.NewController(t))

		ctx := context.Background()
		provider := &ProviderConfig{
			api: &sdk.ClientWithResponses{
				ClientInterface: mockClient,
			},
		}

		var gotParams *sdk.ExternalClusterAPICreateClusterTokenParams
		mockClient.EXPECT().
			ExternalClusterAPICreateClusterToken(gomock.Any(), clusterID, gomock.Any()).
			DoAndReturn(func(_ context.Context, _ string, params *sdk.ExternalClusterAPICreateClusterTokenParams, _ ...sdk.RequestEditorFn) (*http.Response, error) {
				gotParams = params
				return &http.Response{
					StatusCode: http.StatusOK,
					Body:       clusterTokenJSONResponse("secret", ClusterTokenTypeConfigSync),
					Header:     map[string][]string{"Content-Type": {"json"}},
				}, nil
			})

		resource := resourceClusterToken()
		state := terraform.NewInstanceStateShimmedFromValue(clusterTokenStateValue(clusterID, ClusterTokenTypeConfigSync, false), 0)
		data := resource.Data(state)

		result := resource.CreateContext(ctx, data, provider)

		r.Nil(result)
		r.Equal(clusterID+"-"+ClusterTokenTypeConfigSync, data.Id())
		r.Equal(sdk.ExternalClusterAPICreateClusterTokenParamsTokenType(ClusterTokenTypeConfigSync), *gotParams.TokenType)
		r.False(*gotParams.Rotate)
		r.Equal(`ID = `+clusterID+`-CONFIG_SYNC
cluster_id = `+clusterID+`
rotate = false
token = secret
token_type = CONFIG_SYNC
Tainted = false
`, data.State().String())
	})

	t.Run("when rotating a CONFIG_SYNC token then forward rotate to the API and populate the state", func(t *testing.T) {
		r := require.New(t)
		mockClient := mock_sdk.NewMockClientInterface(gomock.NewController(t))

		ctx := context.Background()
		provider := &ProviderConfig{
			api: &sdk.ClientWithResponses{
				ClientInterface: mockClient,
			},
		}

		var gotParams *sdk.ExternalClusterAPICreateClusterTokenParams
		mockClient.EXPECT().
			ExternalClusterAPICreateClusterToken(gomock.Any(), clusterID, gomock.Any()).
			DoAndReturn(func(_ context.Context, _ string, params *sdk.ExternalClusterAPICreateClusterTokenParams, _ ...sdk.RequestEditorFn) (*http.Response, error) {
				gotParams = params
				return &http.Response{
					StatusCode: http.StatusOK,
					Body:       clusterTokenJSONResponse("rotated-secret", ClusterTokenTypeConfigSync),
					Header:     map[string][]string{"Content-Type": {"json"}},
				}, nil
			})

		resource := resourceClusterToken()
		state := terraform.NewInstanceStateShimmedFromValue(clusterTokenStateValue(clusterID, ClusterTokenTypeConfigSync, true), 0)
		data := resource.Data(state)

		result := resource.CreateContext(ctx, data, provider)

		r.Nil(result)
		r.Equal(clusterID+"-"+ClusterTokenTypeConfigSync, data.Id())
		r.Equal(sdk.ExternalClusterAPICreateClusterTokenParamsTokenType(ClusterTokenTypeConfigSync), *gotParams.TokenType)
		r.True(*gotParams.Rotate)
		r.Equal(`ID = `+clusterID+`-CONFIG_SYNC
cluster_id = `+clusterID+`
rotate = true
token = rotated-secret
token_type = CONFIG_SYNC
Tainted = false
`, data.State().String())
	})

	t.Run("when the API echoes a different token type then refuse to store the token", func(t *testing.T) {
		r := require.New(t)
		mockClient := mock_sdk.NewMockClientInterface(gomock.NewController(t))

		ctx := context.Background()
		provider := &ProviderConfig{
			api: &sdk.ClientWithResponses{
				ClientInterface: mockClient,
			},
		}

		mockClient.EXPECT().
			ExternalClusterAPICreateClusterToken(gomock.Any(), clusterID, gomock.Any()).
			Return(&http.Response{
				StatusCode: http.StatusOK,
				Body:       clusterTokenJSONResponse("secret", ClusterTokenTypeDefault),
				Header:     map[string][]string{"Content-Type": {"json"}},
			}, nil)

		resource := resourceClusterToken()
		state := terraform.NewInstanceStateShimmedFromValue(clusterTokenStateValue(clusterID, ClusterTokenTypeConfigSync, false), 0)
		data := resource.Data(state)

		result := resource.CreateContext(ctx, data, provider)

		r.NotNil(result)
		r.True(result.HasError())
		r.Len(result, 1)
		r.Equal("creating cluster token: requested CONFIG_SYNC but the API issued DEFAULT, refusing to store it", result[0].Summary)
		r.Empty(data.Id())
	})

	t.Run("when the token is already in use then surface the API error", func(t *testing.T) {
		r := require.New(t)
		mockClient := mock_sdk.NewMockClientInterface(gomock.NewController(t))

		ctx := context.Background()
		provider := &ProviderConfig{
			api: &sdk.ClientWithResponses{
				ClientInterface: mockClient,
			},
		}

		body := io.NopCloser(bytes.NewReader([]byte("token is already in use")))

		mockClient.EXPECT().
			ExternalClusterAPICreateClusterToken(gomock.Any(), clusterID, gomock.Any()).
			Return(&http.Response{
				StatusCode: http.StatusConflict,
				Body:       body,
			}, nil)

		resource := resourceClusterToken()
		state := terraform.NewInstanceStateShimmedFromValue(clusterTokenStateValue(clusterID, ClusterTokenTypeConfigSync, false), 0)
		data := resource.Data(state)

		result := resource.CreateContext(ctx, data, provider)

		r.NotNil(result)
		r.True(result.HasError())
		r.Len(result, 1)
		r.Equal("creating cluster token: expected status code 200, received: status=409 body=token is already in use; if the token is already in use, set rotate = true to replace it", result[0].Summary)
		r.Empty(data.Id())
	})

	t.Run("when the mint call fails in transport then surface the error without the rotation hint", func(t *testing.T) {
		r := require.New(t)
		mockClient := mock_sdk.NewMockClientInterface(gomock.NewController(t))

		ctx := context.Background()
		provider := &ProviderConfig{
			api: &sdk.ClientWithResponses{
				ClientInterface: mockClient,
			},
		}

		mockClient.EXPECT().
			ExternalClusterAPICreateClusterToken(gomock.Any(), clusterID, gomock.Any()).
			Return(nil, errors.New("connection refused"))

		resource := resourceClusterToken()
		state := terraform.NewInstanceStateShimmedFromValue(clusterTokenStateValue(clusterID, ClusterTokenTypeConfigSync, false), 0)
		data := resource.Data(state)

		result := resource.CreateContext(ctx, data, provider)

		r.NotNil(result)
		r.True(result.HasError())
		r.Len(result, 1)
		r.Equal("creating cluster token: connection refused", result[0].Summary)
		r.Empty(data.Id())
	})

	t.Run("when the mint succeeds with an empty JSON body then refuse to store a missing token", func(t *testing.T) {
		r := require.New(t)
		mockClient := mock_sdk.NewMockClientInterface(gomock.NewController(t))

		ctx := context.Background()
		provider := &ProviderConfig{
			api: &sdk.ClientWithResponses{
				ClientInterface: mockClient,
			},
		}

		mockClient.EXPECT().
			ExternalClusterAPICreateClusterToken(gomock.Any(), clusterID, gomock.Any()).
			Return(&http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(bytes.NewReader([]byte(`{}`))),
				Header:     map[string][]string{"Content-Type": {"json"}},
			}, nil)

		resource := resourceClusterToken()
		state := terraform.NewInstanceStateShimmedFromValue(clusterTokenStateValue(clusterID, ClusterTokenTypeConfigSync, false), 0)
		data := resource.Data(state)

		result := resource.CreateContext(ctx, data, provider)

		r.NotNil(result)
		r.True(result.HasError())
		r.Len(result, 1)
		r.Equal("creating cluster token: response is missing", result[0].Summary)
		r.Empty(data.Id())
	})

	t.Run("when the response carries no token type then refuse to store the token", func(t *testing.T) {
		r := require.New(t)
		mockClient := mock_sdk.NewMockClientInterface(gomock.NewController(t))

		ctx := context.Background()
		provider := &ProviderConfig{
			api: &sdk.ClientWithResponses{
				ClientInterface: mockClient,
			},
		}

		mockClient.EXPECT().
			ExternalClusterAPICreateClusterToken(gomock.Any(), clusterID, gomock.Any()).
			Return(&http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(bytes.NewReader([]byte(`{"token": "secret"}`))),
				Header:     map[string][]string{"Content-Type": {"json"}},
			}, nil)

		resource := resourceClusterToken()
		state := terraform.NewInstanceStateShimmedFromValue(clusterTokenStateValue(clusterID, ClusterTokenTypeConfigSync, false), 0)
		data := resource.Data(state)

		result := resource.CreateContext(ctx, data, provider)

		r.NotNil(result)
		r.True(result.HasError())
		r.Len(result, 1)
		r.Equal("creating cluster token: response carries no token type, refusing to store an unverified credential", result[0].Summary)
		r.Empty(data.Id())
	})

	t.Run("when rotating a DEFAULT token then refuse to call the API", func(t *testing.T) {
		r := require.New(t)
		mockClient := mock_sdk.NewMockClientInterface(gomock.NewController(t))

		ctx := context.Background()
		provider := &ProviderConfig{
			api: &sdk.ClientWithResponses{
				ClientInterface: mockClient,
			},
		}

		// No mock expectations are registered: any API call fails the test.
		resource := resourceClusterToken()
		state := terraform.NewInstanceStateShimmedFromValue(clusterTokenStateValue(clusterID, ClusterTokenTypeDefault, true), 0)
		data := resource.Data(state)

		result := resource.CreateContext(ctx, data, provider)

		r.NotNil(result)
		r.True(result.HasError())
		r.Len(result, 1)
		r.Equal("rotate applies to CONFIG_SYNC tokens only", result[0].Summary)
		r.Empty(data.Id())
	})
}

func TestClusterToken_ReadContext(t *testing.T) {
	t.Parallel()

	t.Run("read keeps the state as-is without API calls", func(t *testing.T) {
		r := require.New(t)
		mockClient := mock_sdk.NewMockClientInterface(gomock.NewController(t))

		ctx := context.Background()
		provider := &ProviderConfig{
			api: &sdk.ClientWithResponses{
				ClientInterface: mockClient,
			},
		}

		clusterID := "4e4cd9eb-82eb-407e-a926-e5fef81cab50"

		resource := resourceClusterToken()
		state := terraform.NewInstanceStateShimmedFromValue(clusterTokenStateValue(clusterID, ClusterTokenTypeConfigSync, false), 0)
		state.ID = clusterID + "-" + ClusterTokenTypeConfigSync
		data := resource.Data(state)

		result := resource.ReadContext(ctx, data, provider)

		r.Nil(result)
		r.Equal(clusterID+"-"+ClusterTokenTypeConfigSync, data.Id())
	})
}

func TestClusterToken_DeleteContext(t *testing.T) {
	t.Parallel()

	t.Run("delete clears the state without API calls", func(t *testing.T) {
		r := require.New(t)
		mockClient := mock_sdk.NewMockClientInterface(gomock.NewController(t))

		ctx := context.Background()
		provider := &ProviderConfig{
			api: &sdk.ClientWithResponses{
				ClientInterface: mockClient,
			},
		}

		clusterID := "4e4cd9eb-82eb-407e-a926-e5fef81cab50"

		resource := resourceClusterToken()
		state := terraform.NewInstanceStateShimmedFromValue(clusterTokenStateValue(clusterID, ClusterTokenTypeConfigSync, false), 0)
		state.ID = clusterID + "-" + ClusterTokenTypeConfigSync
		data := resource.Data(state)

		result := resource.DeleteContext(ctx, data, provider)

		r.Nil(result)
		r.True(data.State().Empty())
	})
}

func TestClusterToken_RotationValidation(t *testing.T) {
	t.Parallel()

	clusterID := "4e4cd9eb-82eb-407e-a926-e5fef81cab50"

	t.Run("rotate with DEFAULT is rejected", func(t *testing.T) {
		r := require.New(t)

		err := validateClusterTokenRotation(ClusterTokenTypeDefault, true)

		r.Error(err)
		r.Equal("rotate applies to CONFIG_SYNC tokens only", err.Error())
	})

	t.Run("rotate with CONFIG_SYNC is accepted", func(t *testing.T) {
		r := require.New(t)

		r.NoError(validateClusterTokenRotation(ClusterTokenTypeConfigSync, true))
		r.NoError(validateClusterTokenRotation(ClusterTokenTypeConfigSync, false))
		r.NoError(validateClusterTokenRotation(ClusterTokenTypeDefault, false))
	})

	t.Run("rotate with DEFAULT is rejected at plan time via the CustomizeDiff hook", func(t *testing.T) {
		r := require.New(t)

		diff, err := resourceClusterToken().Diff(context.Background(), nil,
			terraform.NewResourceConfigRaw(map[string]interface{}{
				FieldClusterTokenClusterID: clusterID,
				FieldClusterTokenType:      ClusterTokenTypeDefault,
				FieldClusterTokenRotate:    true,
			}), nil)

		r.Nil(diff)
		r.ErrorContains(err, "rotate applies to CONFIG_SYNC tokens only")
	})

	t.Run("rotate with CONFIG_SYNC passes plan-time validation", func(t *testing.T) {
		r := require.New(t)

		diff, err := resourceClusterToken().Diff(context.Background(), nil,
			terraform.NewResourceConfigRaw(map[string]interface{}{
				FieldClusterTokenClusterID: clusterID,
				FieldClusterTokenType:      ClusterTokenTypeConfigSync,
				FieldClusterTokenRotate:    true,
			}), nil)

		r.NoError(err)
		r.NotNil(diff)
	})

	t.Run("unknown token type with rotate skips plan-time validation", func(t *testing.T) {
		r := require.New(t)

		diff, err := resourceClusterToken().Diff(context.Background(), nil,
			terraform.NewResourceConfigRaw(map[string]interface{}{
				FieldClusterTokenClusterID: clusterID,
				FieldClusterTokenType:      unknownVariableValue,
				FieldClusterTokenRotate:    true,
			}), nil)

		r.NoError(err)
		r.NotNil(diff)
	})

	t.Run("unknown rotate with DEFAULT skips plan-time validation", func(t *testing.T) {
		r := require.New(t)

		diff, err := resourceClusterToken().Diff(context.Background(), nil,
			terraform.NewResourceConfigRaw(map[string]interface{}{
				FieldClusterTokenClusterID: clusterID,
				FieldClusterTokenType:      ClusterTokenTypeDefault,
				FieldClusterTokenRotate:    unknownVariableValue,
			}), nil)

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
