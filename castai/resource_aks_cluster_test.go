package castai

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"testing"

	"github.com/golang/mock/gomock"
	"github.com/hashicorp/go-cty/cty"
	"github.com/hashicorp/terraform-plugin-sdk/v2/diag"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/acctest"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	sdkterraform "github.com/hashicorp/terraform-plugin-sdk/v2/terraform"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/samber/lo"
	"github.com/stretchr/testify/require"

	"github.com/castai/terraform-provider-castai/castai/sdk"
	mock_sdk "github.com/castai/terraform-provider-castai/castai/sdk/mock"
)

func TestAKSClusterResourceReadContext(t *testing.T) {
	ctx := context.Background()

	clusterID := "b6bfc074-a267-400f-b8f1-db0850c369b1"

	t.Run("read should populate data correctly", func(t *testing.T) {
		r := require.New(t)
		mockctrl := gomock.NewController(t)
		mockClient := mock_sdk.NewMockClientInterface(mockctrl)
		provider := &ProviderConfig{
			api: &sdk.ClientWithResponses{
				ClientInterface: mockClient,
			},
		}

		body := io.NopCloser(bytes.NewReader([]byte(`{
				  "id": "b6bfc074-a267-400f-b8f1-db0850c369b1",
				  "name": "aks-cluster",
				  "organizationId": "2836f775-aaaa-eeee-bbbb-3d3c29512692",
				  "credentialsId": "9b8d0456-177b-4a3d-b162-e68030d656aa",
				  "createdAt": "2022-01-27T19:03:31.570829Z",
				  "status": "ready",
				  "agentSnapshotReceivedAt": "2022-03-21T10:33:56.192020Z",
				  "agentStatus": "online",
				  "providerType": "aks",
				  "aks": {
					"maxPodsPerNode": 100,
					"networkPlugin": "calico",
					"nodeResourceGroup": "ng",
					"region": "westeurope",
					"subscriptionId": "subID",
					"httpProxyConfig": {
						  "httpProxy": "http-proxy",
						  "httpsProxy": "https-proxy",
						  "noProxy": [
							"domain1", "domain2"
						  ]
						}
				  },
				  "clusterNameId": "aks-cluster-b6bfc074",
				  "private": true
				}`)))
		mockClient.EXPECT().
			ExternalClusterAPIGetCluster(gomock.Any(), clusterID).
			Return(&http.Response{StatusCode: 200, Body: body, Header: map[string][]string{"Content-Type": {"json"}}}, nil)

		aksResource := resourceAKSCluster()

		val := cty.ObjectVal(map[string]cty.Value{})
		state := sdkterraform.NewInstanceStateShimmedFromValue(val, 0)
		state.ID = clusterID
		// If local credentials don't match remote, drift detection would trigger.
		// If local state has no credentials but remote has them, then the drift does exist so - there is separate test for that.
		state.Attributes[FieldClusterCredentialsId] = "9b8d0456-177b-4a3d-b162-e68030d656aa"
		// Proxy settings are only refreshed from the API for clusters with credentials.
		state.Attributes[FieldAKSClusterClientID] = "client-id"

		data := aksResource.Data(state)
		result := aksResource.ReadContext(ctx, data, provider)
		r.Nil(result)
		r.False(result.HasError())
		r.Equal(`ID = b6bfc074-a267-400f-b8f1-db0850c369b1
client_id = client-id
credentials_id = 9b8d0456-177b-4a3d-b162-e68030d656aa
http_proxy_config.# = 1
http_proxy_config.0.http_proxy = http-proxy
http_proxy_config.0.https_proxy = https-proxy
http_proxy_config.0.no_proxy.# = 2
http_proxy_config.0.no_proxy.0 = domain1
http_proxy_config.0.no_proxy.1 = domain2
kent.# = 0
organization_id = 2836f775-aaaa-eeee-bbbb-3d3c29512692
region = westeurope
Tainted = false
`, data.State().String())
	})

	t.Run("when proxy config is reset remotely, shows drift", func(t *testing.T) {
		r := require.New(t)
		mockctrl := gomock.NewController(t)
		mockClient := mock_sdk.NewMockClientInterface(mockctrl)
		provider := &ProviderConfig{
			api: &sdk.ClientWithResponses{
				ClientInterface: mockClient,
			},
		}

		body := io.NopCloser(bytes.NewReader([]byte(`{
				  "id": "b6bfc074-a267-400f-b8f1-db0850c369b1",
				  "name": "aks-cluster",
				  "organizationId": "2836f775-aaaa-eeee-bbbb-3d3c29512692",
				  "credentialsId": "9b8d0456-177b-4a3d-b162-e68030d656aa",
				  "createdAt": "2022-01-27T19:03:31.570829Z",
				  "status": "ready",
				  "agentSnapshotReceivedAt": "2022-03-21T10:33:56.192020Z",
				  "agentStatus": "online",
				  "providerType": "aks",
				  "aks": {
					"maxPodsPerNode": 100,
					"networkPlugin": "calico",
					"nodeResourceGroup": "ng",
					"region": "westeurope",
					"subscriptionId": "subID"
				  },
				  "clusterNameId": "aks-cluster-b6bfc074",
				  "private": true
				}`)))
		mockClient.EXPECT().
			ExternalClusterAPIGetCluster(gomock.Any(), clusterID).
			Return(&http.Response{StatusCode: 200, Body: body, Header: map[string][]string{"Content-Type": {"json"}}}, nil)

		aksResource := resourceAKSCluster()

		val := cty.ObjectVal(map[string]cty.Value{
			FieldAKSHttpProxyConfig: cty.ListVal([]cty.Value{
				cty.ObjectVal(map[string]cty.Value{
					FieldAKSHttpProxyDestination: cty.StringVal("http-proxy"),
				}),
			}),
		})
		state := sdkterraform.NewInstanceStateShimmedFromValue(val, 0)
		state.ID = clusterID
		// If local credentials don't match remote, drift detection would trigger.
		// If local state has no credentials but remote has them, then the drift does exist so - there is separate test for that.
		state.Attributes[FieldClusterCredentialsId] = "9b8d0456-177b-4a3d-b162-e68030d656aa"
		// Proxy settings are only refreshed from the API for clusters with credentials.
		state.Attributes[FieldAKSClusterClientID] = "client-id"

		data := aksResource.Data(state)
		result := aksResource.ReadContext(ctx, data, provider)
		r.Nil(result)
		r.False(result.HasError())
		// Note: even if the array for proxy is nil, terraform saves the length so we still have _some_ state about it below.
		r.Equal(`ID = b6bfc074-a267-400f-b8f1-db0850c369b1
client_id = client-id
credentials_id = 9b8d0456-177b-4a3d-b162-e68030d656aa
http_proxy_config.# = 0
kent.# = 0
organization_id = 2836f775-aaaa-eeee-bbbb-3d3c29512692
region = westeurope
Tainted = false
`, data.State().String())
	})

	t.Run("on credentials drift, changes client_id to trigger drift and re-apply", func(t *testing.T) {
		testCase := []struct {
			name       string
			stateValue string
			apiValue   string
		}{
			{
				name:       "empty credentials in remote",
				stateValue: "credentials-id-local",
				apiValue:   "",
			},
			{
				name:       "different credentials in remote",
				stateValue: "credentials-id-local",
				apiValue:   "credentials-id-remote",
			},
			{
				name:       "empty credentials in local but exist in remote",
				stateValue: "",
				apiValue:   "credentials-id-remote",
			},
		}

		for _, tc := range testCase {
			t.Run(tc.name, func(t *testing.T) {
				r := require.New(t)
				mockctrl := gomock.NewController(t)
				mockClient := mock_sdk.NewMockClientInterface(mockctrl)
				provider := &ProviderConfig{
					api: &sdk.ClientWithResponses{
						ClientInterface: mockClient,
					},
				}
				clientIDBeforeRead := "dummy-client-id"

				body := io.NopCloser(bytes.NewReader([]byte(fmt.Sprintf(`{"credentialsId": "%s"}`, tc.apiValue))))
				mockClient.EXPECT().
					ExternalClusterAPIGetCluster(gomock.Any(), clusterID).
					Return(&http.Response{StatusCode: 200, Body: body, Header: map[string][]string{"Content-Type": {"json"}}}, nil)

				aksResource := resourceAKSCluster()

				val := cty.ObjectVal(map[string]cty.Value{})
				state := sdkterraform.NewInstanceStateShimmedFromValue(val, 0)
				state.ID = clusterID
				state.Attributes[FieldClusterCredentialsId] = tc.stateValue
				state.Attributes[FieldAKSClusterClientID] = clientIDBeforeRead

				data := aksResource.Data(state)
				result := aksResource.ReadContext(ctx, data, provider)
				r.Nil(result)
				r.False(result.HasError())

				clientIDAfterRead := data.Get(FieldAKSClusterClientID)

				r.NotEqual(clientIDBeforeRead, clientIDAfterRead)
				r.NotEmpty(clientIDAfterRead)
			})
		}
	})

	t.Run("when credentials match, no drift should be triggered", func(t *testing.T) {
		testCase := []struct {
			name       string
			stateValue string
			apiValue   string
		}{
			{
				name:       "empty credentials in both",
				stateValue: "",
				apiValue:   "",
			},
			{
				name:       "matching credentials",
				stateValue: "credentials-id",
				apiValue:   "credentials-id",
			},
		}

		for _, tc := range testCase {
			t.Run(tc.name, func(t *testing.T) {
				r := require.New(t)
				mockctrl := gomock.NewController(t)
				mockClient := mock_sdk.NewMockClientInterface(mockctrl)
				provider := &ProviderConfig{
					api: &sdk.ClientWithResponses{
						ClientInterface: mockClient,
					},
				}
				clientIDBeforeRead := "dummy-client-id"

				body := io.NopCloser(bytes.NewReader([]byte(fmt.Sprintf(`{"credentialsId": "%s"}`, tc.apiValue))))
				mockClient.EXPECT().
					ExternalClusterAPIGetCluster(gomock.Any(), clusterID).
					Return(&http.Response{StatusCode: 200, Body: body, Header: map[string][]string{"Content-Type": {"json"}}}, nil)

				aksResource := resourceAKSCluster()

				val := cty.ObjectVal(map[string]cty.Value{})
				state := sdkterraform.NewInstanceStateShimmedFromValue(val, 0)
				state.ID = clusterID
				state.Attributes[FieldClusterCredentialsId] = tc.stateValue
				state.Attributes[FieldAKSClusterClientID] = clientIDBeforeRead

				data := aksResource.Data(state)
				result := aksResource.ReadContext(ctx, data, provider)
				r.Nil(result)
				r.False(result.HasError())

				clientIDAfterRead := data.Get(FieldAKSClusterClientID)

				r.Equal(clientIDBeforeRead, clientIDAfterRead)
				r.NotEmpty(clientIDAfterRead)
			})
		}
	})
}

