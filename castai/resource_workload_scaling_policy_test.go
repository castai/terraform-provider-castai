package castai

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/golang/mock/gomock"
	"github.com/hashicorp/go-cty/cty"
	"github.com/hashicorp/terraform-plugin-sdk/v2/diag"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/acctest"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	sdkterraform "github.com/hashicorp/terraform-plugin-sdk/v2/terraform"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/samber/lo"
	"github.com/stretchr/testify/require"

	"github.com/castai/terraform-provider-castai/castai/sdk"
	mock_sdk "github.com/castai/terraform-provider-castai/castai/sdk/mock"
)

func TestAccGKE_ResourceWorkloadScalingPolicy(t *testing.T) {
	rName := fmt.Sprintf("%v-policy-%v", ResourcePrefix, acctest.RandString(8))
	resourceName := "castai_workload_scaling_policy.test"
	clusterName := "tf-core-acc-20230723"
	projectID := os.Getenv("GOOGLE_PROJECT_ID")

	resource.Test(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			if os.Getenv("CASTAI_GCP_CREDENTIALS") == "" {
				t.Skipf("missing required env var: CASTAI_GCP_CREDENTIALS")
			}
			cleanupLeftoverHelmReleases(t)
		},
		ProviderFactories: providerFactories,
		CheckDestroy:      testAccCheckScalingPolicyDestroy,
		Steps: []resource.TestStep{
			{
				Config: scalingPolicyConfig(clusterName, projectID, rName),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(resourceName, "name", rName),
					resource.TestCheckResourceAttr(resourceName, "apply_type", "IMMEDIATE"),
					resource.TestCheckResourceAttr(resourceName, "management_option", "READ_ONLY"),
					resource.TestCheckResourceAttr(resourceName, "excluded_containers.0", "a"),
					resource.TestCheckResourceAttr(resourceName, "excluded_containers.1", "b"),
					resource.TestCheckResourceAttr(resourceName, "cpu.0.function", "QUANTILE"),
					resource.TestCheckResourceAttr(resourceName, "cpu.0.overhead", "0.05"),
					resource.TestCheckResourceAttr(resourceName, "cpu.0.apply_threshold_strategy.0.type", "PERCENTAGE"),
					resource.TestCheckResourceAttr(resourceName, "cpu.0.apply_threshold_strategy.0.percentage", "0.6"),
					resource.TestCheckResourceAttr(resourceName, "cpu.0.args.0", "0.86"),
					resource.TestCheckResourceAttr(resourceName, "cpu.0.look_back_period_seconds", "86401"),
					resource.TestCheckResourceAttr(resourceName, "cpu.0.constraints.0.min.0.constant", "0.1"),
					resource.TestCheckResourceAttr(resourceName, "cpu.0.constraints.0.max.0.constant", "1"),
					resource.TestCheckResourceAttr(resourceName, "cpu.0.min", "0"),
					resource.TestCheckResourceAttr(resourceName, "cpu.0.max", "0"),
					resource.TestCheckResourceAttr(resourceName, "cpu.0.limit.0.type", "MULTIPLIER"),
					resource.TestCheckResourceAttr(resourceName, "cpu.0.limit.0.multiplier", "1.2"),
					resource.TestCheckResourceAttr(resourceName, "memory.0.function", "MAX"),
					resource.TestCheckResourceAttr(resourceName, "memory.0.overhead", "0.25"),
					resource.TestCheckResourceAttr(resourceName, "memory.0.apply_threshold_strategy.0.type", "CUSTOM_ADAPTIVE"),
					resource.TestCheckResourceAttr(resourceName, "memory.0.apply_threshold_strategy.0.numerator", "0.4"),
					resource.TestCheckResourceAttr(resourceName, "memory.0.apply_threshold_strategy.0.denominator", "0.5"),
					resource.TestCheckResourceAttr(resourceName, "memory.0.apply_threshold_strategy.0.exponent", "0.6"),
					resource.TestCheckResourceAttr(resourceName, "memory.0.args.#", "0"),
					resource.TestCheckResourceAttr(resourceName, "memory.0.constraints.0.min.0.constant", "100"),
					resource.TestCheckResourceAttr(resourceName, "memory.0.min", "0"),
					resource.TestCheckResourceAttr(resourceName, "memory.0.max", "0"),
					resource.TestCheckResourceAttr(resourceName, "memory.0.limit.0.type", "MULTIPLIER"),
					resource.TestCheckResourceAttr(resourceName, "memory.0.limit.0.multiplier", "1.8"),
					resource.TestCheckResourceAttr(resourceName, "memory.0.management_option", "READ_ONLY"),
					resource.TestCheckResourceAttr(resourceName, "confidence.0.threshold", "0.4"),
					resource.TestCheckResourceAttr(resourceName, "assignment_rules.0.rules.0.namespace.0.names.0", "default"),
					resource.TestCheckResourceAttr(resourceName, "assignment_rules.0.rules.0.namespace.0.names.1", "kube-system"),
					resource.TestCheckResourceAttr(resourceName, "assignment_rules.0.rules.1.workload.0.gvk.0", "Deployment"),
					resource.TestCheckResourceAttr(resourceName, "assignment_rules.0.rules.1.workload.0.gvk.1", "StatefulSet"),
					resource.TestCheckResourceAttr(resourceName, "assignment_rules.0.rules.1.workload.0.labels_expressions.0.key", "region"),
					resource.TestCheckResourceAttr(resourceName, "assignment_rules.0.rules.1.workload.0.labels_expressions.0.operator", "NotIn"),
					resource.TestCheckResourceAttr(resourceName, "assignment_rules.0.rules.1.workload.0.labels_expressions.0.values.0", "eu-west-1"),
					resource.TestCheckResourceAttr(resourceName, "assignment_rules.0.rules.1.workload.0.labels_expressions.0.values.1", "eu-west-2"),
					resource.TestCheckResourceAttr(resourceName, "assignment_rules.0.rules.1.workload.0.labels_expressions.1.key", "helm.sh/chart"),
					resource.TestCheckResourceAttr(resourceName, "assignment_rules.0.rules.1.workload.0.labels_expressions.1.operator", "Exists"),
					resource.TestCheckResourceAttr(resourceName, "hpa_converters.0.type", FieldHpaConverterTypeAverageValueFromOriginalRequests),
					resource.TestCheckResourceAttr(resourceName, "scope.#", "1"),
					resource.TestCheckResourceAttr(resourceName, "scope.0.preset", "SCOPE_PRESET_INSTANCE_TYPE"),
				),
			},
			{
				ResourceName: resourceName,
				ImportStateIdFunc: func(s *terraform.State) (string, error) {
					clusterID := s.RootModule().Resources["castai_gke_cluster.test"].Primary.ID
					return fmt.Sprintf("%v/%v", clusterID, rName), nil
				},
				ImportState:       true,
				ImportStateVerify: true,
			},
			{
				Config: scalingPolicyConfigUpdated(clusterName, projectID, rName),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(resourceName, "name", rName+"-updated"),
					resource.TestCheckResourceAttr(resourceName, "apply_type", "IMMEDIATE"),
					resource.TestCheckResourceAttr(resourceName, "management_option", "MANAGED"),
					resource.TestCheckResourceAttr(resourceName, "excluded_containers.0", "a"),
					resource.TestCheckResourceAttr(resourceName, "excluded_containers.1", "b"),
					resource.TestCheckResourceAttr(resourceName, "cpu.0.function", "QUANTILE"),
					resource.TestCheckResourceAttr(resourceName, "cpu.0.overhead", "0.15"),
					resource.TestCheckResourceAttr(resourceName, "cpu.0.apply_threshold", "0.1"),
					resource.TestCheckResourceAttr(resourceName, "cpu.0.args.0", "0.9"),
					resource.TestCheckResourceAttr(resourceName, "cpu.0.look_back_period_seconds", "86402"),
					resource.TestCheckResourceAttr(resourceName, "cpu.0.constraints.0.min.0.constant", "0.1"),
					resource.TestCheckResourceAttr(resourceName, "cpu.0.min", "0"),
					resource.TestCheckResourceAttr(resourceName, "cpu.0.max", "0"),
					resource.TestCheckResourceAttr(resourceName, "cpu.0.limit.0.type", "NO_LIMIT"),
					resource.TestCheckResourceAttr(resourceName, "memory.0.function", "QUANTILE"),
					resource.TestCheckResourceAttr(resourceName, "memory.0.overhead", "0.35"),
					resource.TestCheckResourceAttr(resourceName, "memory.0.apply_threshold_strategy.0.type", "PERCENTAGE"),
					resource.TestCheckResourceAttr(resourceName, "memory.0.apply_threshold_strategy.0.percentage", "0.2"),
					resource.TestCheckResourceAttr(resourceName, "memory.0.args.0", "0.9"),
					resource.TestCheckResourceAttr(resourceName, "memory.0.constraints.0.min.0.constant", "100"),
					resource.TestCheckResourceAttr(resourceName, "memory.0.constraints.0.max.0.constant", "512"),
					resource.TestCheckResourceAttr(resourceName, "memory.0.min", "0"),
					resource.TestCheckResourceAttr(resourceName, "memory.0.max", "0"),
					resource.TestCheckResourceAttr(resourceName, "memory.0.limit.0.type", "NO_LIMIT"),
					resource.TestCheckResourceAttr(resourceName, "memory.0.management_option", "READ_ONLY"),
					resource.TestCheckResourceAttr(resourceName, "startup.0.period_seconds", "123"),
					resource.TestCheckResourceAttr(resourceName, "startup.0.two_phase_recommendations.0.enabled", "true"),
					resource.TestCheckResourceAttr(resourceName, "startup.0.two_phase_recommendations.0.requests_on_startup.0.cpu_cores", "0.5"),
					resource.TestCheckResourceAttr(resourceName, "startup.0.two_phase_recommendations.0.requests_on_startup.0.memory_gib", "0.5"),
					resource.TestCheckResourceAttr(resourceName, "downscaling.0.apply_type", "DEFERRED"),
					resource.TestCheckResourceAttr(resourceName, "memory_event.0.apply_type", "DEFERRED"),
					resource.TestCheckResourceAttr(resourceName, "confidence.0.threshold", "0.6"),
					resource.TestCheckResourceAttr(resourceName, "anti_affinity.0.consider_anti_affinity", "true"),
					resource.TestCheckResourceAttr(resourceName, "assignment_rules.0.rules.0.namespace.0.names.0", "team-a"),
					resource.TestCheckResourceAttr(resourceName, "assignment_rules.0.rules.1.workload.0.gvk.0", "DaemonSet"),
					resource.TestCheckResourceAttr(resourceName, "assignment_rules.0.rules.1.workload.0.labels_expressions.0.key", "helm.sh/chart"),
					resource.TestCheckResourceAttr(resourceName, "assignment_rules.0.rules.1.workload.0.labels_expressions.0.operator", "DoesNotExist"),
					resource.TestCheckResourceAttr(resourceName, "predictive_scaling.0.cpu.0.enabled", "true"),
					// Requires workload-autoscaler from v0.35.3
					resource.TestCheckResourceAttr(resourceName, "rollout_behavior.0.type", "NO_DISRUPTION"),
					resource.TestCheckResourceAttr(resourceName, "rollout_behavior.0.delay_seconds", "60"),
					resource.TestCheckResourceAttr(resourceName, "jvm.0.memory.0.optimization", "true"),
					resource.TestCheckResourceAttr(resourceName, "anomaly_detection.0.cpu_pressure.0.cpu_stall_threshold_percentage", "50"),
					resource.TestCheckResourceAttr(resourceName, "anomaly_detection.0.cpu_pressure.0.min_pressured_pod_percentage", "30"),
					resource.TestCheckResourceAttr(resourceName, "anomaly_detection.0.infinite_memory_scaling.0.enabled", "false"),
					resource.TestCheckResourceAttr(resourceName, "hpa_converters.0.type", FieldHpaConverterTypeAverageValueFromOriginalRequests),
					// scope was set in the previous step and is absent from this config: the update must clear it server-side.
					resource.TestCheckResourceAttr(resourceName, "scope.#", "0"),
				),
			},
			// Final step: verify legacy fields still work by creating a new policy
			{
				Config: scalingPolicyConfigLegacy(clusterName, projectID, rName),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("castai_workload_scaling_policy.legacy", "name", rName+"-legacy"),
					resource.TestCheckResourceAttr("castai_workload_scaling_policy.legacy", "cpu.0.min", "0.01"),
					resource.TestCheckResourceAttr("castai_workload_scaling_policy.legacy", "cpu.0.max", "1"),
					resource.TestCheckResourceAttr("castai_workload_scaling_policy.legacy", "cpu.0.constraints.#", "0"),
					resource.TestCheckResourceAttr("castai_workload_scaling_policy.legacy", "memory.0.min", "100"),
					resource.TestCheckResourceAttr("castai_workload_scaling_policy.legacy", "memory.0.max", "512"),
					resource.TestCheckResourceAttr("castai_workload_scaling_policy.legacy", "memory.0.constraints.#", "0"),
				),
			},
		},
		ExternalProviders: map[string]resource.ExternalProvider{
			"helm": {
				Source:            "hashicorp/helm",
				VersionConstraint: "~> 2.17.0",
			},
		},
	})
}

func clusterConnectConfig(clusterName, projectID, name string) string {
	return testAccGKEClusterConfig(name, clusterName, projectID)
}

// clusterComponentsConfig returns agent, cluster-controller, workload-autoscaler helm release
// installation configs. workload-autoscaler is installed since some features are checking WA version.
func clusterComponentsConfig(clusterName, projectID, name string) string {
	cfg := fmt.Sprintf(`
	resource "helm_release" "castai_agent" {
		name             = "castai-agent"
		repository       = "https://castai.github.io/helm-charts"
		chart            = "castai-agent"
		namespace        = "castai-agent"
		create_namespace = true
		cleanup_on_fail  = true
		wait             = true
		replace          = true

		set {
			name  = "provider"
			value = "gke"
		}

		set_sensitive {
			name  = "apiKey"
			value = castai_gke_cluster.test.cluster_token
		}

		set {
			name  = "apiURL"
			value = %[1]q
		}

		set {
			name  = "createNamespace"
			value = "false"
		}

		depends_on = [castai_gke_cluster.test]
	}

	resource "helm_release" "castai_cluster_controller" {
		depends_on       = [helm_release.castai_agent]
		name             = "castai-cluster-controller"
		repository       = "https://castai.github.io/helm-charts"
		chart            = "castai-cluster-controller"
		namespace        = "castai-agent"
		create_namespace = false
		cleanup_on_fail  = true
		wait             = true
		replace          = true

		set_sensitive {
			name  = "castai.apiKey"
			value = castai_gke_cluster.test.cluster_token
		}

		set {
			name  = "castai.apiURL"
			value = %[1]q
		}

		set {
			name  = "castai.clusterID"
			value = castai_gke_cluster.test.id
		}

		set {
			name  = "autoscaling.enabled"
			value = "false"
		}
	}

	resource "helm_release" "castai_workload_autoscaler" {
		depends_on       = [helm_release.castai_agent, helm_release.castai_cluster_controller]
		name             = "castai-workload-autoscaler"
		repository       = "https://castai.github.io/helm-charts"
		chart            = "castai-workload-autoscaler"
		namespace        = "castai-agent"
		create_namespace = false
		cleanup_on_fail  = true
		wait             = true
		replace          = true

		set_sensitive {
			name  = "castai.apiKey"
			value = castai_gke_cluster.test.cluster_token
		}

		set {
			name  = "castai.apiURL"
			value = %[1]q
		}

		set {
			name  = "castai.clusterID"
			value = castai_gke_cluster.test.id
		}
	}`, getAPIUrl())
	return ConfigCompose(clusterConnectConfig(clusterName, projectID, name), cfg)
}