func TestAKSClusterResourceUpdateContext(t *testing.T) {
	clusterID := "b6bfc074-a267-400f-b8f1-db0850c369b1"
	ctx := context.Background()

	t.Run("credentials_id special handling", func(t *testing.T) {
		t.Run("on successful update, should avoid drift on the read", func(t *testing.T) {
			r := require.New(t)
			mockctrl := gomock.NewController(t)
			mockClient := mock_sdk.NewMockClientInterface(mockctrl)
			provider := &ProviderConfig{
				api: &sdk.ClientWithResponses{
					ClientInterface: mockClient,
				},
			}

			credentialsIDAfterUpdate := "after-update-credentialsid"
			clientID := "clientID"
			updateResponse := io.NopCloser(bytes.NewReader([]byte(fmt.Sprintf(`{"credentialsId": "%s"}`, credentialsIDAfterUpdate))))
			readResponse := io.NopCloser(bytes.NewReader([]byte(fmt.Sprintf(`{"credentialsId": "%s"}`, credentialsIDAfterUpdate))))
			mockClient.EXPECT().
				ExternalClusterAPIGetCluster(gomock.Any(), clusterID).
				Return(&http.Response{StatusCode: 200, Body: readResponse, Header: map[string][]string{"Content-Type": {"json"}}}, nil)
			mockClient.EXPECT().
				ExternalClusterAPIUpdateCluster(gomock.Any(), clusterID, gomock.Any()).
				Return(&http.Response{StatusCode: 200, Body: updateResponse, Header: map[string][]string{"Content-Type": {"json"}}}, nil)

			aksResource := resourceAKSCluster()

			diff := map[string]any{
				FieldAKSClusterClientID:   clientID,
				FieldClusterCredentialsId: "before-update-credentialsid",
			}
			data := schema.TestResourceDataRaw(t, aksResource.Schema, diff)
			data.SetId(clusterID)
			diagnostics := aksResource.UpdateContext(ctx, data, provider)

			r.Empty(diagnostics)

			r.Equal(credentialsIDAfterUpdate, data.Get(FieldClusterCredentialsId))
			r.Equal(clientID, data.Get(FieldAKSClusterClientID))
		})

		t.Run("on failed update, should overwrite credentialsID to force drift on next read", func(t *testing.T) {
			r := require.New(t)
			mockctrl := gomock.NewController(t)
			mockClient := mock_sdk.NewMockClientInterface(mockctrl)
			provider := &ProviderConfig{
				api: &sdk.ClientWithResponses{
					ClientInterface: mockClient,
				},
			}

			mockClient.EXPECT().
				ExternalClusterAPIUpdateCluster(gomock.Any(), clusterID, gomock.Any()).
				Return(&http.Response{StatusCode: 400, Body: http.NoBody}, nil)

			aksResource := resourceAKSCluster()

			credentialsID := "credentialsID-before-updates"
			diff := map[string]any{
				FieldAKSClusterClientID:     "clientID",
				FieldAKSClusterTenantID:     "tenantID",
				FieldAKSClusterClientSecret: "clientSecret",
				FieldClusterCredentialsId:   credentialsID,
			}
			data := schema.TestResourceDataRaw(t, aksResource.Schema, diff)
			data.SetId(clusterID)
			diagnostics := aksResource.UpdateContext(ctx, data, provider)

			r.NotEmpty(diagnostics)

			valueAfter := data.Get(FieldClusterCredentialsId)
			r.NotEqual(credentialsID, valueAfter)
			r.Contains(valueAfter, "drift")
		})
	})

	t.Run("Saves proxy settings correctly", func(t *testing.T) {
		r := require.New(t)
		mockctrl := gomock.NewController(t)
		mockClient := mock_sdk.NewMockClientInterface(mockctrl)
		provider := &ProviderConfig{
			api: &sdk.ClientWithResponses{
				ClientInterface: mockClient,
			},
		}

		expectedHttpProxySettings := &sdk.ExternalClusterAPIUpdateClusterJSONRequestBody{
			Aks: &sdk.ExternalclusterV1UpdateAKSClusterParams{
				HttpProxyConfig: &sdk.ExternalclusterV1HttpProxyConfig{
					HttpProxy:  lo.ToPtr("http-proxy"),
					HttpsProxy: lo.ToPtr("https-proxy"),
					NoProxy:    lo.ToPtr([]string{"domain1", "domain2"}),
				},
			},
		}
		jsonHttpProxy, err := json.Marshal(expectedHttpProxySettings)
		r.NoError(err)

		readResponse := io.NopCloser(bytes.NewReader([]byte(`{"credentialsId": ""}`)))
		updateResponse := io.NopCloser(bytes.NewReader(jsonHttpProxy))
		mockClient.EXPECT().
			ExternalClusterAPIGetCluster(gomock.Any(), clusterID).
			Return(&http.Response{StatusCode: 200, Body: readResponse, Header: map[string][]string{"Content-Type": {"json"}}}, nil)
		mockClient.EXPECT().
			ExternalClusterAPIUpdateCluster(gomock.Any(), clusterID, gomock.Any()).
			DoAndReturn(func(_ context.Context, _ string, body sdk.ExternalClusterAPIUpdateClusterJSONRequestBody, _ ...sdk.RequestEditorFn) (*http.Response, error) {
				r.Equal(expectedHttpProxySettings.Aks.HttpProxyConfig.HttpsProxy, body.Aks.HttpProxyConfig.HttpsProxy)
				r.Equal(expectedHttpProxySettings.Aks.HttpProxyConfig.HttpProxy, body.Aks.HttpProxyConfig.HttpProxy)
				r.ElementsMatch(*expectedHttpProxySettings.Aks.HttpProxyConfig.NoProxy, *body.Aks.HttpProxyConfig.NoProxy)
				return &http.Response{StatusCode: 200, Body: updateResponse, Header: map[string][]string{"Content-Type": {"json"}}}, nil
			})

		aksResource := resourceAKSCluster()

		diff := map[string]any{
			FieldAKSClusterClientID:     "clientID",
			FieldAKSClusterTenantID:     "tenantID",
			FieldAKSClusterClientSecret: "clientSecret",
			FieldAKSHttpProxyConfig: []any{
				map[string]any{
					FieldAKSHttpProxyDestination:  "http-proxy",
					FieldAKSHttpsProxyDestination: "https-proxy",
					FieldAKSNoProxyDestinations:   []any{"domain1", "domain2"},
				},
			},
		}
		data := schema.TestResourceDataRaw(t, aksResource.Schema, diff)
		data.SetId(clusterID)
		diagnostics := aksResource.UpdateContext(ctx, data, provider)

		r.Empty(diagnostics)

		// Validate that the settings are populated in state as expected.
		stateProxyConfig := data.Get(FieldAKSHttpProxyConfig).([]any)
		r.NotNil(stateProxyConfig)
		r.Len(stateProxyConfig, 1)
		proxyConfigElem := stateProxyConfig[0].(map[string]any)
		r.Equal(proxyConfigElem[FieldAKSHttpProxyDestination], *expectedHttpProxySettings.Aks.HttpProxyConfig.HttpProxy)
		r.Equal(proxyConfigElem[FieldAKSHttpsProxyDestination], *expectedHttpProxySettings.Aks.HttpProxyConfig.HttpsProxy)
		r.ElementsMatch(proxyConfigElem[FieldAKSNoProxyDestinations], *expectedHttpProxySettings.Aks.HttpProxyConfig.NoProxy)
	})

	t.Run("Saves CA cert config correctly", func(t *testing.T) {
		r := require.New(t)
		mockctrl := gomock.NewController(t)
		mockClient := mock_sdk.NewMockClientInterface(mockctrl)
		provider := &ProviderConfig{
			api: &sdk.ClientWithResponses{
				ClientInterface: mockClient,
			},
		}

		caCert := "-----BEGIN CERTIFICATE-----\nMIIBxTCCAW6gAwIBAgIRAO/3k3BZ6Dx5qQ==\n-----END CERTIFICATE-----"
		encodedCaCert := base64.StdEncoding.EncodeToString([]byte(caCert))
		expectedCaCertSettings := &sdk.ExternalClusterAPIUpdateClusterJSONRequestBody{
			Aks: &sdk.ExternalclusterV1UpdateAKSClusterParams{
				CaCertConfig: &sdk.ExternalclusterV1CACertConfig{
					CaCerts: lo.ToPtr([]string{encodedCaCert}),
				},
			},
		}
		jsonCaCert, err := json.Marshal(expectedCaCertSettings)
		r.NoError(err)

		readResponse := io.NopCloser(bytes.NewReader([]byte(`{"credentialsId": ""}`)))
		updateResponse := io.NopCloser(bytes.NewReader(jsonCaCert))
		mockClient.EXPECT().
			ExternalClusterAPIGetCluster(gomock.Any(), clusterID).
			Return(&http.Response{StatusCode: 200, Body: readResponse, Header: map[string][]string{"Content-Type": {"json"}}}, nil)
		mockClient.EXPECT().
			ExternalClusterAPIUpdateCluster(gomock.Any(), clusterID, gomock.Any()).
			DoAndReturn(func(_ context.Context, _ string, body sdk.ExternalClusterAPIUpdateClusterJSONRequestBody, _ ...sdk.RequestEditorFn) (*http.Response, error) {
				r.NotNil(body.Aks.CaCertConfig)
				r.ElementsMatch(*expectedCaCertSettings.Aks.CaCertConfig.CaCerts, *body.Aks.CaCertConfig.CaCerts)
				return &http.Response{StatusCode: 200, Body: updateResponse, Header: map[string][]string{"Content-Type": {"json"}}}, nil
			})

		aksResource := resourceAKSCluster()

		diff := map[string]any{
			FieldAKSClusterClientID:     "clientID",
			FieldAKSClusterTenantID:     "tenantID",
			FieldAKSClusterClientSecret: "clientSecret",
			FieldAKSCaCertConfig: []any{
				map[string]any{
					FieldAKSCaCerts: []any{encodedCaCert},
				},
			},
			FieldClusterCredentialsId: "",
		}
		data := schema.TestResourceDataRaw(t, aksResource.Schema, diff)
		data.SetId(clusterID)
		diagnostics := aksResource.UpdateContext(ctx, data, provider)

		r.Empty(diagnostics)
	})

	t.Run("Rejects invalid base64 CA cert", func(t *testing.T) {
		r := require.New(t)
		mockctrl := gomock.NewController(t)
		mockClient := mock_sdk.NewMockClientInterface(mockctrl)
		provider := &ProviderConfig{
			api: &sdk.ClientWithResponses{
				ClientInterface: mockClient,
			},
		}

		// No API calls expected — validation fails before reaching the API.
		aksResource := resourceAKSCluster()

		diff := map[string]any{
			FieldAKSClusterClientID:     "clientID",
			FieldAKSClusterTenantID:     "tenantID",
			FieldAKSClusterClientSecret: "clientSecret",
			FieldAKSCaCertConfig: []any{
				map[string]any{
					FieldAKSCaCerts: []any{"!!!not-valid-base64!!!"},
				},
			},
			FieldClusterCredentialsId: "",
		}
		data := schema.TestResourceDataRaw(t, aksResource.Schema, diff)
		data.SetId(clusterID)
		diagnostics := aksResource.UpdateContext(ctx, data, provider)

		r.NotEmpty(diagnostics)
		r.Contains(diagnostics[0].Summary, "invalid base64")
	})

	t.Run("Rejects valid base64 but invalid PEM CA cert", func(t *testing.T) {
		r := require.New(t)
		mockctrl := gomock.NewController(t)
		mockClient := mock_sdk.NewMockClientInterface(mockctrl)
		provider := &ProviderConfig{
			api: &sdk.ClientWithResponses{
				ClientInterface: mockClient,
			},
		}

		invalidPem := base64.StdEncoding.EncodeToString([]byte("not-a-certificate"))

		// No API calls expected — validation fails before reaching the API.
		aksResource := resourceAKSCluster()

		diff := map[string]any{
			FieldAKSClusterClientID:     "clientID",
			FieldAKSClusterTenantID:     "tenantID",
			FieldAKSClusterClientSecret: "clientSecret",
			FieldAKSCaCertConfig: []any{
				map[string]any{
					FieldAKSCaCerts: []any{invalidPem},
				},
			},
			FieldClusterCredentialsId: "",
		}
		data := schema.TestResourceDataRaw(t, aksResource.Schema, diff)
		data.SetId(clusterID)
		diagnostics := aksResource.UpdateContext(ctx, data, provider)

		r.NotEmpty(diagnostics)
		r.Contains(diagnostics[0].Summary, "not a valid PEM")
	})
}