func scalingPolicyConfig(clusterName, projectID, name string) string {
	cfg := fmt.Sprintf(`
	resource "castai_workload_scaling_policy" "test" {
  		depends_on          = [helm_release.castai_workload_autoscaler]

		name 				= %[1]q
		cluster_id			= castai_gke_cluster.test.id
		apply_type			= "IMMEDIATE"
		management_option	= "READ_ONLY"
		excluded_containers = ["a", "b"]
		hpa_converters {
			type = "AVERAGE_VALUE_FROM_ORIGINAL_REQUESTS"
		}
		scope {
			preset = "SCOPE_PRESET_INSTANCE_TYPE"
		}
		confidence {
			threshold = 0.4
		}
		assignment_rules {
			rules {
				namespace {
					names = ["default", "kube-system"]
				}
			}
			rules {
				workload {
					gvk = ["Deployment", "StatefulSet"]
					labels_expressions {
						key      = "region"
						operator = "NotIn"
						values = ["eu-west-1", "eu-west-2"]
					}
					labels_expressions {
						key      = "helm.sh/chart"
						operator = "Exists"
					}
				}
			}
		}
		cpu {
			function 		= "QUANTILE"
			overhead 		= 0.05
			args 			= ["0.86"]
			look_back_period_seconds = 86401
			constraints {
				min { constant = 0.1 }
				max { constant = 1 }
			}
			limit {
				type 		    = "MULTIPLIER"
				multiplier 	= 1.2
			}
			apply_threshold_strategy {
				type = "PERCENTAGE"
				percentage = 0.6
			}
		}
		memory {
			function 		= "MAX"
			overhead 		= 0.25
			apply_threshold_strategy {
				type = "CUSTOM_ADAPTIVE"
				numerator = 0.4
				denominator = 0.5
                exponent = 0.6
			}
			constraints {
				min { constant = 100 }
			}
			limit {
				type 		    = "MULTIPLIER"
				multiplier 	= 1.8
			}
            management_option	= "READ_ONLY"
		}
	}`, name)

	return ConfigCompose(clusterComponentsConfig(clusterName, projectID, name), cfg)
}

func scalingPolicyConfigUpdated(clusterName, projectID, name string) string {
	updatedName := name + "-updated"
	cfg := fmt.Sprintf(`
	resource "castai_workload_scaling_policy" "test" {
  		depends_on          = [helm_release.castai_workload_autoscaler]

		name 				= %[1]q
		cluster_id			= castai_gke_cluster.test.id
		apply_type			= "IMMEDIATE"
		management_option	= "MANAGED"
		excluded_containers = ["a", "b"]
		hpa_converters {
			type = "AVERAGE_VALUE_FROM_ORIGINAL_REQUESTS"
		}
		assignment_rules {
			rules {
				namespace {
					names = ["team-a"]
				}
			}
			rules {
				workload {
					gvk = ["DaemonSet"]
					labels_expressions {
						key      = "helm.sh/chart"
						operator = "DoesNotExist"
					}
				}
			}
		}
		predictive_scaling {
			cpu {
				enabled = true
			}
		}
		rollout_behavior {
			type          = "NO_DISRUPTION"
			delay_seconds = 60
		}
		cpu {
			function 		= "QUANTILE"
			overhead 		= 0.15
			apply_threshold = 0.1
			args 			= ["0.9"]
			look_back_period_seconds = 86402
			constraints {
				min { constant = 0.1 }
			}
			limit {
				type 		    = "NO_LIMIT"
			}
		}
		memory {
			function 		= "QUANTILE"
			overhead 		= 0.35
			apply_threshold_strategy {
				type = "PERCENTAGE"
				percentage = 0.2
			}
			args 			= ["0.9"]
			constraints {
				min { constant = 100 }
				max { constant = 512 }
			}
			limit {
				type 		    = "NO_LIMIT"
			}
            management_option = "READ_ONLY"
		}
		startup {
			period_seconds = 123
			two_phase_recommendations {
				enabled = true
				requests_on_startup {
					cpu_cores  = 0.5
					memory_gib = 0.5
				}
			}
		}
	    downscaling {
		    apply_type = "DEFERRED"
	    }
		memory_event {
			apply_type = "DEFERRED"
		}
		anti_affinity {
			consider_anti_affinity = true
		}
		confidence {
			threshold = 0.6
		}
		anomaly_detection {
			cpu_pressure {
				cpu_stall_threshold_percentage = 50
				min_pressured_pod_percentage   = 30
			}
			infinite_memory_scaling {
				enabled = false
			}
		}
		jvm {
			memory {
				optimization = true
			}
		}
	}`, updatedName)

	return ConfigCompose(clusterComponentsConfig(clusterName, projectID, name), cfg)
}

// scalingPolicyConfigLegacy creates a scaling policy using deprecated legacy min/max fields.
// This verifies backward compatibility while constraints are the preferred approach.
// Let min CPU value will be filled in with the default
func scalingPolicyConfigLegacy(clusterName, projectID, name string) string {
	legacyName := name + "-legacy"
	cfg := fmt.Sprintf(`
	resource "castai_workload_scaling_policy" "legacy" {
		depends_on          = [helm_release.castai_workload_autoscaler]

		name 				= %[1]q
		cluster_id			= castai_gke_cluster.test.id
		apply_type			= "IMMEDIATE"
		management_option	= "MANAGED"
		cpu {
			function 		= "QUANTILE"
			overhead 		= 0.15
			args 			= ["0.9"]
			look_back_period_seconds = 86402
			max             = 1
		}
		memory {
			function 		= "QUANTILE"
			overhead 		= 0.35
			args 			= ["0.9"]
			min             = 100
			max             = 512
		}
	}`, legacyName)

	return ConfigCompose(clusterComponentsConfig(clusterName, projectID, name), cfg)
}

func testAccCheckScalingPolicyDestroy(s *terraform.State) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	client := testAccProvider.Meta().(*ProviderConfig).api
	for _, rs := range s.RootModule().Resources {
		if rs.Type != "castai_workload_scaling_policy" {
			continue
		}

		id := rs.Primary.ID
		clusterID := rs.Primary.Attributes["cluster_id"]
		resp, err := client.WorkloadOptimizationAPIGetWorkloadScalingPolicyWithResponse(ctx, clusterID, id)
		if err != nil {
			return err
		}
		if resp.StatusCode() == http.StatusNotFound {
			return nil
		}

		return fmt.Errorf("scaling policy %s still exists", rs.Primary.ID)
	}

	return nil
}

func getAPIUrl() string {
	apiUrl := os.Getenv("CASTAI_API_URL")
	if apiUrl == "" {
		return "https://api.dev-master.cast.ai"
	}
	return apiUrl
}

// cleanupLeftoverHelmReleases uninstalls any leftover CAST AI Helm releases from
// previous (possibly failed) test runs. The acceptance tests share a single GKE
// cluster and install Helm releases with hardcoded names (castai-agent,
// castai-cluster-controller, castai-workload-autoscaler). When a previous run
// fails or is cancelled mid-install, the releases can be left in a pending or
// failed state, causing "cannot re-use a name that is still in use" errors on
// the next run. The replace = true flag in the helm_release resource only works
// when the existing release is in a deployed state, so we explicitly uninstall
// stale releases here before the test begins.
func cleanupLeftoverHelmReleases(t *testing.T) {
	t.Helper()

	releases := []string{"castai-agent", "castai-cluster-controller", "castai-workload-autoscaler"}

	for _, release := range releases {
		// Uninstall the release if it exists in any state. We use --ignore-not-found so
		// the command succeeds even when the release doesn't exist yet (clean run).
		cmd := exec.Command("helm", "uninstall", release, "--namespace", "castai-agent", "--ignore-not-found", "--wait", "--timeout", "2m")
		output, err := cmd.CombinedOutput()
		if err != nil {
			t.Logf("helm uninstall %s: %s", release, string(output))
		}
	}
}

func Test_validateResourcePolicy(t *testing.T) {
	tests := map[string]struct {
		args   map[string]interface{}
		errMsg string
	}{
		"should not return error when QUANTILE has args provided": {
			args: map[string]interface{}{
				"function": "QUANTILE",
				"args":     []interface{}{"0.5"},
			},
		},
		"should return error when QUANTILE has not args provided": {
			args: map[string]interface{}{
				"function": "QUANTILE",
			},
			errMsg: `field "cpu": QUANTILE function requires args to be provided`,
		},
		"should return error when MAX has args provided": {
			args: map[string]interface{}{
				"function": "MAX",
				"args":     []interface{}{"0.5"},
			},
			errMsg: `field "cpu": MAX function doesn't accept any args`,
		},
		"should return error when no value is specified for the multiplier strategy": {
			args: map[string]interface{}{
				"limit": []interface{}{map[string]interface{}{
					"type": "MULTIPLIER",
				}},
			},
			errMsg: `field "cpu": field "limit": field "multiplier": value must be set`,
		},
		"should return error when a value is specified for the no limit strategy": {
			args: map[string]interface{}{
				"limit": []interface{}{map[string]interface{}{
					"type":       "NO_LIMIT",
					"multiplier": 4.2,
				}},
			},
			errMsg: `field "cpu": field "limit": "NO_LIMIT" limit type doesn't accept multiplier value`,
		},
		"should return error when a percentage is not specified for the apply threshold strategy": {
			args: map[string]interface{}{
				"apply_threshold_strategy": []interface{}{map[string]interface{}{
					"type": "PERCENTAGE",
				}},
			},
			errMsg: `field "cpu": field "apply_threshold_strategy": field "percentage": value must be set`,
		},
		"should return error when unknown type is specified": {
			args: map[string]interface{}{
				"apply_threshold_strategy": []interface{}{map[string]interface{}{
					"type": "xyz",
				}}},
			errMsg: `field "cpu": field "apply_threshold_strategy": field "type": unknown apply threshold strategy type: "xyz"`,
		},
		"should not return error when strategy is valid": {
			args: map[string]interface{}{
				"apply_threshold_strategy": []interface{}{map[string]interface{}{
					"type":       "PERCENTAGE",
					"percentage": 0.5,
				}},
			},
		},
		"should return error when custom adaptive strategy is missing numerator": {
			args: map[string]interface{}{
				"apply_threshold_strategy": []interface{}{map[string]interface{}{
					"type":        "CUSTOM_ADAPTIVE",
					"denominator": "0.3",
					"exponent":    0.5,
				}},
			},
			errMsg: `field "cpu": field "apply_threshold_strategy": field "numerator": value must be set`,
		},
		"should return error when custom adaptive strategy denominator is zero value": {
			args: map[string]interface{}{
				"apply_threshold_strategy": []interface{}{map[string]interface{}{
					"type":        "CUSTOM_ADAPTIVE",
					"numerator":   0.3,
					"denominator": "",
					"exponent":    0.5,
				}},
			},
			errMsg: `field "cpu": field "apply_threshold_strategy": field "denominator": value must be set`,
		},
		"should return error when custom adaptive strategy exponent is missing": {
			args: map[string]interface{}{
				"apply_threshold_strategy": []interface{}{map[string]interface{}{
					"type":        "CUSTOM_ADAPTIVE",
					"numerator":   0.3,
					"denominator": "0.5",
				}},
			},
			errMsg: `field "cpu": field "apply_threshold_strategy": field "exponent": value must be set`,
		},
		"should not return error when limit strategy has only_if_original_exist set to true": {
			args: map[string]interface{}{
				"limit": []interface{}{map[string]interface{}{
					"type":                   "MULTIPLIER",
					"multiplier":             2.0,
					"only_if_original_exist": true,
				}},
			},
		},
		"should not return error when limit strategy has only_if_original_exist set to false": {
			args: map[string]interface{}{
				"limit": []interface{}{map[string]interface{}{
					"type":                   "MULTIPLIER",
					"multiplier":             2.0,
					"only_if_original_exist": false,
				}},
			},
		},
		"should not return error when limit strategy has only_if_original_lower set to true": {
			args: map[string]interface{}{
				"limit": []interface{}{map[string]interface{}{
					"type":                   "MULTIPLIER",
					"multiplier":             1.5,
					"only_if_original_lower": true,
				}},
			},
		},
		"should not return error when limit strategy has only_if_original_lower set to false": {
			args: map[string]interface{}{
				"limit": []interface{}{map[string]interface{}{
					"type":                   "MULTIPLIER",
					"multiplier":             1.5,
					"only_if_original_lower": false,
				}},
			},
		},
		"should not return error when limit strategy has both only_if_original_exist and only_if_original_lower": {
			args: map[string]interface{}{
				"limit": []interface{}{map[string]interface{}{
					"type":                   "MULTIPLIER",
					"multiplier":             3.0,
					"only_if_original_exist": true,
					"only_if_original_lower": true,
				}},
			},
		},
		"should not return error when limit strategy NO_LIMIT has only_if_original_exist": {
			args: map[string]interface{}{
				"limit": []interface{}{map[string]interface{}{
					"type":                   "NO_LIMIT",
					"only_if_original_exist": true,
				}},
			},
		},
		"should not return error when limit strategy KEEP_LIMITS has only_if_original_lower": {
			args: map[string]interface{}{
				"limit": []interface{}{map[string]interface{}{
					"type":                   "KEEP_LIMITS",
					"only_if_original_lower": true,
				}},
			},
		},
		"should not return error when limit strategy MAINTAIN_RATIO is used": {
			args: map[string]interface{}{
				"limit": []interface{}{map[string]interface{}{
					"type": "MAINTAIN_RATIO",
				}},
			},
		},
		"should not return error when MAINTAIN_RATIO has only_if_original_exist": {
			args: map[string]interface{}{
				"limit": []interface{}{map[string]interface{}{
					"type":                   "MAINTAIN_RATIO",
					"only_if_original_exist": true,
				}},
			},
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			_, err := toWorkloadScalingPolicies("cpu", tt.args)
			if tt.errMsg == "" {
				require.NoError(t, err)
			} else {
				require.EqualError(t, err, tt.errMsg)
			}
		})
	}
}

func Test_toWorkloadScalingPolicies_limit(t *testing.T) {
	tests := map[string]struct {
		args map[string]any
		exp  sdk.WorkloadoptimizationV1ResourceLimitStrategy
	}{
		"maintain ratio": {
			args: map[string]any{
				"type": "MAINTAIN_RATIO",
			},
			exp: sdk.WorkloadoptimizationV1ResourceLimitStrategy{
				Type: sdk.WorkloadoptimizationV1ResourceLimitStrategyTypeMAINTAINRATIO,
			},
		},
		"no limit": {
			args: map[string]any{
				"type": "NO_LIMIT",
			},
			exp: sdk.WorkloadoptimizationV1ResourceLimitStrategy{
				Type: sdk.WorkloadoptimizationV1ResourceLimitStrategyTypeNOLIMIT,
			},
		},
		"keep limits": {
			args: map[string]any{
				"type": "KEEP_LIMITS",
			},
			exp: sdk.WorkloadoptimizationV1ResourceLimitStrategy{
				Type: sdk.WorkloadoptimizationV1ResourceLimitStrategyTypeKEEPLIMITS,
			},
		},
		"multiplier": {
			args: map[string]any{
				"type":       "MULTIPLIER",
				"multiplier": 2.5,
			},
			exp: sdk.WorkloadoptimizationV1ResourceLimitStrategy{
				Type:       sdk.WorkloadoptimizationV1ResourceLimitStrategyTypeMULTIPLIER,
				Multiplier: lo.ToPtr(2.5),
			},
		},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			args := map[string]any{
				"limit": []any{tc.args},
			}
			got, err := toWorkloadScalingPolicies("cpu", args)
			require.NoError(t, err)
			require.NotNil(t, got.Limit)
			require.Equal(t, tc.exp, *got.Limit)
		})
	}
}

func Test_toWorkloadScalingPolicies(t *testing.T) {
	tests := map[string]struct {
		args   map[string]any
		exp    sdk.WorkloadoptimizationV1ResourcePolicies
		expErr string
	}{
		"should parse constraints with constant min when only min is set": {
			args: map[string]any{
				"function": "MAX",
				"constraints": []any{
					map[string]any{
						"min": []any{
							map[string]any{
								"constant": 0.5,
							},
						},
					},
				},
			},
			exp: sdk.WorkloadoptimizationV1ResourcePolicies{
				Function: sdk.WorkloadoptimizationV1ResourcePoliciesFunctionMAX,
				Constraints: &sdk.WorkloadoptimizationV1ConstraintsV2{
					Min: &sdk.WorkloadoptimizationV1ConstraintsV2Strategy{
						Constant: &sdk.WorkloadoptimizationV1ConstraintsV2Constant{Value: 0.5},
					},
				},
			},
		},
		"should parse constraints with percentage max when only max is set": {
			args: map[string]any{
				"function": "MAX",
				"constraints": []any{
					map[string]any{
						"max": []any{
							map[string]any{
								"percentage_of_original": 1.5,
							},
						},
					},
				},
			},
			exp: sdk.WorkloadoptimizationV1ResourcePolicies{
				Function: sdk.WorkloadoptimizationV1ResourcePoliciesFunctionMAX,
				Constraints: &sdk.WorkloadoptimizationV1ConstraintsV2{
					Max: &sdk.WorkloadoptimizationV1ConstraintsV2Strategy{
						PercentageOfOriginal: &sdk.WorkloadoptimizationV1ConstraintsV2PercentageOfOriginal{Value: 1.5},
					},
				},
			},
		},
		"should parse constraints with both constant min and percentage max when both are set": {
			args: map[string]any{
				"function": "MAX",
				"constraints": []any{
					map[string]any{
						"min": []any{
							map[string]any{
								"constant": 0.25,
							},
						},
						"max": []any{
							map[string]any{
								"percentage_of_original": 2.0,
							},
						},
					},
				},
			},
			exp: sdk.WorkloadoptimizationV1ResourcePolicies{
				Function: sdk.WorkloadoptimizationV1ResourcePoliciesFunctionMAX,
				Constraints: &sdk.WorkloadoptimizationV1ConstraintsV2{
					Min: &sdk.WorkloadoptimizationV1ConstraintsV2Strategy{
						Constant: &sdk.WorkloadoptimizationV1ConstraintsV2Constant{Value: 0.25},
					},
					Max: &sdk.WorkloadoptimizationV1ConstraintsV2Strategy{
						PercentageOfOriginal: &sdk.WorkloadoptimizationV1ConstraintsV2PercentageOfOriginal{Value: 2.0},
					},
				},
			},
		},
		"should parse constraints with constant max when only max is set": {
			args: map[string]any{
				"function": "MAX",
				"constraints": []any{
					map[string]any{
						"max": []any{
							map[string]any{
								"constant": 4.0,
							},
						},
					},
				},
			},
			exp: sdk.WorkloadoptimizationV1ResourcePolicies{
				Function: sdk.WorkloadoptimizationV1ResourcePoliciesFunctionMAX,
				Constraints: &sdk.WorkloadoptimizationV1ConstraintsV2{
					Max: &sdk.WorkloadoptimizationV1ConstraintsV2Strategy{
						Constant: &sdk.WorkloadoptimizationV1ConstraintsV2Constant{Value: 4.0},
					},
				},
				Min: nil,
			},
		},
		"should return nil constraints when constraints block is empty": {
			args: map[string]any{
				"function": "MAX",
				"constraints": []any{
					map[string]any{},
				},
			},
			// Empty constraints block returns nil since toWorkloadConstraints returns nil for empty map
			exp: sdk.WorkloadoptimizationV1ResourcePolicies{
				Function:    sdk.WorkloadoptimizationV1ResourcePoliciesFunctionMAX,
				Constraints: nil,
			},
		},
		"should return error when both constant and percentage_of_original are set": {
			args: map[string]any{
				"function": "MAX",
				"constraints": []any{
					map[string]any{
						"min": []any{
							map[string]any{
								"constant":               0.5,
								"percentage_of_original": 1.2,
							},
						},
					},
				},
			},
			expErr: `field "cpu": field constraints: min: only one of constant or percentage_of_original may be set`,
		},
		"when constraints is set legacy max should be ignored": {
			args: map[string]any{
				"function": "MAX",
				"max":      10.0, // should be ignored
				"constraints": []any{
					map[string]any{
						"max": []any{
							map[string]any{
								"constant": 4.0,
							},
						},
					},
				},
			},
			exp: sdk.WorkloadoptimizationV1ResourcePolicies{
				Function: sdk.WorkloadoptimizationV1ResourcePoliciesFunctionMAX,
				Constraints: &sdk.WorkloadoptimizationV1ConstraintsV2{
					Max: &sdk.WorkloadoptimizationV1ConstraintsV2Strategy{
						Constant: &sdk.WorkloadoptimizationV1ConstraintsV2Constant{Value: 4.0},
					},
				},
				// Max should be nil because constraints takes precedence
				Max: nil,
			},
		},
		"should use legacy min/max when constraints is not set": {
			args: map[string]any{
				"function": "MAX",
				"min":      0.5,
				"max":      8.0,
			},
			exp: sdk.WorkloadoptimizationV1ResourcePolicies{
				Function: sdk.WorkloadoptimizationV1ResourcePoliciesFunctionMAX,
				Min:      lo.ToPtr(0.5),
				Max:      lo.ToPtr(8.0),
			},
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			r := require.New(t)
			got, err := toWorkloadScalingPolicies("cpu", tt.args)
			if tt.expErr != "" {
				r.EqualError(err, tt.expErr)
				return
			}
			r.NoError(err)
			r.Equal(tt.exp.Function, got.Function)
			r.Equal(tt.exp.Constraints, got.Constraints)
			r.Equal(tt.exp.Min, got.Min)
			r.Equal(tt.exp.Max, got.Max)
		})
	}
}

func Test_toWorkloadConstraints_validation(t *testing.T) {
	tests := map[string]struct {
		resource string
		args     map[string]any
		expErr   string
	}{
		"should return error when cpu min.constant is below 0.01": {
			resource: "cpu",
			args: map[string]any{
				"function": "MAX",
				"constraints": []any{
					map[string]any{
						"min": []any{
							map[string]any{
								"constant": 0.005,
							},
						},
					},
				},
			},
			expErr: `field "cpu": constraints.min.constant value 0.005 is below the recommended minimum 0.01`,
		},
		"should succeed when cpu min.constant equals 0.01": {
			resource: "cpu",
			args: map[string]any{
				"function": "MAX",
				"constraints": []any{
					map[string]any{
						"min": []any{
							map[string]any{
								"constant": 0.01,
							},
						},
					},
				},
			},
		},
		"should return error when memory min.constant is below 10": {
			resource: "memory",
			args: map[string]any{
				"function": "MAX",
				"constraints": []any{
					map[string]any{
						"min": []any{
							map[string]any{
								"constant": 5.0,
							},
						},
					},
				},
			},
			expErr: `field "memory": constraints.min.constant value 5 is below the recommended minimum 10`,
		},
		"should succeed when memory min.constant equals 10": {
			resource: "memory",
			args: map[string]any{
				"function": "MAX",
				"constraints": []any{
					map[string]any{
						"min": []any{
							map[string]any{
								"constant": 10.0,
							},
						},
					},
				},
			},
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			r := require.New(t)
			_, err := toWorkloadScalingPolicies(tt.resource, tt.args)
			if tt.expErr != "" {
				r.EqualError(err, tt.expErr)
				return
			}
			r.NoError(err)
		})
	}
}

func Test_toConstraintStrategy_acceptsZero(t *testing.T) {
	tests := map[string]struct {
		args   map[string]any
		exp    *sdk.WorkloadoptimizationV1ConstraintsV2Strategy
		expErr string
	}{
		"should reject constant = 0 (zero is treated as absent)": {
			args: map[string]any{
				"constant": 0.0,
			},
			expErr: "either constant or percentage_of_original must be set",
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			r := require.New(t)
			got, err := toConstraintStrategy(tt.args)
			if tt.expErr != "" {
				r.EqualError(err, tt.expErr)
				return
			}
			r.NoError(err)
			r.Equal(tt.exp, got)
		})
	}
}

func Test_toPredictiveScaling(t *testing.T) {
	tests := map[string]struct {
		args map[string]any
		exp  *sdk.WorkloadoptimizationV1PredictiveScalingSettings
	}{
		"should return predictive scaling settings": {
			args: map[string]any{
				FieldCPU: []any{
					map[string]any{
						FieldEnabled: true,
					},
				},
			},
			exp: &sdk.WorkloadoptimizationV1PredictiveScalingSettings{
				Cpu: &sdk.WorkloadoptimizationV1PredictiveScaling{
					Enabled: true,
				},
			},
		},
		"should return nil on empty map": {
			args: map[string]any{},
			exp:  nil,
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			r := require.New(t)
			got := toPredictiveScaling(tt.args)
			r.Equal(tt.exp, got)
		})
	}
}

func Test_toScope(t *testing.T) {
	testCases := map[string]struct {
		args map[string]any
		exp  *sdk.WorkloadoptimizationV1ScopeSettings
	}{
		"should return scope settings for instance type preset": {
			args: map[string]any{
				FieldScopePreset: string(sdk.WorkloadoptimizationV1ScopePresetSCOPEPRESETINSTANCETYPE),
			},
			exp: &sdk.WorkloadoptimizationV1ScopeSettings{
				Preset: lo.ToPtr(sdk.WorkloadoptimizationV1ScopePresetSCOPEPRESETINSTANCETYPE),
			},
		},
		"should return nil on empty map": {
			args: map[string]any{},
			exp:  nil,
		},
		"should return nil when preset is missing": {
			args: map[string]any{
				"unknown": "value",
			},
			exp: nil,
		},
		"should return nil when preset is empty": {
			args: map[string]any{
				FieldScopePreset: "",
			},
			exp: nil,
		},
	}
	for name, tc := range testCases {
		t.Run(name, func(t *testing.T) {
			r := require.New(t)
			got := toScope(tc.args)
			r.Equal(tc.exp, got)
		})
	}
}

func Test_toScopeMap(t *testing.T) {
	testCases := map[string]struct {
		args *sdk.WorkloadoptimizationV1ScopeSettings
		exp  []map[string]any
	}{
		"should return scope map for instance type preset": {
			args: &sdk.WorkloadoptimizationV1ScopeSettings{
				Preset: lo.ToPtr(sdk.WorkloadoptimizationV1ScopePresetSCOPEPRESETINSTANCETYPE),
			},
			exp: []map[string]any{
				{
					FieldScopePreset: string(sdk.WorkloadoptimizationV1ScopePresetSCOPEPRESETINSTANCETYPE),
				},
			},
		},
		"should return nil for nil input": {
			args: nil,
			exp:  nil,
		},
		"should return nil for empty settings": {
			args: &sdk.WorkloadoptimizationV1ScopeSettings{},
			exp:  nil,
		},
	}
	for name, tc := range testCases {
		t.Run(name, func(t *testing.T) {
			r := require.New(t)
			got := toScopeMap(tc.args)
			r.Equal(tc.exp, got)
		})
	}
}