func TestAKSClusterResourceCredentialsValidation(t *testing.T) {
	ctx := context.Background()

	base := map[string]any{
		FieldAKSClusterName:              "aks-cluster",
		FieldAKSClusterRegion:            "westeurope",
		FieldAKSClusterSubscriptionID:    "subscription-id",
		FieldAKSClusterNodeResourceGroup: "node-rg",
	}

	tests := []struct {
		name        string
		credentials map[string]any
		expectedErr string
	}{
		{
			name:        "no credentials",
			credentials: map[string]any{},
		},
		{
			name: "client secret credentials",
			credentials: map[string]any{
				FieldAKSClusterClientID:     "client-id",
				FieldAKSClusterTenantID:     "tenant-id",
				FieldAKSClusterClientSecret: "client-secret",
			},
		},
		{
			name: "federation credentials",
			credentials: map[string]any{
				FieldAKSClusterClientID:     "client-id",
				FieldAKSClusterTenantID:     "tenant-id",
				FieldAKSClusterFederationID: "federation-id",
			},
		},
		{
			name: "client id without tenant id",
			credentials: map[string]any{
				FieldAKSClusterClientID:     "client-id",
				FieldAKSClusterClientSecret: "client-secret",
			},
			expectedErr: "must be specified",
		},
		{
			name: "secret without client id",
			credentials: map[string]any{
				FieldAKSClusterClientSecret: "client-secret",
			},
			expectedErr: "must be specified",
		},
		{
			name: "both secret and federation id",
			credentials: map[string]any{
				FieldAKSClusterClientID:     "client-id",
				FieldAKSClusterTenantID:     "tenant-id",
				FieldAKSClusterClientSecret: "client-secret",
				FieldAKSClusterFederationID: "federation-id",
			},
			expectedErr: "conflicts with",
		},
		{
			name: "tenant id only",
			credentials: map[string]any{
				FieldAKSClusterTenantID: "tenant-id",
			},
			expectedErr: "must be specified",
		},
		{
			name: "federation id only",
			credentials: map[string]any{
				FieldAKSClusterFederationID: "federation-id",
			},
			expectedErr: "must be specified",
		},
		{
			name: "client id without secret or federation id",
			credentials: map[string]any{
				FieldAKSClusterClientID: "client-id",
				FieldAKSClusterTenantID: "tenant-id",
			},
			expectedErr: "one of `client_secret,federation_id` must be specified",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := require.New(t)
			aksResource := resourceAKSCluster()

			raw := lo.Assign(base, tt.credentials)
			cfg := sdkterraform.NewResourceConfigRaw(raw)

			var errs []string
			for _, d := range aksResource.Validate(cfg) {
				errs = append(errs, d.Summary+": "+d.Detail)
			}
			if len(errs) == 0 {
				if _, err := aksResource.SimpleDiff(ctx, &sdkterraform.InstanceState{}, cfg, nil); err != nil {
					errs = append(errs, err.Error())
				}
			}

			if tt.expectedErr == "" {
				r.Empty(errs)
				return
			}
			r.NotEmpty(errs)
			r.Contains(fmt.Sprint(errs), tt.expectedErr)
		})
	}
}

func TestAKSClusterResourceWithoutCredentials(t *testing.T) {
	ctx := context.Background()
	clusterID := "b6bfc074-a267-400f-b8f1-db0850c369b1"

	newProvider := func(t *testing.T) (*mock_sdk.MockClientInterface, *ProviderConfig) {
		mockClient := mock_sdk.NewMockClientInterface(gomock.NewController(t))
		return mockClient, &ProviderConfig{api: &sdk.ClientWithResponses{ClientInterface: mockClient}}
	}

	t.Run("create registers the cluster with proxy settings and skips UpdateCluster", func(t *testing.T) {
		r := require.New(t)
		mockClient, provider := newProvider(t)

		mockClient.EXPECT().
			ExternalClusterAPIRegisterCluster(gomock.Any(), gomock.Any()).
			DoAndReturn(func(_ context.Context, body sdk.ExternalClusterAPIRegisterClusterJSONRequestBody, _ ...sdk.RequestEditorFn) (*http.Response, error) {
				r.Equal("subscription-id", lo.FromPtr(body.Aks.SubscriptionId))
				r.NotNil(body.Aks.HttpProxyConfig)
				r.Equal("http-proxy", lo.FromPtr(body.Aks.HttpProxyConfig.HttpProxy))
				r.ElementsMatch([]string{"domain1"}, lo.FromPtr(body.Aks.HttpProxyConfig.NoProxy))
				resp := io.NopCloser(bytes.NewReader([]byte(fmt.Sprintf(`{"id": %q, "aks": {"httpProxyConfig": {"httpProxy": "http-proxy", "noProxy": ["domain1"]}}}`, clusterID))))
				return &http.Response{StatusCode: 200, Body: resp, Header: map[string][]string{"Content-Type": {"json"}}}, nil
			})
		mockClient.EXPECT().
			ExternalClusterAPICreateClusterToken(gomock.Any(), clusterID, gomock.Any()).
			Return(&http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader([]byte(`{"token": "token"}`))), Header: map[string][]string{"Content-Type": {"json"}}}, nil)
		mockClient.EXPECT().
			ExternalClusterAPIGetCluster(gomock.Any(), clusterID).
			Return(&http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader([]byte(`{"credentialsId": ""}`))), Header: map[string][]string{"Content-Type": {"json"}}}, nil)

		aksResource := resourceAKSCluster()
		data := schema.TestResourceDataRaw(t, aksResource.Schema, map[string]any{
			FieldAKSClusterName:              "aks-cluster",
			FieldAKSClusterRegion:            "westeurope",
			FieldAKSClusterSubscriptionID:    "subscription-id",
			FieldAKSClusterNodeResourceGroup: "node-rg",
			FieldAKSHttpProxyConfig: []any{
				map[string]any{
					FieldAKSHttpProxyDestination: "http-proxy",
					FieldAKSNoProxyDestinations:  []any{"domain1"},
				},
			},
		})

		diagnostics := aksResource.CreateContext(ctx, data, provider)

		r.Empty(diagnostics)
		r.Equal(clusterID, data.Id())
		r.Equal("token", data.Get(FieldClusterToken))
		r.Empty(data.Get(FieldClusterCredentialsId))
	})

	t.Run("read does not trigger credentials drift", func(t *testing.T) {
		r := require.New(t)
		mockClient, provider := newProvider(t)

		mockClient.EXPECT().
			ExternalClusterAPIGetCluster(gomock.Any(), clusterID).
			Return(&http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader([]byte(`{"credentialsId": "added-outside-terraform"}`))), Header: map[string][]string{"Content-Type": {"json"}}}, nil)

		aksResource := resourceAKSCluster()
		state := sdkterraform.NewInstanceStateShimmedFromValue(cty.ObjectVal(map[string]cty.Value{}), 0)
		state.ID = clusterID

		data := aksResource.Data(state)
		diagnostics := aksResource.ReadContext(ctx, data, provider)

		r.Empty(diagnostics)
		r.Empty(data.Get(FieldAKSClusterClientID))
		r.Equal("added-outside-terraform", data.Get(FieldClusterCredentialsId))
	})

	t.Run("read keeps proxy and CA in state only for credentialless clusters", func(t *testing.T) {
		tests := []struct {
			name          string
			credentials   map[string]string
			expectedProxy string
		}{
			{name: "credentialless keeps state", expectedProxy: "state-proxy"},
			{
				name: "credentialed follows API",
				credentials: map[string]string{
					FieldAKSClusterClientID:     "client-id",
					FieldAKSClusterTenantID:     "tenant-id",
					FieldAKSClusterClientSecret: "client-secret",
					FieldClusterCredentialsId:   "credentials-id",
				},
				expectedProxy: "api-proxy",
			},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				r := require.New(t)
				mockClient, provider := newProvider(t)

				mockClient.EXPECT().
					ExternalClusterAPIGetCluster(gomock.Any(), clusterID).
					Return(&http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader([]byte(`{
						"credentialsId": "credentials-id",
						"aks": {"region": "westeurope", "httpProxyConfig": {"httpProxy": "api-proxy"}}
					}`))), Header: map[string][]string{"Content-Type": {"json"}}}, nil)

				aksResource := resourceAKSCluster()
				state := &sdkterraform.InstanceState{ID: clusterID, Attributes: lo.Assign(map[string]string{
					FieldAKSClusterName:               "aks-cluster",
					FieldAKSClusterRegion:             "westeurope",
					FieldAKSClusterSubscriptionID:     "subscription-id",
					FieldAKSClusterNodeResourceGroup:  "node-rg",
					"http_proxy_config.#":             "1",
					"http_proxy_config.0.http_proxy":  "state-proxy",
					"http_proxy_config.0.https_proxy": "",
					"http_proxy_config.0.no_proxy.#":  "0",
				}, tt.credentials)}

				data := aksResource.Data(state)
				diagnostics := aksResource.ReadContext(ctx, data, provider)

				r.Empty(diagnostics)
				r.Equal(tt.expectedProxy, data.Get("http_proxy_config.0.http_proxy"))

				// The refreshed state plans clean against the same configuration.
				cfg := map[string]any{
					FieldAKSClusterName:              "aks-cluster",
					FieldAKSClusterRegion:            "westeurope",
					FieldAKSClusterSubscriptionID:    "subscription-id",
					FieldAKSClusterNodeResourceGroup: "node-rg",
					FieldAKSHttpProxyConfig:          []any{map[string]any{FieldAKSHttpProxyDestination: tt.expectedProxy}},
				}
				if tt.credentials != nil {
					cfg[FieldAKSClusterClientID] = "client-id"
					cfg[FieldAKSClusterTenantID] = "tenant-id"
					cfg[FieldAKSClusterClientSecret] = "client-secret"
				}
				_, err := aksResource.SimpleDiff(ctx, data.State(), sdkterraform.NewResourceConfigRaw(cfg), nil)
				r.NoError(err)
			})
		}
	})

	t.Run("read populates kent status", func(t *testing.T) {
		r := require.New(t)
		mockClient, provider := newProvider(t)

		mockClient.EXPECT().
			ExternalClusterAPIGetCluster(gomock.Any(), clusterID).
			Return(&http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader([]byte(`{
				"credentialsId": "",
				"attributes": {"karpenter": {"controllerMode": "MANAGED_OUT_OF_BAND", "kentEligibility": "ELIGIBLE"}}
			}`))), Header: map[string][]string{"Content-Type": {"json"}}}, nil)

		aksResource := resourceAKSCluster()
		state := sdkterraform.NewInstanceStateShimmedFromValue(cty.ObjectVal(map[string]cty.Value{}), 0)
		state.ID = clusterID

		data := aksResource.Data(state)
		diagnostics := aksResource.ReadContext(ctx, data, provider)

		r.Empty(diagnostics)
		r.Equal("ELIGIBLE", data.Get("kent.0.eligibility"))
		r.Equal("MANAGED_OUT_OF_BAND", data.Get("kent.0.controller_mode"))
		r.Empty(data.Get("kent.0.karpenter_version"))
	})

	t.Run("update refused by apply-time guard keeps state unchanged", func(t *testing.T) {
		tests := []struct {
			name        string
			state       map[string]string
			config      map[string]any
			expectedErr string
		}{
			{
				name: "credentials removed",
				state: map[string]string{
					FieldAKSClusterClientID:     "client-id",
					FieldAKSClusterTenantID:     "tenant-id",
					FieldAKSClusterClientSecret: "client-secret",
				},
				config:      map[string]any{},
				expectedErr: "credentials can't be removed",
			},
			{
				name:  "node resource group changed",
				state: map[string]string{FieldAKSClusterNodeResourceGroup: "node-rg"},
				config: map[string]any{
					FieldAKSClusterNodeResourceGroup: "other-rg",
				},
				expectedErr: "can't be changed on a cluster without credentials",
			},
			{
				name:   "node resource group changed only in case",
				state:  map[string]string{FieldAKSClusterNodeResourceGroup: "node-rg"},
				config: map[string]any{FieldAKSClusterNodeResourceGroup: "NODE-RG"},
			},
			{
				name:  "proxy settings added",
				state: map[string]string{},
				config: map[string]any{
					FieldAKSHttpProxyConfig: []any{map[string]any{FieldAKSHttpProxyDestination: "http-proxy"}},
				},
				expectedErr: "can't be changed on a cluster without credentials",
			},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				r := require.New(t)
				mockClient, provider := newProvider(t)
				// Only the accepted update reads the cluster back.
				mockClient.EXPECT().
					ExternalClusterAPIGetCluster(gomock.Any(), clusterID).
					DoAndReturn(func(context.Context, string, ...sdk.RequestEditorFn) (*http.Response, error) {
						return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader([]byte(`{}`))), Header: map[string][]string{"Content-Type": {"json"}}}, nil
					}).
					MaxTimes(1)

				aksResource := resourceAKSCluster()
				state := sdkterraform.NewInstanceStateShimmedFromValue(cty.ObjectVal(map[string]cty.Value{}), 0)
				state.ID = clusterID
				for k, v := range tt.state {
					state.Attributes[k] = v
				}

				sm := schema.InternalMap(aksResource.Schema)
				diff, err := sm.Diff(ctx, state, sdkterraform.NewResourceConfigRaw(tt.config), nil, nil, true)
				r.NoError(err)
				data, err := sm.Data(state, diff)
				r.NoError(err)

				diagnostics := aksResource.UpdateContext(ctx, data, provider)

				if tt.expectedErr == "" {
					r.Empty(diagnostics)
					return
				}
				r.NotEmpty(diagnostics)
				r.Contains(diagnostics[0].Summary, tt.expectedErr)
				for k, v := range tt.state {
					r.Equal(v, data.State().Attributes[k])
				}
				r.Empty(data.State().Attributes[FieldAKSHttpProxyConfig+".#"])
			})
		}
	})

	t.Run("read tolerates omitted credentialsId", func(t *testing.T) {
		r := require.New(t)
		mockClient, provider := newProvider(t)

		mockClient.EXPECT().
			ExternalClusterAPIGetCluster(gomock.Any(), clusterID).
			Return(&http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader([]byte(`{}`))), Header: map[string][]string{"Content-Type": {"json"}}}, nil)

		aksResource := resourceAKSCluster()
		state := sdkterraform.NewInstanceStateShimmedFromValue(cty.ObjectVal(map[string]cty.Value{}), 0)
		state.ID = clusterID

		data := aksResource.Data(state)
		diagnostics := aksResource.ReadContext(ctx, data, provider)

		r.Empty(diagnostics)
		r.Empty(data.Get(FieldClusterCredentialsId))
	})
}