func Test_toRolloutBehavior(t *testing.T) {
	tests := map[string]struct {
		args map[string]any
		exp  *sdk.WorkloadoptimizationV1RolloutBehaviorSettings
	}{
		"should return rollout behavior settings": {
			args: map[string]any{
				FieldRolloutBehaviorType: FieldRolloutBehaviorNoDisruptionType,
			},
			exp: &sdk.WorkloadoptimizationV1RolloutBehaviorSettings{
				Type: lo.ToPtr(sdk.WorkloadoptimizationV1RolloutBehaviorTypeNODISRUPTION),
			},
		},
		"should return rollout behavior settings with UNSPECIFIED type": {
			args: map[string]any{
				FieldRolloutBehaviorType: FieldRolloutBehaviorUnspecifiedType,
			},
			exp: &sdk.WorkloadoptimizationV1RolloutBehaviorSettings{
				Type: lo.ToPtr(sdk.WorkloadoptimizationV1RolloutBehaviorTypeUNSPECIFIED),
			},
		},
		"should return rollout behavior settings with prefer_one_by_one": {
			args: map[string]any{
				FieldRolloutBehaviorType:               FieldRolloutBehaviorNoDisruptionType,
				FieldRolloutBehaviorPreferOneByOneType: true,
			},
			exp: &sdk.WorkloadoptimizationV1RolloutBehaviorSettings{
				Type:           lo.ToPtr(sdk.WorkloadoptimizationV1RolloutBehaviorTypeNODISRUPTION),
				PreferOneByOne: lo.ToPtr(true),
			},
		},
		"should return rollout behavior settings with prefer_one_by_one false": {
			args: map[string]any{
				FieldRolloutBehaviorType:               FieldRolloutBehaviorNoDisruptionType,
				FieldRolloutBehaviorPreferOneByOneType: false,
			},
			exp: &sdk.WorkloadoptimizationV1RolloutBehaviorSettings{
				Type:           lo.ToPtr(sdk.WorkloadoptimizationV1RolloutBehaviorTypeNODISRUPTION),
				PreferOneByOne: lo.ToPtr(false),
			},
		},
		"should return rollout behavior settings with only prefer_one_by_one": {
			args: map[string]any{
				FieldRolloutBehaviorPreferOneByOneType: true,
			},
			exp: &sdk.WorkloadoptimizationV1RolloutBehaviorSettings{
				PreferOneByOne: lo.ToPtr(true),
			},
		},
		"should return nil when only prefer_one_by_one is false": {
			args: map[string]any{
				FieldRolloutBehaviorPreferOneByOneType: false,
			},
			exp: &sdk.WorkloadoptimizationV1RolloutBehaviorSettings{
				PreferOneByOne: lo.ToPtr(false),
			},
		},
		"should return rollout behavior settings with delay_seconds": {
			args: map[string]any{
				FieldRolloutBehaviorType:         FieldRolloutBehaviorNoDisruptionType,
				FieldRolloutBehaviorDelaySeconds: 60,
			},
			exp: &sdk.WorkloadoptimizationV1RolloutBehaviorSettings{
				Type:         lo.ToPtr(sdk.WorkloadoptimizationV1RolloutBehaviorTypeNODISRUPTION),
				DelaySeconds: lo.ToPtr(int32(60)),
			},
		},
		"should return rollout behavior settings with only delay_seconds": {
			args: map[string]any{
				FieldRolloutBehaviorDelaySeconds: 60,
			},
			exp: &sdk.WorkloadoptimizationV1RolloutBehaviorSettings{
				DelaySeconds: lo.ToPtr(int32(60)),
			},
		},
		"should return nil on empty map": {
			args: map[string]any{},
			exp:  nil,
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			r := require.New(t)
			got := toRolloutBehavior(tt.args)
			r.Equal(tt.exp, got)
		})
	}
}

func Test_toRolloutBehaviorMap(t *testing.T) {
	tests := map[string]struct {
		args *sdk.WorkloadoptimizationV1RolloutBehaviorSettings
		exp  []map[string]any
	}{
		"should return rollout behavior map": {
			args: &sdk.WorkloadoptimizationV1RolloutBehaviorSettings{
				Type: lo.ToPtr(sdk.WorkloadoptimizationV1RolloutBehaviorTypeNODISRUPTION),
			},
			exp: []map[string]any{
				{
					FieldRolloutBehaviorType: string(sdk.WorkloadoptimizationV1RolloutBehaviorTypeNODISRUPTION),
				},
			},
		},
		"should return rollout behavior map with prefer_one_by_one": {
			args: &sdk.WorkloadoptimizationV1RolloutBehaviorSettings{
				Type:           lo.ToPtr(sdk.WorkloadoptimizationV1RolloutBehaviorTypeNODISRUPTION),
				PreferOneByOne: lo.ToPtr(true),
			},
			exp: []map[string]any{
				{
					FieldRolloutBehaviorType:               string(sdk.WorkloadoptimizationV1RolloutBehaviorTypeNODISRUPTION),
					FieldRolloutBehaviorPreferOneByOneType: true,
				},
			},
		},
		"should return rollout behavior map with prefer_one_by_one false": {
			args: &sdk.WorkloadoptimizationV1RolloutBehaviorSettings{
				Type:           lo.ToPtr(sdk.WorkloadoptimizationV1RolloutBehaviorTypeNODISRUPTION),
				PreferOneByOne: lo.ToPtr(false),
			},
			exp: []map[string]any{
				{
					FieldRolloutBehaviorType:               string(sdk.WorkloadoptimizationV1RolloutBehaviorTypeNODISRUPTION),
					FieldRolloutBehaviorPreferOneByOneType: false,
				},
			},
		},
		"should return rollout behavior map with only prefer_one_by_one": {
			args: &sdk.WorkloadoptimizationV1RolloutBehaviorSettings{
				PreferOneByOne: lo.ToPtr(true),
			},
			exp: []map[string]any{
				{
					FieldRolloutBehaviorPreferOneByOneType: true,
				},
			},
		},
		"should return rollout behavior map with only prefer_one_by_one false": {
			args: &sdk.WorkloadoptimizationV1RolloutBehaviorSettings{
				PreferOneByOne: lo.ToPtr(false),
			},
			exp: []map[string]any{
				{
					FieldRolloutBehaviorPreferOneByOneType: false,
				},
			},
		},
		"should return rollout behavior map with delay_seconds": {
			args: &sdk.WorkloadoptimizationV1RolloutBehaviorSettings{
				Type:         lo.ToPtr(sdk.WorkloadoptimizationV1RolloutBehaviorTypeNODISRUPTION),
				DelaySeconds: lo.ToPtr(int32(60)),
			},
			exp: []map[string]any{
				{
					FieldRolloutBehaviorType:         string(sdk.WorkloadoptimizationV1RolloutBehaviorTypeNODISRUPTION),
					FieldRolloutBehaviorDelaySeconds: 60,
				},
			},
		},
		"should return rollout behavior map with only delay_seconds set": {
			args: &sdk.WorkloadoptimizationV1RolloutBehaviorSettings{
				DelaySeconds: lo.ToPtr(int32(30)),
			},
			exp: []map[string]any{
				{
					FieldRolloutBehaviorDelaySeconds: 30,
				},
			},
		},
		"should return nil for nil input": {
			args: nil,
			exp:  nil,
		},
		"should return nil for empty settings": {
			args: &sdk.WorkloadoptimizationV1RolloutBehaviorSettings{},
			exp:  nil,
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			r := require.New(t)
			got := toRolloutBehaviorMap(tt.args)
			r.Equal(tt.exp, got)
		})
	}
}

func Test_toStartup(t *testing.T) {
	tests := map[string]struct {
		args map[string]any
		exp  *sdk.WorkloadoptimizationV1StartupSettings
	}{
		"should return startup settings when only period_seconds is set": {
			args: map[string]any{
				"period_seconds": 300,
			},
			exp: &sdk.WorkloadoptimizationV1StartupSettings{
				PeriodSeconds: lo.ToPtr(int32(300)),
			},
		},
		"should return startup settings when two_phase_recommendations is enabled": {
			args: map[string]any{
				FieldStartupTwoPhaseRecommendations: []any{
					map[string]any{
						FieldStartupTwoPhaseRecommendationsEnabled: true,
					},
				},
			},
			exp: &sdk.WorkloadoptimizationV1StartupSettings{
				TwoPhaseRecommendations: &sdk.WorkloadoptimizationV1TwoPhaseRecommendations{
					Enabled: true,
				},
			},
		},
		"should return startup settings when two_phase_recommendations is disabled": {
			args: map[string]any{
				FieldStartupTwoPhaseRecommendations: []any{
					map[string]any{
						FieldStartupTwoPhaseRecommendationsEnabled: false,
					},
				},
			},
			exp: &sdk.WorkloadoptimizationV1StartupSettings{
				TwoPhaseRecommendations: &sdk.WorkloadoptimizationV1TwoPhaseRecommendations{
					Enabled: false,
				},
			},
		},
		"should return startup settings when two_phase_recommendations has requests_on_startup": {
			args: map[string]any{
				FieldStartupTwoPhaseRecommendations: []any{
					map[string]any{
						FieldStartupTwoPhaseRecommendationsEnabled: true,
						FieldStartupTwoPhaseRecommendationsRequestsOnStartup: []any{
							map[string]any{
								FieldStartupTwoPhaseRecommendationsCpuCores:  0.5,
								FieldStartupTwoPhaseRecommendationsMemoryGib: 1.5,
							},
						},
					},
				},
			},
			exp: &sdk.WorkloadoptimizationV1StartupSettings{
				TwoPhaseRecommendations: &sdk.WorkloadoptimizationV1TwoPhaseRecommendations{
					Enabled: true,
					RequestsOnStartup: &sdk.WorkloadoptimizationV1ResourceQuantity{
						CpuCores:  lo.ToPtr(0.5),
						MemoryGib: lo.ToPtr(1.5),
					},
				},
			},
		},
		"should return startup settings when period_seconds and two_phase_recommendations are set": {
			args: map[string]any{
				"period_seconds": 600,
				FieldStartupTwoPhaseRecommendations: []any{
					map[string]any{
						FieldStartupTwoPhaseRecommendationsEnabled: true,
						FieldStartupTwoPhaseRecommendationsRequestsOnStartup: []any{
							map[string]any{
								FieldStartupTwoPhaseRecommendationsCpuCores:  2.0,
								FieldStartupTwoPhaseRecommendationsMemoryGib: 4.0,
							},
						},
					},
				},
			},
			exp: &sdk.WorkloadoptimizationV1StartupSettings{
				PeriodSeconds: lo.ToPtr(int32(600)),
				TwoPhaseRecommendations: &sdk.WorkloadoptimizationV1TwoPhaseRecommendations{
					Enabled: true,
					RequestsOnStartup: &sdk.WorkloadoptimizationV1ResourceQuantity{
						CpuCores:  lo.ToPtr(2.0),
						MemoryGib: lo.ToPtr(4.0),
					},
				},
			},
		},
		"should return nil when map is empty": {
			args: map[string]any{},
			exp:  nil,
		},
		"should return nil when map is nil": {
			args: nil,
			exp:  nil,
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			r := require.New(t)
			got := toStartup(tt.args)
			r.Equal(tt.exp, got)
		})
	}
}

func Test_toStartupMap(t *testing.T) {
	tests := map[string]struct {
		args *sdk.WorkloadoptimizationV1StartupSettings
		exp  []map[string]any
	}{
		"should return startup map when period_seconds is set": {
			args: &sdk.WorkloadoptimizationV1StartupSettings{
				PeriodSeconds: lo.ToPtr(int32(300)),
			},
			exp: []map[string]any{
				{
					"period_seconds": 300,
				},
			},
		},
		"should return startup map when two_phase_recommendations is enabled": {
			args: &sdk.WorkloadoptimizationV1StartupSettings{
				TwoPhaseRecommendations: &sdk.WorkloadoptimizationV1TwoPhaseRecommendations{
					Enabled: true,
				},
			},
			exp: []map[string]any{
				{
					FieldStartupTwoPhaseRecommendations: []map[string]any{
						{
							FieldStartupTwoPhaseRecommendationsEnabled: true,
						},
					},
				},
			},
		},
		"should return startup map when two_phase_recommendations is disabled": {
			args: &sdk.WorkloadoptimizationV1StartupSettings{
				TwoPhaseRecommendations: &sdk.WorkloadoptimizationV1TwoPhaseRecommendations{
					Enabled: false,
				},
			},
			exp: []map[string]any{
				{
					FieldStartupTwoPhaseRecommendations: []map[string]any{
						{
							FieldStartupTwoPhaseRecommendationsEnabled: false,
						},
					},
				},
			},
		},
		"should return startup map when two_phase_recommendations has requests_on_startup": {
			args: &sdk.WorkloadoptimizationV1StartupSettings{
				TwoPhaseRecommendations: &sdk.WorkloadoptimizationV1TwoPhaseRecommendations{
					Enabled: true,
					RequestsOnStartup: &sdk.WorkloadoptimizationV1ResourceQuantity{
						CpuCores:  lo.ToPtr(0.5),
						MemoryGib: lo.ToPtr(1.5),
					},
				},
			},
			exp: []map[string]any{
				{
					FieldStartupTwoPhaseRecommendations: []map[string]any{
						{
							FieldStartupTwoPhaseRecommendationsEnabled: true,
							FieldStartupTwoPhaseRecommendationsRequestsOnStartup: []map[string]any{
								{
									FieldStartupTwoPhaseRecommendationsCpuCores:  0.5,
									FieldStartupTwoPhaseRecommendationsMemoryGib: 1.5,
								},
							},
						},
					},
				},
			},
		},
		"should return startup map when period_seconds and two_phase_recommendations are set": {
			args: &sdk.WorkloadoptimizationV1StartupSettings{
				PeriodSeconds: lo.ToPtr(int32(600)),
				TwoPhaseRecommendations: &sdk.WorkloadoptimizationV1TwoPhaseRecommendations{
					Enabled: true,
					RequestsOnStartup: &sdk.WorkloadoptimizationV1ResourceQuantity{
						CpuCores:  lo.ToPtr(2.0),
						MemoryGib: lo.ToPtr(4.0),
					},
				},
			},
			exp: []map[string]any{
				{
					"period_seconds": 600,
					FieldStartupTwoPhaseRecommendations: []map[string]any{
						{
							FieldStartupTwoPhaseRecommendationsEnabled: true,
							FieldStartupTwoPhaseRecommendationsRequestsOnStartup: []map[string]any{
								{
									FieldStartupTwoPhaseRecommendationsCpuCores:  2.0,
									FieldStartupTwoPhaseRecommendationsMemoryGib: 4.0,
								},
							},
						},
					},
				},
			},
		},
		"should return nil when input is nil": {
			args: nil,
			exp:  nil,
		},
		"should return nil when settings are empty": {
			args: &sdk.WorkloadoptimizationV1StartupSettings{},
			exp:  nil,
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			r := require.New(t)
			got := toStartupMap(tt.args)
			r.Equal(tt.exp, got)
		})
	}
}

func Test_toAnomalyDetection(t *testing.T) {
	tests := map[string]struct {
		args map[string]any
		exp  *sdk.WorkloadoptimizationV1AnomalyDetectionSettings
	}{
		"should return nil on empty map": {
			args: map[string]any{},
			exp:  nil,
		},
		"should return anomaly detection settings with cpu_pressure": {
			args: map[string]any{
				FieldAnomalyDetectionCpuPressure: []any{
					map[string]any{
						FieldCpuStallThresholdPercentage: float64(50),
						FieldMinPressuredPodPercentage:   float64(30),
					},
				},
			},
			exp: &sdk.WorkloadoptimizationV1AnomalyDetectionSettings{
				CpuPressure: &sdk.WorkloadoptimizationV1CPUPressureSettings{
					CpuStallThresholdPercentage: 50,
					MinPressuredPodPercentage:   30,
				},
			},
		},
		"should return anomaly detection settings with infinite_memory_scaling enabled": {
			args: map[string]any{
				FieldAnomalyDetectionInfiniteMemoryScaling: []any{
					map[string]any{
						FieldInfiniteMemoryScalingEnabled: true,
					},
				},
			},
			exp: &sdk.WorkloadoptimizationV1AnomalyDetectionSettings{
				InfiniteMemoryScaling: &sdk.WorkloadoptimizationV1InfiniteMemoryScalingSettings{
					Enabled: true,
				},
			},
		},
		"should return anomaly detection settings with infinite_memory_scaling disabled": {
			args: map[string]any{
				FieldAnomalyDetectionInfiniteMemoryScaling: []any{
					map[string]any{
						FieldInfiniteMemoryScalingEnabled: false,
					},
				},
			},
			exp: &sdk.WorkloadoptimizationV1AnomalyDetectionSettings{
				InfiniteMemoryScaling: &sdk.WorkloadoptimizationV1InfiniteMemoryScalingSettings{
					Enabled: false,
				},
			},
		},
		"should return anomaly detection settings with both cpu_pressure and infinite_memory_scaling": {
			args: map[string]any{
				FieldAnomalyDetectionCpuPressure: []any{
					map[string]any{
						FieldCpuStallThresholdPercentage: float64(50),
						FieldMinPressuredPodPercentage:   float64(30),
					},
				},
				FieldAnomalyDetectionInfiniteMemoryScaling: []any{
					map[string]any{
						FieldInfiniteMemoryScalingEnabled: false,
					},
				},
			},
			exp: &sdk.WorkloadoptimizationV1AnomalyDetectionSettings{
				CpuPressure: &sdk.WorkloadoptimizationV1CPUPressureSettings{
					CpuStallThresholdPercentage: 50,
					MinPressuredPodPercentage:   30,
				},
				InfiniteMemoryScaling: &sdk.WorkloadoptimizationV1InfiniteMemoryScalingSettings{
					Enabled: false,
				},
			},
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			r := require.New(t)
			got := toAnomalyDetection(tt.args)
			r.Equal(tt.exp, got)
		})
	}
}