func TestAKSClusterResourceCreateWithoutCredentialsWarnings(t *testing.T) {
	ctx := context.Background()
	clusterID := "b6bfc074-a267-400f-b8f1-db0850c369b1"
	caCert := base64.StdEncoding.EncodeToString([]byte("-----BEGIN CERTIFICATE-----\nMIIBxTCCAW6gAwIBAgIRAO/3k3BZ6Dx5qQ==\n-----END CERTIFICATE-----"))
	caCert2 := base64.StdEncoding.EncodeToString([]byte("-----BEGIN CERTIFICATE-----\nMIIBxTCCAW6gAwIBAgIRAO/3k3BZ6Dx5qA==\n-----END CERTIFICATE-----"))

	tests := []struct {
		name             string
		config           map[string]any
		registered       string
		expectedCACerts  []string
		expectedWarnings []string
	}{
		{
			name:       "new cluster",
			registered: fmt.Sprintf(`{"id": %q}`, clusterID),
		},
		{
			name: "existing cluster with equivalent settings",
			config: map[string]any{
				FieldAKSHttpProxyConfig: []any{map[string]any{FieldAKSHttpProxyDestination: "http-proxy"}},
			},
			registered: fmt.Sprintf(`{"id": %q, "aks": {"httpProxyConfig": {"httpProxy": "http-proxy", "noProxy": []}, "caCertConfig": {"caCerts": []}}}`, clusterID),
		},
		{
			name: "existing cluster with reordered no_proxy and CA certs",
			config: map[string]any{
				FieldAKSHttpProxyConfig: []any{map[string]any{FieldAKSNoProxyDestinations: []any{"a", "b"}}},
				FieldAKSCaCertConfig:    []any{map[string]any{FieldAKSCaCerts: []any{caCert, caCert2}}},
			},
			registered:      fmt.Sprintf(`{"id": %q, "aks": {"httpProxyConfig": {"noProxy": ["b", "a"]}, "caCertConfig": {"caCerts": [%q, %q]}}}`, clusterID, caCert2, caCert),
			expectedCACerts: []string{caCert, caCert2},
		},
		{
			name: "existing cluster with different proxy",
			config: map[string]any{
				FieldAKSHttpProxyConfig: []any{map[string]any{FieldAKSHttpProxyDestination: "http-proxy"}},
			},
			registered:       fmt.Sprintf(`{"id": %q, "aks": {"httpProxyConfig": {"httpProxy": "other-proxy"}}}`, clusterID),
			expectedWarnings: []string{"different proxy or CA settings"},
		},
		{
			name: "existing cluster with different CA certs",
			config: map[string]any{
				FieldAKSCaCertConfig: []any{map[string]any{FieldAKSCaCerts: []any{caCert}}},
			},
			registered:       fmt.Sprintf(`{"id": %q}`, clusterID),
			expectedCACerts:  []string{caCert},
			expectedWarnings: []string{"different proxy or CA settings"},
		},
		{
			name:             "existing cluster with credentials",
			registered:       fmt.Sprintf(`{"id": %q, "credentialsId": "credentials-id"}`, clusterID),
			expectedWarnings: []string{"already has cloud credentials"},
		},
		{
			name: "existing cluster with credentials and different proxy",
			config: map[string]any{
				FieldAKSHttpProxyConfig: []any{map[string]any{FieldAKSHttpProxyDestination: "http-proxy"}},
			},
			registered:       fmt.Sprintf(`{"id": %q, "credentialsId": "credentials-id"}`, clusterID),
			expectedWarnings: []string{"already has cloud credentials", "different proxy or CA settings"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := require.New(t)
			mockClient := mock_sdk.NewMockClientInterface(gomock.NewController(t))
			provider := &ProviderConfig{api: &sdk.ClientWithResponses{ClientInterface: mockClient}}
			jsonHeader := map[string][]string{"Content-Type": {"json"}}

			// No UpdateCluster call is expected: the strict mock fails the test if one is made.
			mockClient.EXPECT().
				ExternalClusterAPIRegisterCluster(gomock.Any(), gomock.Any()).
				DoAndReturn(func(_ context.Context, body sdk.ExternalClusterAPIRegisterClusterJSONRequestBody, _ ...sdk.RequestEditorFn) (*http.Response, error) {
					var gotCACerts []string
					if body.Aks.CaCertConfig != nil {
						gotCACerts = lo.FromPtr(body.Aks.CaCertConfig.CaCerts)
					}
					r.Equal(tt.expectedCACerts, gotCACerts)
					return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader([]byte(tt.registered))), Header: jsonHeader}, nil
				})
			mockClient.EXPECT().
				ExternalClusterAPICreateClusterToken(gomock.Any(), clusterID, gomock.Any()).
				Return(&http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader([]byte(`{"token": "token"}`))), Header: jsonHeader}, nil)
			mockClient.EXPECT().
				ExternalClusterAPIGetCluster(gomock.Any(), clusterID).
				Return(&http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader([]byte(tt.registered))), Header: jsonHeader}, nil)

			aksResource := resourceAKSCluster()
			raw := lo.Assign(map[string]any{
				FieldAKSClusterName:              "aks-cluster",
				FieldAKSClusterRegion:            "westeurope",
				FieldAKSClusterSubscriptionID:    "subscription-id",
				FieldAKSClusterNodeResourceGroup: "node-rg",
			}, tt.config)
			data := schema.TestResourceDataRaw(t, aksResource.Schema, raw)

			diagnostics := aksResource.CreateContext(ctx, data, provider)

			r.Equal(clusterID, data.Id())
			r.Len(diagnostics, len(tt.expectedWarnings))
			for i, want := range tt.expectedWarnings {
				r.Equal(diag.Warning, diagnostics[i].Severity)
				r.Contains(diagnostics[i].Summary+diagnostics[i].Detail, want)
			}
		})
	}
}