func Test_toAnomalyDetectionMap(t *testing.T) {
	tests := map[string]struct {
		args *sdk.WorkloadoptimizationV1AnomalyDetectionSettings
		exp  []map[string]any
	}{
		"should return nil for nil input": {
			args: nil,
			exp:  nil,
		},
		"should return anomaly detection map with cpu_pressure": {
			args: &sdk.WorkloadoptimizationV1AnomalyDetectionSettings{
				CpuPressure: &sdk.WorkloadoptimizationV1CPUPressureSettings{
					CpuStallThresholdPercentage: 50,
					MinPressuredPodPercentage:   30,
				},
			},
			exp: []map[string]any{
				{
					FieldAnomalyDetectionCpuPressure: []map[string]any{
						{
							FieldCpuStallThresholdPercentage: float64(50),
							FieldMinPressuredPodPercentage:   float64(30),
						},
					},
				},
			},
		},
		"should return anomaly detection map with infinite_memory_scaling enabled": {
			args: &sdk.WorkloadoptimizationV1AnomalyDetectionSettings{
				InfiniteMemoryScaling: &sdk.WorkloadoptimizationV1InfiniteMemoryScalingSettings{
					Enabled: true,
				},
			},
			exp: []map[string]any{
				{
					FieldAnomalyDetectionInfiniteMemoryScaling: []map[string]any{
						{
							FieldInfiniteMemoryScalingEnabled: true,
						},
					},
				},
			},
		},
		"should return anomaly detection map with infinite_memory_scaling disabled": {
			args: &sdk.WorkloadoptimizationV1AnomalyDetectionSettings{
				InfiniteMemoryScaling: &sdk.WorkloadoptimizationV1InfiniteMemoryScalingSettings{
					Enabled: false,
				},
			},
			exp: []map[string]any{
				{
					FieldAnomalyDetectionInfiniteMemoryScaling: []map[string]any{
						{
							FieldInfiniteMemoryScalingEnabled: false,
						},
					},
				},
			},
		},
		"should return anomaly detection map with both cpu_pressure and infinite_memory_scaling": {
			args: &sdk.WorkloadoptimizationV1AnomalyDetectionSettings{
				CpuPressure: &sdk.WorkloadoptimizationV1CPUPressureSettings{
					CpuStallThresholdPercentage: 50,
					MinPressuredPodPercentage:   30,
				},
				InfiniteMemoryScaling: &sdk.WorkloadoptimizationV1InfiniteMemoryScalingSettings{
					Enabled: false,
				},
			},
			exp: []map[string]any{
				{
					FieldAnomalyDetectionCpuPressure: []map[string]any{
						{
							FieldCpuStallThresholdPercentage: float64(50),
							FieldMinPressuredPodPercentage:   float64(30),
						},
					},
					FieldAnomalyDetectionInfiniteMemoryScaling: []map[string]any{
						{
							FieldInfiniteMemoryScalingEnabled: false,
						},
					},
				},
			},
		},
		"should return nil for empty settings": {
			args: &sdk.WorkloadoptimizationV1AnomalyDetectionSettings{},
			exp:  nil,
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			r := require.New(t)
			got := toAnomalyDetectionMap(tt.args)
			r.Equal(tt.exp, got)
		})
	}
}

func Test_suppressInfiniteMemoryScalingRemovalDiff(t *testing.T) {
	resource := &schema.Resource{Schema: infiniteMemoryScalingConfigSchema()}
	configured := resource.Data(&sdkterraform.InstanceState{
		RawConfig: cty.ObjectVal(map[string]cty.Value{
			FieldAnomalyDetection: cty.ListVal([]cty.Value{
				cty.ObjectVal(map[string]cty.Value{
					FieldAnomalyDetectionInfiniteMemoryScaling: cty.ListVal([]cty.Value{
						cty.ObjectVal(map[string]cty.Value{
							FieldInfiniteMemoryScalingEnabled: cty.True,
						}),
					}),
				}),
			}),
		}),
	})
	unconfigured := resource.Data(&sdkterraform.InstanceState{})

	tests := map[string]struct {
		d        *schema.ResourceData
		oldValue string
		newValue string
		exp      bool
	}{
		"should suppress when the block is removed": {
			oldValue: "1",
			newValue: "0",
			exp:      true,
		},
		"should suppress when enabled is dropped": {
			oldValue: "true",
			newValue: "",
			exp:      true,
		},
		"should not suppress when enabled is set to false": {
			d:        configured,
			oldValue: "true",
			newValue: "false",
			exp:      false,
		},
		"should not suppress when the block is added": {
			d:        configured,
			oldValue: "0",
			newValue: "1",
			exp:      false,
		},
		"should suppress when the block is absent from the config": {
			d:        unconfigured,
			oldValue: "1",
			newValue: "0",
			exp:      true,
		},
		"should suppress when the block is absent from the config and the planned value is materialized by the schema default": {
			d:        unconfigured,
			oldValue: "false",
			newValue: "true",
			exp:      true,
		},
		"should not suppress when the block is present in the config": {
			d:        configured,
			oldValue: "1",
			newValue: "0",
			exp:      false,
		},
		"should not suppress a configured value change": {
			d:        configured,
			oldValue: "true",
			newValue: "false",
			exp:      false,
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			r := require.New(t)
			r.Equal(tt.exp, suppressInfiniteMemoryScalingRemovalDiff("", tt.oldValue, tt.newValue, tt.d))
		})
	}
}

func Test_infiniteMemoryScalingBlockRemovalProducesNoDiff(t *testing.T) {
	sch := infiniteMemoryScalingConfigSchema()
	sch[FieldAnomalyDetection].Elem.(*schema.Resource).Schema[FieldAnomalyDetectionInfiniteMemoryScaling].DiffSuppressFunc = suppressInfiniteMemoryScalingRemovalDiff

	blockPath := FieldAnomalyDetection + ".0." + FieldAnomalyDetectionInfiniteMemoryScaling
	config := sdkterraform.NewResourceConfigRaw(map[string]any{})

	tests := map[string]struct {
		stateEnabled string
	}{
		"should not plan a diff for an unconfigured block when the API reports the detector enabled": {
			stateEnabled: "true",
		},
		"should not plan a diff for an unconfigured block when the API reports the detector disabled": {
			stateEnabled: "false",
		},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			state := &sdkterraform.InstanceState{
				ID: "policy-id",
				Attributes: map[string]string{
					FieldAnomalyDetection + ".#":                          "1",
					blockPath + ".#":                                      "1",
					blockPath + ".0." + FieldInfiniteMemoryScalingEnabled: tt.stateEnabled,
				},
			}

			diff, err := schema.InternalMap(sch).Diff(context.Background(), state, config, nil, nil, false)
			r := require.New(t)
			r.NoError(err)
			r.Contains(diff.Attributes, FieldAnomalyDetection+".#")
			for k := range diff.Attributes {
				r.NotContains(k, FieldAnomalyDetectionInfiniteMemoryScaling,
					"nested infinite_memory_scaling diff was not suppressed: %s", k)
			}
		})
	}
}

func infiniteMemoryScalingConfigSchema() map[string]*schema.Schema {
	return map[string]*schema.Schema{
		FieldAnomalyDetection: {
			Type:     schema.TypeList,
			Optional: true,
			MaxItems: 1,
			Elem: &schema.Resource{
				Schema: map[string]*schema.Schema{
					FieldAnomalyDetectionInfiniteMemoryScaling: {
						Type:     schema.TypeList,
						Optional: true,
						MaxItems: 1,
						Elem: &schema.Resource{
							Schema: map[string]*schema.Schema{
								FieldInfiniteMemoryScalingEnabled: {
									Type:     schema.TypeBool,
									Optional: true,
									Default:  true,
								},
							},
						},
					},
				},
			},
		},
	}
}

func Test_toJvm(t *testing.T) {
	tests := map[string]struct {
		args map[string]any
		exp  *sdk.WorkloadoptimizationV1JVMSettings
	}{
		"should return jvm settings with memory optimization enabled": {
			args: map[string]any{
				"memory": []any{
					map[string]any{
						"optimization": true,
					},
				},
			},
			exp: &sdk.WorkloadoptimizationV1JVMSettings{
				Memory: &sdk.WorkloadoptimizationV1JVMMemorySettings{
					Optimization: true,
				},
			},
		},
		"should return jvm settings with memory optimization disabled": {
			args: map[string]any{
				"memory": []any{
					map[string]any{
						"optimization": false,
					},
				},
			},
			exp: &sdk.WorkloadoptimizationV1JVMSettings{
				Memory: &sdk.WorkloadoptimizationV1JVMMemorySettings{
					Optimization: false,
				},
			},
		},
		"should return jvm settings with auto instrument enabled": {
			args: map[string]any{
				"auto_instrument": true,
			},
			exp: &sdk.WorkloadoptimizationV1JVMSettings{
				AutoInstrument: lo.ToPtr(true),
			},
		},
		"should return jvm settings with auto instrument disabled": {
			args: map[string]any{
				"auto_instrument": false,
				"memory": []any{
					map[string]any{
						"optimization": true,
					},
				},
			},
			exp: &sdk.WorkloadoptimizationV1JVMSettings{
				AutoInstrument: lo.ToPtr(false),
				Memory: &sdk.WorkloadoptimizationV1JVMMemorySettings{
					Optimization: true,
				},
			},
		},
		"should return nil on empty map": {
			args: map[string]any{},
			exp:  nil,
		},
		"should return nil on nil map": {
			args: nil,
			exp:  nil,
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			r := require.New(t)
			got := toJvm(tt.args)
			r.Equal(tt.exp, got)
		})
	}
}

func Test_toJvmMap(t *testing.T) {
	tests := map[string]struct {
		args *sdk.WorkloadoptimizationV1JVMSettings
		exp  []map[string]any
	}{
		"should return jvm map with memory optimization": {
			args: &sdk.WorkloadoptimizationV1JVMSettings{
				Memory: &sdk.WorkloadoptimizationV1JVMMemorySettings{
					Optimization: true,
				},
			},
			exp: []map[string]any{
				{
					"memory": []map[string]any{{
						"optimization": true,
					}},
				},
			},
		},
		"should return jvm map with auto instrument enabled": {
			args: &sdk.WorkloadoptimizationV1JVMSettings{
				AutoInstrument: lo.ToPtr(true),
			},
			exp: []map[string]any{
				{
					"auto_instrument": true,
				},
			},
		},
		"should return jvm map with auto instrument disabled": {
			args: &sdk.WorkloadoptimizationV1JVMSettings{
				AutoInstrument: lo.ToPtr(false),
				Memory: &sdk.WorkloadoptimizationV1JVMMemorySettings{
					Optimization: true,
				},
			},
			exp: []map[string]any{
				{
					"auto_instrument": false,
					"memory": []map[string]any{{
						"optimization": true,
					}},
				},
			},
		},
		"should return nil for nil input": {
			args: nil,
			exp:  nil,
		},
		"should return nil for empty settings": {
			args: &sdk.WorkloadoptimizationV1JVMSettings{},
			exp:  nil,
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			r := require.New(t)
			got := toJvmMap(tt.args)
			r.Equal(tt.exp, got)
		})
	}
}

func Test_toHpaConverters(t *testing.T) {
	tests := map[string]struct {
		args []any
		exp  *[]sdk.WorkloadoptimizationV1HPAConverters
	}{
		"should return nil for empty input": {
			args: []any{},
			exp:  nil,
		},
		"should return hpa converters with AVERAGE_VALUE_FROM_ORIGINAL_REQUESTS type": {
			args: []any{
				map[string]any{
					FieldHpaConverterType: FieldHpaConverterTypeAverageValueFromOriginalRequests,
				},
			},
			exp: &[]sdk.WorkloadoptimizationV1HPAConverters{
				{Type: sdk.WorkloadoptimizationV1HPAConverterType(FieldHpaConverterTypeAverageValueFromOriginalRequests)},
			},
		},
		"should return multiple hpa converters": {
			args: []any{
				map[string]any{FieldHpaConverterType: FieldHpaConverterTypeAverageValueFromOriginalRequests},
				map[string]any{FieldHpaConverterType: FieldHpaConverterTypeAverageValueFromOriginalRequests},
			},
			exp: &[]sdk.WorkloadoptimizationV1HPAConverters{
				{Type: sdk.WorkloadoptimizationV1HPAConverterType(FieldHpaConverterTypeAverageValueFromOriginalRequests)},
				{Type: sdk.WorkloadoptimizationV1HPAConverterType(FieldHpaConverterTypeAverageValueFromOriginalRequests)},
			},
		},
		"should skip entries that are not a map[string]any": {
			args: []any{
				"not-a-map",
				map[string]any{FieldHpaConverterType: FieldHpaConverterTypeAverageValueFromOriginalRequests},
			},
			exp: &[]sdk.WorkloadoptimizationV1HPAConverters{
				{Type: sdk.WorkloadoptimizationV1HPAConverterType(FieldHpaConverterTypeAverageValueFromOriginalRequests)},
			},
		},
		"should skip entries where type field is not a string": {
			args: []any{
				map[string]any{FieldHpaConverterType: 123},
				map[string]any{FieldHpaConverterType: FieldHpaConverterTypeAverageValueFromOriginalRequests},
			},
			exp: &[]sdk.WorkloadoptimizationV1HPAConverters{
				{Type: sdk.WorkloadoptimizationV1HPAConverterType(FieldHpaConverterTypeAverageValueFromOriginalRequests)},
			},
		},
		"should return nil when all entries are invalid": {
			args: []any{
				"not-a-map",
				map[string]any{FieldHpaConverterType: 123},
				map[string]any{"other": "value"},
			},
			exp: nil,
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			r := require.New(t)
			got := toHpaConverters(tt.args)
			r.Equal(tt.exp, got)
			if tt.exp != nil {
				r.Len(*got, len(*tt.exp))
			}
		})
	}
}