func TestAKSClusterResourceCreateWithCredentials(t *testing.T) {
	r := require.New(t)
	ctx := context.Background()
	clusterID := "b6bfc074-a267-400f-b8f1-db0850c369b1"
	caCert := base64.StdEncoding.EncodeToString([]byte("-----BEGIN CERTIFICATE-----\nMIIBxTCCAW6gAwIBAgIRAO/3k3BZ6Dx5qQ==\n-----END CERTIFICATE-----"))
	jsonHeader := map[string][]string{"Content-Type": {"json"}}

	mockClient := mock_sdk.NewMockClientInterface(gomock.NewController(t))
	provider := &ProviderConfig{api: &sdk.ClientWithResponses{ClientInterface: mockClient}}

	mockClient.EXPECT().
		ExternalClusterAPIRegisterCluster(gomock.Any(), gomock.Any()).
		DoAndReturn(func(_ context.Context, body sdk.ExternalClusterAPIRegisterClusterJSONRequestBody, _ ...sdk.RequestEditorFn) (*http.Response, error) {
			r.Equal("http-proxy", lo.FromPtr(body.Aks.HttpProxyConfig.HttpProxy))
			r.Equal([]string{caCert}, lo.FromPtr(body.Aks.CaCertConfig.CaCerts))
			return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader([]byte(fmt.Sprintf(`{"id": %q}`, clusterID)))), Header: jsonHeader}, nil
		})
	mockClient.EXPECT().
		ExternalClusterAPICreateClusterToken(gomock.Any(), clusterID, gomock.Any()).
		Return(&http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader([]byte(`{"token": "token"}`))), Header: jsonHeader}, nil)
	mockClient.EXPECT().
		ExternalClusterAPIUpdateCluster(gomock.Any(), clusterID, gomock.Any()).
		DoAndReturn(func(_ context.Context, _ string, body sdk.ExternalClusterAPIUpdateClusterJSONRequestBody, _ ...sdk.RequestEditorFn) (*http.Response, error) {
			wantCredentials, err := sdk.ToCloudCredentialsAzure("client-id", "client-secret", "", "tenant-id", "subscription-id")
			r.NoError(err)
			r.Equal(wantCredentials, lo.FromPtr(body.Credentials))
			r.Equal("http-proxy", lo.FromPtr(body.Aks.HttpProxyConfig.HttpProxy))
			r.Equal([]string{caCert}, lo.FromPtr(body.Aks.CaCertConfig.CaCerts))
			return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader([]byte(`{"credentialsId": "credentials-id"}`))), Header: jsonHeader}, nil
		})
	mockClient.EXPECT().
		ExternalClusterAPIGetCluster(gomock.Any(), clusterID).
		Return(&http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader([]byte(`{"credentialsId": "credentials-id"}`))), Header: jsonHeader}, nil)

	aksResource := resourceAKSCluster()
	data := schema.TestResourceDataRaw(t, aksResource.Schema, map[string]any{
		FieldAKSClusterName:              "aks-cluster",
		FieldAKSClusterRegion:            "westeurope",
		FieldAKSClusterSubscriptionID:    "subscription-id",
		FieldAKSClusterNodeResourceGroup: "node-rg",
		FieldAKSClusterClientID:          "client-id",
		FieldAKSClusterTenantID:          "tenant-id",
		FieldAKSClusterClientSecret:      "client-secret",
		FieldAKSHttpProxyConfig:          []any{map[string]any{FieldAKSHttpProxyDestination: "http-proxy"}},
		FieldAKSCaCertConfig:             []any{map[string]any{FieldAKSCaCerts: []any{caCert}}},
	})

	diagnostics := aksResource.CreateContext(ctx, data, provider)

	r.Empty(diagnostics)
	r.Equal(clusterID, data.Id())
}

func TestAKSClusterResourceCustomizeDiff(t *testing.T) {
	ctx := context.Background()
	clusterID := "b6bfc074-a267-400f-b8f1-db0850c369b1"
	// Value the SDK uses to mark config values as unknown at plan time.
	const unknown = "74D93920-ED26-11E3-AC10-0800200C9A66"

	baseState := map[string]string{
		FieldAKSClusterName:              "aks-cluster",
		FieldAKSClusterRegion:            "westeurope",
		FieldAKSClusterSubscriptionID:    "subscription-id",
		FieldAKSClusterNodeResourceGroup: "node-rg",
	}
	credentialsState := map[string]string{
		FieldAKSClusterClientID:     "client-id",
		FieldAKSClusterTenantID:     "tenant-id",
		FieldAKSClusterClientSecret: "client-secret",
	}
	baseConfig := map[string]any{
		FieldAKSClusterName:              "aks-cluster",
		FieldAKSClusterRegion:            "westeurope",
		FieldAKSClusterSubscriptionID:    "subscription-id",
		FieldAKSClusterNodeResourceGroup: "node-rg",
	}
	credentialsConfig := map[string]any{
		FieldAKSClusterClientID:     "client-id",
		FieldAKSClusterTenantID:     "tenant-id",
		FieldAKSClusterClientSecret: "client-secret",
	}
	proxyConfig := func(proxy string) map[string]any {
		return map[string]any{FieldAKSHttpProxyConfig: []any{map[string]any{FieldAKSHttpProxyDestination: proxy}}}
	}

	tests := []struct {
		name        string
		id          string
		state       map[string]string
		config      map[string]any
		expectedErr string
		// Attributes the plan marks as forcing replacement.
		expectedRequiresNew []string
	}{
		{
			name:   "create or tainted replacement without credentials but with proxy",
			config: lo.Assign(baseConfig, proxyConfig("http-proxy")),
		},
		{
			name:        "credentials removed",
			id:          clusterID,
			state:       lo.Assign(baseState, credentialsState),
			config:      baseConfig,
			expectedErr: "terraform taint",
		},
		{
			name:   "credentials unknown",
			id:     clusterID,
			state:  lo.Assign(baseState, credentialsState),
			config: lo.Assign(baseConfig, map[string]any{FieldAKSClusterClientID: unknown}),
		},
		{
			name:   "credentialed cluster changes proxy",
			id:     clusterID,
			state:  lo.Assign(baseState, credentialsState),
			config: lo.Assign(baseConfig, credentialsConfig, proxyConfig("http-proxy")),
		},
		{
			name:   "credentialless cluster unchanged",
			id:     clusterID,
			state:  baseState,
			config: baseConfig,
		},
		{
			name: "credentialless cluster config matches API with omitted no_proxy",
			id:   clusterID,
			state: lo.Assign(baseState, map[string]string{
				"http_proxy_config.#":             "1",
				"http_proxy_config.0.http_proxy":  "http-proxy",
				"http_proxy_config.0.https_proxy": "",
				"http_proxy_config.0.no_proxy.#":  "0",
				"ca_cert_config.#":                "0",
			}),
			config: lo.Assign(baseConfig, proxyConfig("http-proxy")),
		},
		{
			name:        "credentialless cluster gets proxy",
			id:          clusterID,
			state:       baseState,
			config:      lo.Assign(baseConfig, proxyConfig("http-proxy")),
			expectedErr: "can't be changed on a cluster registered without credentials",
		},
		{
			name:  "credentialless cluster gets CA certs",
			id:    clusterID,
			state: baseState,
			config: lo.Assign(baseConfig, map[string]any{
				FieldAKSCaCertConfig: []any{map[string]any{FieldAKSCaCerts: []any{"cert"}}},
			}),
			expectedErr: "can't be changed on a cluster registered without credentials",
		},
		{
			name:                "credentialless cluster changes subscription",
			id:                  clusterID,
			state:               baseState,
			config:              lo.Assign(baseConfig, map[string]any{FieldAKSClusterSubscriptionID: "other-subscription"}),
			expectedRequiresNew: []string{FieldAKSClusterSubscriptionID},
		},
		{
			name:                "credentialless cluster changes node resource group",
			id:                  clusterID,
			state:               baseState,
			config:              lo.Assign(baseConfig, map[string]any{FieldAKSClusterNodeResourceGroup: "other-rg"}),
			expectedRequiresNew: []string{FieldAKSClusterNodeResourceGroup},
		},
		{
			name:  "credentialless cluster changes subscription and proxy",
			id:    clusterID,
			state: baseState,
			config: lo.Assign(baseConfig, proxyConfig("http-proxy"),
				map[string]any{FieldAKSClusterSubscriptionID: "other-subscription"}),
			expectedRequiresNew: []string{FieldAKSClusterSubscriptionID},
		},
		{
			name:                "credentialless cluster changes only the case of node resource group",
			id:                  clusterID,
			state:               baseState,
			config:              lo.Assign(baseConfig, map[string]any{FieldAKSClusterNodeResourceGroup: "NODE-RG"}),
			expectedRequiresNew: nil,
		},
		{
			name:                "credentialed cluster changes subscription",
			id:                  clusterID,
			state:               lo.Assign(baseState, credentialsState),
			config:              lo.Assign(baseConfig, credentialsConfig, map[string]any{FieldAKSClusterSubscriptionID: "other-subscription"}),
			expectedRequiresNew: nil,
		},
		{
			name:                "credentials added together with subscription change",
			id:                  clusterID,
			state:               baseState,
			config:              lo.Assign(baseConfig, credentialsConfig, map[string]any{FieldAKSClusterSubscriptionID: "other-subscription"}),
			expectedRequiresNew: []string{FieldAKSClusterSubscriptionID},
		},
		{
			name:                "credentials added together with node resource group change",
			id:                  clusterID,
			state:               baseState,
			config:              lo.Assign(baseConfig, credentialsConfig, map[string]any{FieldAKSClusterNodeResourceGroup: "other-rg"}),
			expectedRequiresNew: []string{FieldAKSClusterNodeResourceGroup},
		},
		{
			name:   "credentials added together with proxy",
			id:     clusterID,
			state:  baseState,
			config: lo.Assign(baseConfig, credentialsConfig, proxyConfig("http-proxy")),
		},
		{
			name:                "credentials removed together with subscription change",
			id:                  clusterID,
			state:               lo.Assign(baseState, credentialsState),
			config:              lo.Assign(baseConfig, map[string]any{FieldAKSClusterSubscriptionID: "other-subscription"}),
			expectedRequiresNew: []string{FieldAKSClusterSubscriptionID},
		},
		{
			name:                "credentials removed together with name change",
			id:                  clusterID,
			state:               lo.Assign(baseState, credentialsState),
			config:              lo.Assign(baseConfig, map[string]any{FieldAKSClusterName: "other-name"}),
			expectedRequiresNew: []string{FieldAKSClusterName},
		},
		{
			name:                "credentialless cluster changes name and proxy",
			id:                  clusterID,
			state:               baseState,
			config:              lo.Assign(baseConfig, proxyConfig("http-proxy"), map[string]any{FieldAKSClusterName: "other-name"}),
			expectedRequiresNew: []string{FieldAKSClusterName},
		},
		{
			name:   "credentialless cluster subscription unknown",
			id:     clusterID,
			state:  baseState,
			config: lo.Assign(baseConfig, map[string]any{FieldAKSClusterSubscriptionID: unknown}),
		},
		{
			name:   "credentialless cluster proxy unknown",
			id:     clusterID,
			state:  baseState,
			config: lo.Assign(baseConfig, proxyConfig(unknown)),
		},
		{
			name:   "credentials added to credentialless cluster together with proxy",
			id:     clusterID,
			state:  baseState,
			config: lo.Assign(baseConfig, credentialsConfig, proxyConfig("http-proxy")),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := require.New(t)
			aksResource := resourceAKSCluster()
			state := &sdkterraform.InstanceState{ID: tt.id, Attributes: tt.state}

			// SimpleDiff is the path the SDK takes when Terraform plans a resource change.
			diff, err := aksResource.SimpleDiff(ctx, state, sdkterraform.NewResourceConfigRaw(tt.config), nil)

			if tt.expectedErr != "" {
				r.ErrorContains(err, tt.expectedErr)
				return
			}
			r.NoError(err)
			if tt.id == "" {
				return
			}
			var requiresNew []string
			for k, attr := range diff.Attributes {
				if attr != nil && attr.RequiresNew {
					requiresNew = append(requiresNew, k)
				}
			}
			r.ElementsMatch(tt.expectedRequiresNew, requiresNew)
		})
	}
}