func Test_toHpaConvertersMap(t *testing.T) {
	tests := map[string]struct {
		args *[]sdk.WorkloadoptimizationV1HPAConverters
		exp  []map[string]any
	}{
		"should return nil for nil input": {
			args: nil,
			exp:  nil,
		},
		"should return hpa converters map with AVERAGE_VALUE_FROM_ORIGINAL_REQUESTS type": {
			args: &[]sdk.WorkloadoptimizationV1HPAConverters{
				{Type: sdk.WorkloadoptimizationV1HPAConverterType(FieldHpaConverterTypeAverageValueFromOriginalRequests)},
			},
			exp: []map[string]any{
				{FieldHpaConverterType: FieldHpaConverterTypeAverageValueFromOriginalRequests},
			},
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			r := require.New(t)
			got := toHpaConvertersMap(tt.args)
			r.Equal(tt.exp, got)
		})
	}
}

func Test_resourceWorkloadScalingPolicyCreate(t *testing.T) {
	organizationId := "63d2af53-9a42-4968-be1e-39316ebfd8d4"
	clusterId := "4e4cd9eb-82eb-407e-a926-e5fef81cab50"
	name := "test-sp"
	policyId := "98173807-6568-4e2b-9fe1-bcece3301649"

	tests := map[string]struct {
		state          map[string]cty.Value
		schemaVersion  int
		setup          func(r *require.Assertions, mockClient *mock_sdk.MockClientInterface)
		expDiag        diag.Diagnostics
		expScopePreset string
	}{
		"should create scaling policy": {
			schemaVersion: 0,
			state: map[string]cty.Value{
				"cluster_id": cty.StringVal(clusterId),
				"name":       cty.StringVal(name),
				"apply_type": cty.StringVal("IMMEDIATE"),
			},
			setup: func(r *require.Assertions, mockClient *mock_sdk.MockClientInterface) {
				applyType := sdk.WorkloadoptimizationV1ApplyType("IMMEDIATE")
				policy := &sdk.WorkloadoptimizationV1WorkloadScalingPolicy{
					OrganizationId: organizationId,
					ClusterId:      clusterId,
					Id:             policyId,
					Name:           name,
					ApplyType:      applyType,
				}

				mockClient.EXPECT().
					WorkloadOptimizationAPICreateWorkloadScalingPolicy(gomock.Any(), clusterId, gomock.Any()).
					DoAndReturn(func(_ context.Context, cID string, req sdk.WorkloadOptimizationAPICreateWorkloadScalingPolicyJSONRequestBody, _ ...sdk.RequestEditorFn) (*http.Response, error) {
						r.Equal(clusterId, cID)
						return toResponse(r, policy, http.StatusOK)
					})
				mockClient.EXPECT().
					WorkloadOptimizationAPIGetWorkloadScalingPolicy(gomock.Any(), clusterId, policyId).
					DoAndReturn(func(_ context.Context, cID string, pID string, _ ...sdk.RequestEditorFn) (*http.Response, error) {
						r.Equal(clusterId, cID)
						r.Equal(policyId, pID)
						return toResponse(r, policy, http.StatusOK)
					})
			},
		},
		"should create scaling policy with scope in recommendation policies": {
			schemaVersion: 0,
			state: map[string]cty.Value{
				"cluster_id": cty.StringVal(clusterId),
				"name":       cty.StringVal(name),
				"apply_type": cty.StringVal("IMMEDIATE"),
				"scope": cty.ListVal([]cty.Value{
					cty.ObjectVal(map[string]cty.Value{
						"preset": cty.StringVal(string(sdk.WorkloadoptimizationV1ScopePresetSCOPEPRESETINSTANCETYPE)),
					}),
				}),
			},
			expScopePreset: string(sdk.WorkloadoptimizationV1ScopePresetSCOPEPRESETINSTANCETYPE),
			setup: func(r *require.Assertions, mockClient *mock_sdk.MockClientInterface) {
				applyType := sdk.WorkloadoptimizationV1ApplyType("IMMEDIATE")
				policy := &sdk.WorkloadoptimizationV1WorkloadScalingPolicy{
					OrganizationId: organizationId,
					ClusterId:      clusterId,
					Id:             policyId,
					Name:           name,
					ApplyType:      applyType,
					RecommendationPolicies: sdk.WorkloadoptimizationV1RecommendationPolicies{
						Scope: &sdk.WorkloadoptimizationV1ScopeSettings{
							Preset: lo.ToPtr(sdk.WorkloadoptimizationV1ScopePresetSCOPEPRESETINSTANCETYPE),
						},
					},
				}

				mockClient.EXPECT().
					WorkloadOptimizationAPICreateWorkloadScalingPolicy(gomock.Any(), clusterId, gomock.Any()).
					DoAndReturn(func(_ context.Context, cID string, req sdk.WorkloadOptimizationAPICreateWorkloadScalingPolicyJSONRequestBody, _ ...sdk.RequestEditorFn) (*http.Response, error) {
						r.Equal(clusterId, cID)
						r.NotNil(req.RecommendationPolicies.Scope)
						r.Equal(sdk.WorkloadoptimizationV1ScopePresetSCOPEPRESETINSTANCETYPE, lo.FromPtr(req.RecommendationPolicies.Scope.Preset))
						return toResponse(r, policy, http.StatusOK)
					})
				mockClient.EXPECT().
					WorkloadOptimizationAPIGetWorkloadScalingPolicy(gomock.Any(), clusterId, policyId).
					DoAndReturn(func(_ context.Context, cID string, pID string, _ ...sdk.RequestEditorFn) (*http.Response, error) {
						r.Equal(clusterId, cID)
						r.Equal(policyId, pID)
						return toResponse(r, policy, http.StatusOK)
					})
			},
		},
		"should create scaling policy with retries": {
			schemaVersion: 0,
			state: map[string]cty.Value{
				"cluster_id": cty.StringVal(clusterId),
				"name":       cty.StringVal(name),
				"apply_type": cty.StringVal("IMMEDIATE"),
			},
			setup: func(r *require.Assertions, mockClient *mock_sdk.MockClientInterface) {
				applyType := sdk.WorkloadoptimizationV1ApplyType("IMMEDIATE")
				policy := &sdk.WorkloadoptimizationV1WorkloadScalingPolicy{
					OrganizationId: organizationId,
					ClusterId:      clusterId,
					Id:             policyId,
					Name:           name,
					ApplyType:      applyType,
				}

				cnt := 0
				mockClient.EXPECT().
					WorkloadOptimizationAPICreateWorkloadScalingPolicy(gomock.Any(), clusterId, gomock.Any()).
					DoAndReturn(func(_ context.Context, cID string, req sdk.WorkloadOptimizationAPICreateWorkloadScalingPolicyJSONRequestBody, _ ...sdk.RequestEditorFn) (*http.Response, error) {
						r.Equal(clusterId, cID)
						cnt++
						if cnt < 2 {
							return toResponse(r, nil, http.StatusServiceUnavailable)
						}
						return toResponse(r, policy, http.StatusOK)
					}).Times(2)
				mockClient.EXPECT().
					WorkloadOptimizationAPIGetWorkloadScalingPolicy(gomock.Any(), clusterId, policyId).
					DoAndReturn(func(_ context.Context, cID string, pID string, _ ...sdk.RequestEditorFn) (*http.Response, error) {
						r.Equal(clusterId, cID)
						r.Equal(policyId, pID)
						return toResponse(r, policy, http.StatusOK)
					})
			},
		},
		"should not retry 400 status code": {
			schemaVersion: 0,
			state: map[string]cty.Value{
				"cluster_id": cty.StringVal(clusterId),
				"name":       cty.StringVal(name),
				"apply_type": cty.StringVal("IMMEDIATE"),
			},
			setup: func(r *require.Assertions, mockClient *mock_sdk.MockClientInterface) {
				mockClient.EXPECT().
					WorkloadOptimizationAPICreateWorkloadScalingPolicy(gomock.Any(), clusterId, gomock.Any()).
					DoAndReturn(func(_ context.Context, cID string, req sdk.WorkloadOptimizationAPICreateWorkloadScalingPolicyJSONRequestBody, _ ...sdk.RequestEditorFn) (*http.Response, error) {
						r.Equal(clusterId, cID)
						return toResponse(r, nil, http.StatusBadRequest)
					})
			},
			expDiag: diag.Diagnostics{
				diag.Diagnostic{
					Summary: "expected status code 200, received: status=400 body=null\n",
				},
			},
		},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			r := require.New(t)
			mockClient := mock_sdk.NewMockClientInterface(gomock.NewController(t))

			provider := &ProviderConfig{
				api: &sdk.ClientWithResponses{
					ClientInterface: mockClient,
				},
			}

			scalingPolicyResource := resourceWorkloadScalingPolicy()
			stateValue := cty.ObjectVal(tt.state)

			state := sdkterraform.NewInstanceStateShimmedFromValue(stateValue, tt.schemaVersion)
			data := scalingPolicyResource.Data(state)

			tt.setup(r, mockClient)

			result := scalingPolicyResource.CreateContext(t.Context(), data, provider)

			if tt.expDiag != nil {
				r.Equal(tt.expDiag, result)
			} else {
				r.Nil(result)
				r.False(result.HasError())
				r.Equal(policyId, data.Id())

				if tt.expScopePreset != "" {
					scope, ok := data.Get(FieldScope).([]any)
					r.True(ok)
					r.Len(scope, 1)
					r.Equal(tt.expScopePreset, scope[0].(map[string]any)[FieldScopePreset])
				}
			}
		})
	}
}

func Test_updateScalingPolicy_scope(t *testing.T) {
	clusterId := "4e4cd9eb-82eb-407e-a926-e5fef81cab50"
	name := "test-sp"
	policyId := "98173807-6568-4e2b-9fe1-bcece3301649"

	config := func(withScope bool) map[string]any {
		cfg := map[string]any{
			"name":              name,
			"cluster_id":        clusterId,
			"apply_type":        "IMMEDIATE",
			"management_option": "MANAGED",
			"cpu":               []any{map[string]any{"function": "MAX"}},
			"memory":            []any{map[string]any{"function": "MAX"}},
		}
		if withScope {
			cfg[FieldScope] = []any{map[string]any{
				FieldScopePreset: string(sdk.WorkloadoptimizationV1ScopePresetSCOPEPRESETINSTANCETYPE),
			}}
		}

		return cfg
	}

	tests := map[string]struct {
		priorScope bool
		nextScope  bool
		expScope   *sdk.WorkloadoptimizationV1ScopeSettings
	}{
		"should send scope when the block is added": {
			priorScope: false,
			nextScope:  true,
			expScope: &sdk.WorkloadoptimizationV1ScopeSettings{
				Preset: lo.ToPtr(sdk.WorkloadoptimizationV1ScopePresetSCOPEPRESETINSTANCETYPE),
			},
		},
		"should omit scope when the block is removed": {
			priorScope: true,
			nextScope:  false,
			expScope:   nil,
		},
	}

	for testName, tt := range tests {
		t.Run(testName, func(t *testing.T) {
			r := require.New(t)
			mockClient := mock_sdk.NewMockClientInterface(gomock.NewController(t))
			provider := &ProviderConfig{api: &sdk.ClientWithResponses{ClientInterface: mockClient}}

			scalingPolicyResource := resourceWorkloadScalingPolicy()
			priorData := schema.TestResourceDataRaw(t, scalingPolicyResource.Schema, config(tt.priorScope))
			priorData.SetId(policyId)

			diff, err := scalingPolicyResource.Diff(
				t.Context(),
				priorData.State(),
				sdkterraform.NewResourceConfigRaw(config(tt.nextScope)),
				nil,
			)
			r.NoError(err)

			data, err := schema.InternalMap(scalingPolicyResource.Schema).Data(priorData.State(), diff)
			r.NoError(err)
			data.SetId(policyId)

			policy := &sdk.WorkloadoptimizationV1WorkloadScalingPolicy{
				ClusterId: clusterId,
				Id:        policyId,
				Name:      name,
			}

			mockClient.EXPECT().
				WorkloadOptimizationAPIUpdateWorkloadScalingPolicy(gomock.Any(), clusterId, policyId, gomock.Any()).
				DoAndReturn(func(_ context.Context, cID string, pID string, req sdk.WorkloadOptimizationAPIUpdateWorkloadScalingPolicyJSONRequestBody, _ ...sdk.RequestEditorFn) (*http.Response, error) {
					r.Equal(clusterId, cID)
					r.Equal(policyId, pID)
					r.Equal(tt.expScope, req.RecommendationPolicies.Scope)

					return toResponse(r, policy, http.StatusOK)
				})
			mockClient.EXPECT().
				WorkloadOptimizationAPIGetWorkloadScalingPolicy(gomock.Any(), clusterId, policyId).
				DoAndReturn(func(_ context.Context, cID string, pID string, _ ...sdk.RequestEditorFn) (*http.Response, error) {
					r.Equal(clusterId, cID)
					r.Equal(policyId, pID)

					return toResponse(r, policy, http.StatusOK)
				})

			_, err = updateScalingPolicy(t.Context(), data, provider)
			r.NoError(err)
		})
	}
}

func Test_workloadScalingPolicy_unexpectedBody(t *testing.T) {
	clusterID := "4e4cd9eb-82eb-407e-a926-e5fef81cab50"
	policyID := "98173807-6568-4e2b-9fe1-bcece3301649"
	name := "test-sp"

	htmlResponse := func() *http.Response {
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": {"text/html"}},
			Body:       io.NopCloser(strings.NewReader("<html>maintenance</html>")),
		}
	}
	jsonResponse := func(r *require.Assertions, v any, statusCode int) *http.Response {
		resp, err := toResponse(r, v, statusCode)
		r.NoError(err)
		return resp
	}

	res := resourceWorkloadScalingPolicy()
	tests := map[string]struct {
		id      string
		run     func(context.Context, *schema.ResourceData, any) diag.Diagnostics
		setup   func(r *require.Assertions, m *mock_sdk.MockClientInterface)
		expBody string
	}{
		"create": {
			run: res.CreateContext,
			setup: func(_ *require.Assertions, m *mock_sdk.MockClientInterface) {
				m.EXPECT().WorkloadOptimizationAPICreateWorkloadScalingPolicy(gomock.Any(), clusterID, gomock.Any()).Return(htmlResponse(), nil)
			},
			expBody: "<html>maintenance</html>",
		},
		"read after create": {
			run: res.CreateContext,
			setup: func(r *require.Assertions, m *mock_sdk.MockClientInterface) {
				policy := &sdk.WorkloadoptimizationV1WorkloadScalingPolicy{Id: policyID, Name: name}
				m.EXPECT().WorkloadOptimizationAPICreateWorkloadScalingPolicy(gomock.Any(), clusterID, gomock.Any()).Return(jsonResponse(r, policy, http.StatusOK), nil)
				m.EXPECT().WorkloadOptimizationAPIGetWorkloadScalingPolicy(gomock.Any(), clusterID, policyID).Return(htmlResponse(), nil)
			},
			expBody: "<html>maintenance</html>",
		},
		"list after create conflict": {
			run: res.CreateContext,
			setup: func(r *require.Assertions, m *mock_sdk.MockClientInterface) {
				m.EXPECT().WorkloadOptimizationAPICreateWorkloadScalingPolicy(gomock.Any(), clusterID, gomock.Any()).Return(jsonResponse(r, nil, http.StatusConflict), nil)
				m.EXPECT().WorkloadOptimizationAPIListWorkloadScalingPolicies(gomock.Any(), clusterID).Return(htmlResponse(), nil)
			},
			expBody: "<html>maintenance</html>",
		},
		"read": {
			id:  policyID,
			run: res.ReadContext,
			setup: func(_ *require.Assertions, m *mock_sdk.MockClientInterface) {
				m.EXPECT().WorkloadOptimizationAPIGetWorkloadScalingPolicy(gomock.Any(), clusterID, policyID).Return(htmlResponse(), nil)
			},
			expBody: "<html>maintenance</html>",
		},
		"read without policy ID": {
			id:  policyID,
			run: res.ReadContext,
			setup: func(r *require.Assertions, m *mock_sdk.MockClientInterface) {
				m.EXPECT().WorkloadOptimizationAPIGetWorkloadScalingPolicy(gomock.Any(), clusterID, policyID).Return(jsonResponse(r, nil, http.StatusOK), nil)
			},
			expBody: "null\n",
		},
		"delete": {
			id:  policyID,
			run: res.DeleteContext,
			setup: func(_ *require.Assertions, m *mock_sdk.MockClientInterface) {
				m.EXPECT().WorkloadOptimizationAPIGetWorkloadScalingPolicy(gomock.Any(), clusterID, policyID).Return(htmlResponse(), nil)
			},
			expBody: "<html>maintenance</html>",
		},
	}

	for testName, tt := range tests {
		t.Run(testName, func(t *testing.T) {
			r := require.New(t)
			mockClient := mock_sdk.NewMockClientInterface(gomock.NewController(t))
			tt.setup(r, mockClient)

			state := sdkterraform.NewInstanceStateShimmedFromValue(cty.ObjectVal(map[string]cty.Value{
				"cluster_id": cty.StringVal(clusterID),
				"name":       cty.StringVal(name),
				"apply_type": cty.StringVal("IMMEDIATE"),
			}), 0)
			state.ID = tt.id
			data := res.Data(state)

			result := tt.run(t.Context(), data, &ProviderConfig{api: &sdk.ClientWithResponses{ClientInterface: mockClient}})

			r.Equal(diag.Diagnostics{{Summary: "unexpected response body, received: status=200 body=" + tt.expBody}}, result)
			r.Equal(name, data.Get("name"))
		})
	}
}

func Test_workloadScalingPolicy_responseErrors(t *testing.T) {
	clusterID := "4e4cd9eb-82eb-407e-a926-e5fef81cab50"
	policyID := "98173807-6568-4e2b-9fe1-bcece3301649"
	name := "test-sp"
	res := resourceWorkloadScalingPolicy()

	tests := map[string]struct {
		id    string
		run   func(context.Context, *schema.ResourceData, any) diag.Diagnostics
		setup func(r *require.Assertions, m *mock_sdk.MockClientInterface) string
		expID string
	}{
		"create without policy ID": {
			run: res.CreateContext,
			setup: func(r *require.Assertions, m *mock_sdk.MockClientInterface) string {
				body := toJSON(r, map[string]any{"id": "", "name": name}).String()
				resp := &http.Response{
					StatusCode: http.StatusOK,
					Header:     http.Header{"Content-Type": {"application/json"}},
					Body:       io.NopCloser(strings.NewReader(body)),
				}
				m.EXPECT().WorkloadOptimizationAPICreateWorkloadScalingPolicy(gomock.Any(), clusterID, gomock.Any()).Return(resp, nil)
				return "unexpected response body, received: status=200 body=" + body
			},
		},
		"read different policy ID": {
			id:  policyID,
			run: res.ReadContext,
			setup: func(r *require.Assertions, m *mock_sdk.MockClientInterface) string {
				resp, err := toResponse(r, &sdk.WorkloadoptimizationV1WorkloadScalingPolicy{Id: "different-id", Name: "other-policy"}, http.StatusOK)
				r.NoError(err)
				m.EXPECT().WorkloadOptimizationAPIGetWorkloadScalingPolicy(gomock.Any(), clusterID, policyID).Return(resp, nil)
				return fmt.Sprintf("unexpected scaling policy: got id %q, want %q", "different-id", policyID)
			},
			expID: policyID,
		},
		"read different policy ID after create": {
			run: res.CreateContext,
			setup: func(r *require.Assertions, m *mock_sdk.MockClientInterface) string {
				created, err := toResponse(r, &sdk.WorkloadoptimizationV1WorkloadScalingPolicy{Id: policyID, Name: name}, http.StatusOK)
				r.NoError(err)
				resp, err := toResponse(r, &sdk.WorkloadoptimizationV1WorkloadScalingPolicy{Id: "different-id", Name: "other-policy"}, http.StatusOK)
				r.NoError(err)
				m.EXPECT().WorkloadOptimizationAPICreateWorkloadScalingPolicy(gomock.Any(), clusterID, gomock.Any()).Return(created, nil)
				m.EXPECT().WorkloadOptimizationAPIGetWorkloadScalingPolicy(gomock.Any(), clusterID, policyID).Return(resp, nil)
				return fmt.Sprintf("unexpected scaling policy: got id %q, want %q", "different-id", policyID)
			},
			expID: policyID,
		},
		"delete already deleted policy": {
			id:  policyID,
			run: res.DeleteContext,
			setup: func(_ *require.Assertions, m *mock_sdk.MockClientInterface) string {
				resp := &http.Response{
					StatusCode: http.StatusNotFound,
					Header:     http.Header{},
					Body:       io.NopCloser(strings.NewReader("")),
				}
				m.EXPECT().WorkloadOptimizationAPIGetWorkloadScalingPolicy(gomock.Any(), clusterID, policyID).Return(resp, nil)
				return ""
			},
			expID: policyID,
		},
		"delete server error": {
			id:  policyID,
			run: res.DeleteContext,
			setup: func(_ *require.Assertions, m *mock_sdk.MockClientInterface) string {
				resp := &http.Response{
					StatusCode: http.StatusInternalServerError,
					Header:     http.Header{"Content-Type": {"text/plain"}},
					Body:       io.NopCloser(strings.NewReader("internal error")),
				}
				m.EXPECT().WorkloadOptimizationAPIGetWorkloadScalingPolicy(gomock.Any(), clusterID, policyID).Return(resp, nil)
				return "expected status code 200, received: status=500 body=internal error"
			},
			expID: policyID,
		},
	}

	for testName, tt := range tests {
		t.Run(testName, func(t *testing.T) {
			r := require.New(t)
			mockClient := mock_sdk.NewMockClientInterface(gomock.NewController(t))
			expErr := tt.setup(r, mockClient)

			state := sdkterraform.NewInstanceStateShimmedFromValue(cty.ObjectVal(map[string]cty.Value{
				"cluster_id": cty.StringVal(clusterID),
				"name":       cty.StringVal(name),
				"apply_type": cty.StringVal("IMMEDIATE"),
			}), 0)
			state.ID = tt.id
			data := res.Data(state)

			result := tt.run(t.Context(), data, &ProviderConfig{api: &sdk.ClientWithResponses{ClientInterface: mockClient}})

			if expErr == "" {
				r.False(result.HasError(), "%v", result)
			} else {
				r.Equal(diag.Diagnostics{{Summary: expErr}}, result)
			}
			r.Equal(tt.expID, data.Id())
			r.Equal(name, data.Get("name"))
		})
	}
}

func toJSON(r *require.Assertions, v any) *bytes.Buffer {
	body := bytes.NewBuffer([]byte(""))
	err := json.NewEncoder(body).Encode(v)
	r.NoError(err)
	return body
}

func toResponse(r *require.Assertions, v any, statusCode int) (*http.Response, error) {
	return &http.Response{StatusCode: statusCode, Body: io.NopCloser(toJSON(r, v)), Header: map[string][]string{"Content-Type": {"json"}}}, nil
}