func TestAccAKS_ResourceAKSCluster(t *testing.T) {
	rName := fmt.Sprintf("%v-node-cfg-aks-%v", ResourcePrefix, acctest.RandString(8))
	const (
		clusterResourceName  = "castai_aks_cluster.test"
		clusterName          = "terraform-tests-december-2025"
		resourceGroupName    = "terraform-tests-december-2025"
		nodeConfResourceName = "castai_node_configuration.test"
	)

	resource.Test(t, resource.TestCase{
		PreCheck:          func() { testAccPreCheck(t) },
		ProviderFactories: providerFactories,
		// Destroy of the cluster is not working properly. Cluster wasn't full onboarded and it's getting destroyed.
		// https://castai.atlassian.net/browse/CORE-2868 should solve the issue
		//CheckDestroy:      testAccCheckAKSClusterDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccAKSWithClientSecretConfig(clusterName),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(clusterResourceName, "name", clusterName),
					resource.TestCheckResourceAttrSet(clusterResourceName, "credentials_id"),
					resource.TestCheckResourceAttr(clusterResourceName, "region", "westeurope"),
					resource.TestCheckResourceAttrSet(clusterResourceName, "cluster_token"),
				),
			},
			{
				Config: testAccAKSWithFederationIDConfig(clusterName),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(clusterResourceName, "name", clusterName),
					resource.TestCheckResourceAttrSet(clusterResourceName, "credentials_id"),
					resource.TestCheckResourceAttr(clusterResourceName, "region", "westeurope"),
					resource.TestCheckResourceAttrSet(clusterResourceName, "cluster_token"),
				),
			},
			{
				Config: testAccAKSNodeConfigurationConfig(rName, clusterName, resourceGroupName),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(nodeConfResourceName, "name", rName),
					resource.TestCheckResourceAttr(nodeConfResourceName, "disk_cpu_ratio", "35"),
					resource.TestCheckResourceAttr(nodeConfResourceName, "min_disk_size", "122"),
					resource.TestCheckResourceAttr(nodeConfResourceName, "aks.0.max_pods_per_node", "31"),
					resource.TestCheckResourceAttr(nodeConfResourceName, "aks.0.aks_image_family", "ubuntu"),
					resource.TestCheckResourceAttr(nodeConfResourceName, "aks.0.accelerated_networking", ""),
					resource.TestCheckResourceAttr(nodeConfResourceName, "eks.#", "0"),
					resource.TestCheckResourceAttr(nodeConfResourceName, "kops.#", "0"),
					resource.TestCheckResourceAttr(nodeConfResourceName, "gke.#", "0"),
				),
			},
			{
				Config: testAccAKSNodeConfigurationConfigWithEphemeral(rName, clusterName, resourceGroupName),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(nodeConfResourceName, "name", rName),
					resource.TestCheckResourceAttr(nodeConfResourceName, "disk_cpu_ratio", "35"),
					resource.TestCheckResourceAttr(nodeConfResourceName, "min_disk_size", "122"),
					resource.TestCheckResourceAttr(nodeConfResourceName, "aks.0.max_pods_per_node", "31"),
					resource.TestCheckResourceAttr(nodeConfResourceName, "aks.0.aks_image_family", "ubuntu"),
					resource.TestCheckResourceAttr(nodeConfResourceName, "eks.#", "0"),
					resource.TestCheckResourceAttr(nodeConfResourceName, "kops.#", "0"),
					resource.TestCheckResourceAttr(nodeConfResourceName, "gke.#", "0"),
					resource.TestCheckResourceAttr(nodeConfResourceName, "aks.0.ephemeral_os_disk.#", "1"),
				),
			},
			{
				Config: testAccAKSNodeConfigurationConfigWithEphemeralNVME(rName, clusterName, resourceGroupName),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(nodeConfResourceName, "name", rName),
					resource.TestCheckResourceAttr(nodeConfResourceName, "disk_cpu_ratio", "35"),
					resource.TestCheckResourceAttr(nodeConfResourceName, "min_disk_size", "122"),
					resource.TestCheckResourceAttr(nodeConfResourceName, "aks.0.max_pods_per_node", "31"),
					resource.TestCheckResourceAttr(nodeConfResourceName, "aks.0.aks_image_family", "ubuntu"),
					resource.TestCheckResourceAttr(nodeConfResourceName, "eks.#", "0"),
					resource.TestCheckResourceAttr(nodeConfResourceName, "kops.#", "0"),
					resource.TestCheckResourceAttr(nodeConfResourceName, "gke.#", "0"),
					resource.TestCheckResourceAttr(nodeConfResourceName, "aks.0.ephemeral_os_disk.#", "1"),
					resource.TestCheckResourceAttr(nodeConfResourceName, "aks.0.ephemeral_os_disk.0.placement", "nvmeDisk"),
				),
			},
			{
				Config: testAccAKSNodeConfigurationUpdated(rName, clusterName, resourceGroupName),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(nodeConfResourceName, "name", rName),
					resource.TestCheckResourceAttr(nodeConfResourceName, "disk_cpu_ratio", "0"),
					resource.TestCheckResourceAttr(nodeConfResourceName, "min_disk_size", "121"),
					resource.TestCheckResourceAttr(nodeConfResourceName, "aks.0.max_pods_per_node", "32"),
					resource.TestCheckResourceAttr(nodeConfResourceName, "aks.0.aks_image_family", "azure-linux"),
					resource.TestCheckResourceAttr(nodeConfResourceName, "aks.0.ephemeral_os_disk.0.placement", "cacheDisk"),
					resource.TestCheckResourceAttr(nodeConfResourceName, "aks.0.loadbalancers.0.name", "test-lb"),
					resource.TestCheckResourceAttr(nodeConfResourceName, "aks.0.loadbalancers.0.ip_based_backend_pools.0.name", "test"),
					resource.TestCheckResourceAttr(nodeConfResourceName, "aks.0.network_security_group", "/subscriptions/00000000-0000-0000-0000-000000000000/resourceGroups/rg/providers/Microsoft.Network/networkSecurityGroups/test-nsg"),
					resource.TestCheckResourceAttr(nodeConfResourceName, "aks.0.application_security_groups.0", "/subscriptions/00000000-0000-0000-0000-000000000000/resourceGroups/rg/providers/Microsoft.Network/applicationSecurityGroups/test-asg"),
					resource.TestCheckResourceAttr(nodeConfResourceName, "aks.0.public_ip.0.public_ip_prefix", "/subscriptions/00000000-0000-0000-0000-000000000000/resourceGroups/rg/providers/Microsoft.Network/publicIPAddresses/test-ip"),
					resource.TestCheckResourceAttr(nodeConfResourceName, "aks.0.public_ip.0.tags.FirstPartyUsage", "something"),
					resource.TestCheckResourceAttr(nodeConfResourceName, "aks.0.public_ip.0.idle_timeout_in_minutes", "10"),
					resource.TestCheckResourceAttr(nodeConfResourceName, "aks.0.accelerated_networking", "disabled"),
					resource.TestCheckResourceAttr(nodeConfResourceName, "eks.#", "0"),
					resource.TestCheckResourceAttr(nodeConfResourceName, "kops.#", "0"),
					resource.TestCheckResourceAttr(nodeConfResourceName, "gke.#", "0"),
				),
			},
		},
		ExternalProviders: map[string]resource.ExternalProvider{
			"azurerm": {
				Source:            "hashicorp/azurerm",
				VersionConstraint: "~> 3.7.0",
			},
			"azuread": {
				Source:            "hashicorp/azuread",
				VersionConstraint: "~> 2.22.0",
			},
		},
	})
}

func TestAccAKS_ResourceAKSClusterWithoutCredentials(t *testing.T) {
	clusterName := fmt.Sprintf("%v-aks-nocreds-%v", ResourcePrefix, acctest.RandString(8))
	const clusterResourceName = "castai_aks_cluster.test"

	resource.Test(t, resource.TestCase{
		PreCheck:          func() { testAccPreCheck(t) },
		ProviderFactories: providerFactories,
		Steps: []resource.TestStep{
			{
				Config: testAccAKSWithoutCredentialsConfig(clusterName),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(clusterResourceName, "name", clusterName),
					resource.TestCheckResourceAttr(clusterResourceName, "region", "westeurope"),
					resource.TestCheckResourceAttr(clusterResourceName, "credentials_id", ""),
					resource.TestCheckNoResourceAttr(clusterResourceName, "client_id"),
					resource.TestCheckResourceAttrSet(clusterResourceName, "cluster_token"),
				),
			},
		},
	})
}

func testAccAKSWithoutCredentialsConfig(clusterName string) string {
	subscriptionID := os.Getenv("ARM_SUBSCRIPTION_ID")
	return fmt.Sprintf(`
resource "castai_aks_cluster" "test" {
  name                = %[1]q
  region              = "westeurope"
  subscription_id     = %[2]q
  node_resource_group = "%[1]s-ng"
}
`, clusterName, subscriptionID)
}

func testAccAKSWithClientSecretConfig(clusterName string) string {
	subscriptionID := os.Getenv("ARM_SUBSCRIPTION_ID")
	tenantID := os.Getenv("ARM_TENANT_ID")
	clientID := os.Getenv("ARM_CLIENT_ID")
	clientSecret := os.Getenv("ARM_CLIENT_SECRET")
	return fmt.Sprintf(`
resource "castai_aks_cluster" "test" {
  name            = %[1]q

  region          = "westeurope"
  subscription_id = %[2]q
  tenant_id       = %[3]q
  client_id       = %[4]q
  client_secret   = %[5]q
  node_resource_group = "%[1]s-ng"

  timeouts {
    delete = "30m"
  }
}

`, clusterName, subscriptionID, tenantID, clientID, clientSecret)
}

func testAccAKSWithFederationIDConfig(clusterName string) string {
	subscriptionID := os.Getenv("ARM_SUBSCRIPTION_ID")
	federationID := os.Getenv("AZURE_TF_ACCEPTANCE_TEST_FEDERATION_ID")
	tenantID := os.Getenv("AZURE_TF_ACCEPTANCE_TEST_ARM_TENANT_ID")
	clientID := os.Getenv("AZURE_TF_ACCEPTANCE_TEST_FEDERATION_CLIENT_ID")

	return fmt.Sprintf(`
data "castai_impersonation_service_account" "imp" {
  provider_type = "aks"
}

resource "castai_aks_cluster" "test" {
  name = %[3]q

  region              = "westeurope"
  subscription_id     = %[1]q
  tenant_id           = %[4]q
  client_id           = %[5]q
  federation_id       = %[2]q
  node_resource_group = "%[3]s-ng"

  timeouts {
    delete = "30m"
  }
}
`, subscriptionID, federationID, clusterName, tenantID, clientID)
}