func Test_toWorkloadScalingPoliciesMap(t *testing.T) {
	tests := map[string]struct {
		previousCfg map[string]any
		policies    sdk.WorkloadoptimizationV1ResourcePolicies
		expected    []map[string]any
	}{
		"should map limit strategy with only_if_original_exist true": {
			previousCfg: map[string]any{},
			policies: sdk.WorkloadoptimizationV1ResourcePolicies{
				Function: sdk.WorkloadoptimizationV1ResourcePoliciesFunctionQUANTILE,
				Args:     []string{"0.9"},
				Overhead: 0.1,
				Limit: &sdk.WorkloadoptimizationV1ResourceLimitStrategy{
					Type:                sdk.WorkloadoptimizationV1ResourceLimitStrategyTypeMULTIPLIER,
					Multiplier:          lo.ToPtr(2.0),
					OnlyIfOriginalExist: lo.ToPtr(true),
				},
			},
			expected: []map[string]any{
				{
					"function": sdk.WorkloadoptimizationV1ResourcePoliciesFunctionQUANTILE,
					"args":     []string{"0.9"},
					"overhead": 0.1,
					"min":      (*float64)(nil),
					"max":      (*float64)(nil),
					"limit": []map[string]any{
						{
							FieldLimitStrategyType:                sdk.WorkloadoptimizationV1ResourceLimitStrategyTypeMULTIPLIER,
							FieldLimitStrategyMultiplier:          2.0,
							FieldLimitStrategyOnlyIfOriginalExist: true,
						},
					},
				},
			},
		},
		"should map limit strategy with only_if_original_exist false": {
			previousCfg: map[string]any{},
			policies: sdk.WorkloadoptimizationV1ResourcePolicies{
				Function: sdk.WorkloadoptimizationV1ResourcePoliciesFunctionMAX,
				Overhead: 0.15,
				Limit: &sdk.WorkloadoptimizationV1ResourceLimitStrategy{
					Type:                sdk.WorkloadoptimizationV1ResourceLimitStrategyTypeNOLIMIT,
					OnlyIfOriginalExist: lo.ToPtr(false),
				},
			},
			expected: []map[string]any{
				{
					"function": sdk.WorkloadoptimizationV1ResourcePoliciesFunctionMAX,
					"args":     []string(nil),
					"overhead": 0.15,
					"min":      (*float64)(nil),
					"max":      (*float64)(nil),
					"limit": []map[string]any{
						{
							FieldLimitStrategyType:                sdk.WorkloadoptimizationV1ResourceLimitStrategyTypeNOLIMIT,
							FieldLimitStrategyOnlyIfOriginalExist: false,
						},
					},
				},
			},
		},
		"should map limit strategy with only_if_original_lower true": {
			previousCfg: map[string]any{},
			policies: sdk.WorkloadoptimizationV1ResourcePolicies{
				Function: sdk.WorkloadoptimizationV1ResourcePoliciesFunctionQUANTILE,
				Args:     []string{"0.95"},
				Overhead: 0.2,
				Limit: &sdk.WorkloadoptimizationV1ResourceLimitStrategy{
					Type:                sdk.WorkloadoptimizationV1ResourceLimitStrategyTypeKEEPLIMITS,
					OnlyIfOriginalLower: lo.ToPtr(true),
				},
			},
			expected: []map[string]any{
				{
					"function": sdk.WorkloadoptimizationV1ResourcePoliciesFunctionQUANTILE,
					"args":     []string{"0.95"},
					"overhead": 0.2,
					"min":      (*float64)(nil),
					"max":      (*float64)(nil),
					"limit": []map[string]any{
						{
							FieldLimitStrategyType:                sdk.WorkloadoptimizationV1ResourceLimitStrategyTypeKEEPLIMITS,
							FieldLimitStrategyOnlyIfOriginalLower: true,
						},
					},
				},
			},
		},
		"should map limit strategy with only_if_original_lower false": {
			previousCfg: map[string]any{},
			policies: sdk.WorkloadoptimizationV1ResourcePolicies{
				Function: sdk.WorkloadoptimizationV1ResourcePoliciesFunctionQUANTILE,
				Args:     []string{"0.5"},
				Overhead: 0.05,
				Limit: &sdk.WorkloadoptimizationV1ResourceLimitStrategy{
					Type:                sdk.WorkloadoptimizationV1ResourceLimitStrategyTypeMULTIPLIER,
					Multiplier:          lo.ToPtr(1.5),
					OnlyIfOriginalLower: lo.ToPtr(false),
				},
			},
			expected: []map[string]any{
				{
					"function": sdk.WorkloadoptimizationV1ResourcePoliciesFunctionQUANTILE,
					"args":     []string{"0.5"},
					"overhead": 0.05,
					"min":      (*float64)(nil),
					"max":      (*float64)(nil),
					"limit": []map[string]any{
						{
							FieldLimitStrategyType:                sdk.WorkloadoptimizationV1ResourceLimitStrategyTypeMULTIPLIER,
							FieldLimitStrategyMultiplier:          1.5,
							FieldLimitStrategyOnlyIfOriginalLower: false,
						},
					},
				},
			},
		},
		"should map limit strategy with both only_if_original_exist and only_if_original_lower": {
			previousCfg: map[string]any{},
			policies: sdk.WorkloadoptimizationV1ResourcePolicies{
				Function: sdk.WorkloadoptimizationV1ResourcePoliciesFunctionMAX,
				Overhead: 0.3,
				Limit: &sdk.WorkloadoptimizationV1ResourceLimitStrategy{
					Type:                sdk.WorkloadoptimizationV1ResourceLimitStrategyTypeMULTIPLIER,
					Multiplier:          lo.ToPtr(2.5),
					OnlyIfOriginalExist: lo.ToPtr(true),
					OnlyIfOriginalLower: lo.ToPtr(true),
				},
			},
			expected: []map[string]any{
				{
					"function": sdk.WorkloadoptimizationV1ResourcePoliciesFunctionMAX,
					"args":     []string(nil),
					"overhead": 0.3,
					"min":      (*float64)(nil),
					"max":      (*float64)(nil),
					"limit": []map[string]any{
						{
							FieldLimitStrategyType:                sdk.WorkloadoptimizationV1ResourceLimitStrategyTypeMULTIPLIER,
							FieldLimitStrategyMultiplier:          2.5,
							FieldLimitStrategyOnlyIfOriginalExist: true,
							FieldLimitStrategyOnlyIfOriginalLower: true,
						},
					},
				},
			},
		},
		"should map limit strategy without only_if flags": {
			previousCfg: map[string]any{},
			policies: sdk.WorkloadoptimizationV1ResourcePolicies{
				Function: sdk.WorkloadoptimizationV1ResourcePoliciesFunctionQUANTILE,
				Args:     []string{"0.8"},
				Overhead: 0.12,
				Limit: &sdk.WorkloadoptimizationV1ResourceLimitStrategy{
					Type:       sdk.WorkloadoptimizationV1ResourceLimitStrategyTypeMULTIPLIER,
					Multiplier: lo.ToPtr(1.8),
				},
			},
			expected: []map[string]any{
				{
					"function": sdk.WorkloadoptimizationV1ResourcePoliciesFunctionQUANTILE,
					"args":     []string{"0.8"},
					"overhead": 0.12,
					"min":      (*float64)(nil),
					"max":      (*float64)(nil),
					"limit": []map[string]any{
						{
							FieldLimitStrategyType:       sdk.WorkloadoptimizationV1ResourceLimitStrategyTypeMULTIPLIER,
							FieldLimitStrategyMultiplier: 1.8,
						},
					},
				},
			},
		},
		"should not include limit when nil": {
			previousCfg: map[string]any{},
			policies: sdk.WorkloadoptimizationV1ResourcePolicies{
				Function: sdk.WorkloadoptimizationV1ResourcePoliciesFunctionMAX,
				Overhead: 0.1,
				Limit:    nil,
			},
			expected: []map[string]any{
				{
					"function": sdk.WorkloadoptimizationV1ResourcePoliciesFunctionMAX,
					"args":     []string(nil),
					"overhead": 0.1,
					"min":      (*float64)(nil),
					"max":      (*float64)(nil),
				},
			},
		},
		"should map constraints with constant min and percentage max": {
			previousCfg: map[string]any{},
			policies: sdk.WorkloadoptimizationV1ResourcePolicies{
				Function: sdk.WorkloadoptimizationV1ResourcePoliciesFunctionMAX,
				Overhead: 0.1,
				Constraints: &sdk.WorkloadoptimizationV1ConstraintsV2{
					Min: &sdk.WorkloadoptimizationV1ConstraintsV2Strategy{
						Constant: &sdk.WorkloadoptimizationV1ConstraintsV2Constant{Value: 0.5},
					},
					Max: &sdk.WorkloadoptimizationV1ConstraintsV2Strategy{
						PercentageOfOriginal: &sdk.WorkloadoptimizationV1ConstraintsV2PercentageOfOriginal{Value: 2.0},
					},
				},
			},
			expected: []map[string]any{
				{
					"function": sdk.WorkloadoptimizationV1ResourcePoliciesFunctionMAX,
					"args":     []string(nil),
					"overhead": 0.1,
					"min":      (*float64)(nil),
					"max":      (*float64)(nil),
					"constraints": []map[string]any{
						{
							"min": []map[string]any{
								{"constant": 0.5},
							},
							"max": []map[string]any{
								{"percentage_of_original": 2.0},
							},
						},
					},
				},
			},
		},
		"should map constraints with constant min only": {
			previousCfg: map[string]any{},
			policies: sdk.WorkloadoptimizationV1ResourcePolicies{
				Function: sdk.WorkloadoptimizationV1ResourcePoliciesFunctionMAX,
				Overhead: 0.1,
				Constraints: &sdk.WorkloadoptimizationV1ConstraintsV2{
					Min: &sdk.WorkloadoptimizationV1ConstraintsV2Strategy{
						Constant: &sdk.WorkloadoptimizationV1ConstraintsV2Constant{Value: 0.25},
					},
				},
			},
			expected: []map[string]any{
				{
					"function": sdk.WorkloadoptimizationV1ResourcePoliciesFunctionMAX,
					"args":     []string(nil),
					"overhead": 0.1,
					"min":      (*float64)(nil),
					"max":      (*float64)(nil),
					"constraints": []map[string]any{
						{
							"min": []map[string]any{
								{"constant": 0.25},
							},
						},
					},
				},
			},
		},
		"should map constraints with constant max only": {
			previousCfg: map[string]any{},
			policies: sdk.WorkloadoptimizationV1ResourcePolicies{
				Function: sdk.WorkloadoptimizationV1ResourcePoliciesFunctionMAX,
				Overhead: 0.1,
				Constraints: &sdk.WorkloadoptimizationV1ConstraintsV2{
					Max: &sdk.WorkloadoptimizationV1ConstraintsV2Strategy{
						Constant: &sdk.WorkloadoptimizationV1ConstraintsV2Constant{Value: 4.0},
					},
				},
			},
			expected: []map[string]any{
				{
					"function": sdk.WorkloadoptimizationV1ResourcePoliciesFunctionMAX,
					"args":     []string(nil),
					"overhead": 0.1,
					"min":      (*float64)(nil),
					"max":      (*float64)(nil),
					"constraints": []map[string]any{
						{
							"max": []map[string]any{
								{"constant": 4.0},
							},
						},
					},
				},
			},
		},
		"should map legacy min/max when constraints is nil": {
			previousCfg: map[string]any{},
			policies: sdk.WorkloadoptimizationV1ResourcePolicies{
				Function: sdk.WorkloadoptimizationV1ResourcePoliciesFunctionMAX,
				Overhead: 0.1,
				Min:      lo.ToPtr(0.5),
				Max:      lo.ToPtr(8.0),
			},
			expected: []map[string]any{
				{
					"function": sdk.WorkloadoptimizationV1ResourcePoliciesFunctionMAX,
					"args":     []string(nil),
					"overhead": 0.1,
					"min":      lo.ToPtr(0.5),
					"max":      lo.ToPtr(8.0),
				},
			},
		},
		"should prefer legacy when previous config had legacy even if API returns constraints": {
			previousCfg: map[string]any{
				"min": 0.01,
				"max": 4096.0,
			},
			policies: sdk.WorkloadoptimizationV1ResourcePolicies{
				Function: sdk.WorkloadoptimizationV1ResourcePoliciesFunctionMAX,
				Overhead: 0.1,
				Constraints: &sdk.WorkloadoptimizationV1ConstraintsV2{
					Min: &sdk.WorkloadoptimizationV1ConstraintsV2Strategy{
						Constant: &sdk.WorkloadoptimizationV1ConstraintsV2Constant{Value: 0.01},
					},
					Max: &sdk.WorkloadoptimizationV1ConstraintsV2Strategy{
						Constant: &sdk.WorkloadoptimizationV1ConstraintsV2Constant{Value: 4096.0},
					},
				},
				Min: lo.ToPtr(0.01),
				Max: lo.ToPtr(4096.0),
			},
			expected: []map[string]any{
				{
					"function": sdk.WorkloadoptimizationV1ResourcePoliciesFunctionMAX,
					"args":     []string(nil),
					"overhead": 0.1,
					"min":      lo.ToPtr(0.01),
					"max":      lo.ToPtr(4096.0),
				},
			},
		},
		"should prefer constraints when previous config had constraints": {
			previousCfg: map[string]any{
				"constraints": []map[string]any{
					{
						"max": []map[string]any{
							{"percentage_of_original": 200.0},
						},
					},
				},
			},
			policies: sdk.WorkloadoptimizationV1ResourcePolicies{
				Function: sdk.WorkloadoptimizationV1ResourcePoliciesFunctionMAX,
				Overhead: 0.1,
				Constraints: &sdk.WorkloadoptimizationV1ConstraintsV2{
					Min: &sdk.WorkloadoptimizationV1ConstraintsV2Strategy{
						Constant: &sdk.WorkloadoptimizationV1ConstraintsV2Constant{Value: 0.01},
					},
					Max: &sdk.WorkloadoptimizationV1ConstraintsV2Strategy{
						PercentageOfOriginal: &sdk.WorkloadoptimizationV1ConstraintsV2PercentageOfOriginal{Value: 200.0},
					},
				},
				Min: lo.ToPtr(0.01),
				Max: lo.ToPtr(4096.0),
			},
			expected: []map[string]any{
				{
					"function": sdk.WorkloadoptimizationV1ResourcePoliciesFunctionMAX,
					"args":     []string(nil),
					"overhead": 0.1,
					"min":      (*float64)(nil),
					"max":      (*float64)(nil),
					"constraints": []map[string]any{
						{
							"min": []map[string]any{
								{"constant": 0.01},
							},
							"max": []map[string]any{
								{"percentage_of_original": 200.0},
							},
						},
					},
				},
			},
		},
		"should map neither constraints nor min/max when both are nil": {
			previousCfg: map[string]any{},
			policies: sdk.WorkloadoptimizationV1ResourcePolicies{
				Function: sdk.WorkloadoptimizationV1ResourcePoliciesFunctionMAX,
				Overhead: 0.1,
			},
			expected: []map[string]any{
				{
					"function": sdk.WorkloadoptimizationV1ResourcePoliciesFunctionMAX,
					"args":     []string(nil),
					"overhead": 0.1,
					"min":      (*float64)(nil),
					"max":      (*float64)(nil),
				},
			},
		},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			r := require.New(t)
			result := toWorkloadScalingPoliciesMap(tt.previousCfg, tt.policies)
			r.Equal(tt.expected, result)
		})
	}
}

func Test_rawConfigHasField(t *testing.T) {
	// Build test data objects once
	objWithOnlyMemory := cty.ObjectVal(map[string]cty.Value{
		"memory": cty.ListVal([]cty.Value{
			cty.ObjectVal(map[string]cty.Value{
				"function": cty.StringVal("MAX"),
			}),
		}),
	})

	objWithEmptyCPUList := cty.ObjectVal(map[string]cty.Value{
		"cpu": cty.ListValEmpty(cty.EmptyObject),
	})

	objWithEmptyConstraints := cty.ObjectVal(map[string]cty.Value{
		"cpu": cty.ListVal([]cty.Value{
			cty.ObjectVal(map[string]cty.Value{
				"constraints": cty.ListValEmpty(cty.EmptyObject),
			}),
		}),
	})

	objWithCPUConstraints := cty.ObjectVal(map[string]cty.Value{
		"cpu": cty.ListVal([]cty.Value{
			cty.ObjectVal(map[string]cty.Value{
				"constraints": cty.ListVal([]cty.Value{
					cty.ObjectVal(map[string]cty.Value{
						"max": cty.ListVal([]cty.Value{
							cty.ObjectVal(map[string]cty.Value{"constant": cty.NumberFloatVal(15)}),
						}),
					}),
				}),
			}),
		}),
	})

	objWithLegacyMin := cty.ObjectVal(map[string]cty.Value{
		"cpu": cty.ListVal([]cty.Value{
			cty.ObjectVal(map[string]cty.Value{
				"min": cty.NumberFloatVal(0.5),
			}),
		}),
	})

	objWithNullMin := cty.ObjectVal(map[string]cty.Value{
		"cpu": cty.ListVal([]cty.Value{
			cty.ObjectVal(map[string]cty.Value{
				"min": cty.NilVal,
			}),
		}),
	})

	objWithConstraintsMin := cty.ObjectVal(map[string]cty.Value{
		"cpu": cty.ListVal([]cty.Value{
			cty.ObjectVal(map[string]cty.Value{
				"constraints": cty.ListVal([]cty.Value{
					cty.ObjectVal(map[string]cty.Value{
						"min": cty.ListVal([]cty.Value{
							cty.ObjectVal(map[string]cty.Value{
								"constant": cty.NumberFloatVal(0.1),
							}),
						}),
					}),
				}),
			}),
		}),
	})

	objWithConstraintsNoMin := cty.ObjectVal(map[string]cty.Value{
		"cpu": cty.ListVal([]cty.Value{
			cty.ObjectVal(map[string]cty.Value{
				"constraints": cty.ListVal([]cty.Value{
					cty.ObjectVal(map[string]cty.Value{
						"max": cty.ListVal([]cty.Value{
							cty.ObjectVal(map[string]cty.Value{
								"constant": cty.NumberFloatVal(15),
							}),
						}),
					}),
				}),
			}),
		}),
	})

	tests := []struct {
		name      string
		rawConfig cty.Value
		path      []string
		want      bool
	}{
		{
			name:      "should return false when raw config is null",
			rawConfig: cty.NilVal,
			path:      []string{"cpu", "constraints"},
			want:      false,
		},
		{
			name:      "should return false when resource is absent",
			rawConfig: objWithOnlyMemory,
			path:      []string{"cpu", "constraints"},
			want:      false,
		},
		{
			name:      "should return false when resource list is empty",
			rawConfig: objWithEmptyCPUList,
			path:      []string{"cpu", "constraints"},
			want:      false,
		},
		{
			name:      "should return true when constraints block is present",
			rawConfig: objWithCPUConstraints,
			path:      []string{"cpu", "constraints"},
			want:      true,
		},
		{
			name:      "should return false when constraints list is empty",
			rawConfig: objWithEmptyConstraints,
			path:      []string{"cpu", "constraints"},
			want:      false,
		},
		{
			name:      "should return true when legacy min is present",
			rawConfig: objWithLegacyMin,
			path:      []string{"cpu", "min"},
			want:      true,
		},
		{
			name:      "should return false when field is null",
			rawConfig: objWithNullMin,
			path:      []string{"cpu", "min"},
			want:      false,
		},
		{
			name:      "should return true when nested min in constraints is present",
			rawConfig: objWithConstraintsMin,
			path:      []string{"cpu", "constraints", "min"},
			want:      true,
		},
		{
			name:      "should return false when nested min in constraints is absent",
			rawConfig: objWithConstraintsNoMin,
			path:      []string{"cpu", "constraints", "min"},
			want:      false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := require.New(t)
			r.Equal(tt.want, rawConfigHasField(tt.rawConfig, tt.path...))
		})
	}
}

func Test_workloadScalingPolicyResourceLimitSchema_acceptsMaintainRatio(t *testing.T) {
	r := require.New(t)
	limitSchema := workloadScalingPolicyResourceLimitSchema().Schema[FieldLimitStrategyType]
	r.NotNil(limitSchema.ValidateDiagFunc)

	for _, tc := range []struct {
		name  string
		value string
		valid bool
	}{
		{"MULTIPLIER is valid", "MULTIPLIER", true},
		{"KEEP_LIMITS is valid", "KEEP_LIMITS", true},
		{"NO_LIMIT is valid", "NO_LIMIT", true},
		{"MAINTAIN_RATIO is valid", "MAINTAIN_RATIO", true},
		{"invalid value rejected", "UNKNOWN_TYPE", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			diags := limitSchema.ValidateDiagFunc(tc.value, nil)
			if tc.valid {
				r.Empty(diags, `expected %q to be accepted`, tc.value)
			} else {
				r.NotEmpty(diags, `expected %q to be rejected`, tc.value)
			}
		})
	}
}
