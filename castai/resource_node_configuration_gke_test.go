package castai

import (
	"context"
	"fmt"
	"os"
	"testing"

	"github.com/hashicorp/go-cty/cty"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/acctest"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	"github.com/hashicorp/terraform-plugin-sdk/v2/terraform"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/stretchr/testify/require"

	"github.com/castai/terraform-provider-castai/castai/sdk"
)

const (
	// acceptanceTestClusterSubnetworkName points to the subnet that the acceptance test cluster uses.
	// Actual value (should) be managed by our IaC repository and could be shared with other clusters as well.
	acceptanceTestClusterSubnetworkName = "ext-prov-e2e-shared-ip-range-nodes"
)

func TestAccGKE_ResourceNodeConfiguration(t *testing.T) {
	rName := fmt.Sprintf("%v-node-cfg-%v", ResourcePrefix, acctest.RandString(8))
	resourceName := "castai_node_configuration.test"
	clusterName := "tf-core-acc-20230723"
	projectID := os.Getenv("GOOGLE_PROJECT_ID")

	resource.ParallelTest(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			if os.Getenv("CASTAI_GCP_CREDENTIALS") == "" {
				t.Skipf("missing required env var: CASTAI_GCP_CREDENTIALS")
			}
		},
		ProviderFactories: providerFactories,
		CheckDestroy:      testAccCheckNodeConfigurationDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccGKENodeConfigurationConfig(rName, clusterName, projectID),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(resourceName, "name", rName),
					resource.TestCheckResourceAttr(resourceName, "disk_cpu_ratio", "35"),
					resource.TestCheckResourceAttr(resourceName, "drain_timeout_sec", "10"),
					resource.TestCheckResourceAttr(resourceName, "min_disk_size", "122"),
					resource.TestCheckResourceAttr(resourceName, "aks.#", "0"),
					resource.TestCheckResourceAttr(resourceName, "eks.#", "0"),
					resource.TestCheckResourceAttr(resourceName, "kops.#", "0"),
					resource.TestCheckResourceAttr(resourceName, "gke.0.max_pods_per_node", "31"),
					resource.TestCheckResourceAttr(resourceName, "gke.0.max_pods_per_node_formula", ""),
					resource.TestCheckResourceAttr(resourceName, "gke.0.disk_type", "hyperdisk-balanced"),
					resource.TestCheckResourceAttr(resourceName, "gke.0.provisioned_iops", "4000"),
					resource.TestCheckResourceAttr(resourceName, "gke.0.provisioned_throughput", "200"),
					resource.TestCheckResourceAttr(resourceName, "gke.0.secure_boot", "true"),
					resource.TestCheckResourceAttr(resourceName, "gke.0.network_tags.0", "ab"),
					resource.TestCheckResourceAttr(resourceName, "gke.0.network_tags.1", "bc"),
					resource.TestCheckResourceAttr(resourceName, "gke.0.zones.#", "0"),
					resource.TestCheckResourceAttr(resourceName, "gke.0.secondary_boot_disks.#", "1"),
					resource.TestCheckResourceAttr(resourceName, "gke.0.secondary_boot_disks.0.disk_image", fmt.Sprintf("projects/%s/global/images/ep-e2e-2dary-images-cache", projectID)),
					resource.TestCheckResourceAttr(resourceName, "gke.0.secondary_boot_disks.0.mode", "CONTAINER_IMAGE_CACHE"),
					resource.TestCheckResourceAttr(resourceName, "gke.0.on_host_maintenance", "MIGRATE"),
				),
			},
			{
				Config: testAccGKENodeConfigurationConfigWithoutMaxPods(rName, clusterName, projectID),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(resourceName, "name", rName),
					resource.TestCheckResourceAttr(resourceName, "disk_cpu_ratio", "35"),
					resource.TestCheckResourceAttr(resourceName, "drain_timeout_sec", "10"),
					resource.TestCheckResourceAttr(resourceName, "min_disk_size", "122"),
					resource.TestCheckResourceAttr(resourceName, "aks.#", "0"),
					resource.TestCheckResourceAttr(resourceName, "eks.#", "0"),
					resource.TestCheckResourceAttr(resourceName, "kops.#", "0"),
					resource.TestCheckResourceAttr(resourceName, "gke.0.max_pods_per_node", "110"),
					resource.TestCheckResourceAttr(resourceName, "gke.0.max_pods_per_node_formula", ""),
					resource.TestCheckResourceAttr(resourceName, "gke.0.disk_type", ""),
					resource.TestCheckResourceAttr(resourceName, "gke.0.provisioned_iops", "4000"),
					resource.TestCheckResourceAttr(resourceName, "gke.0.provisioned_throughput", "200"),
					resource.TestCheckResourceAttr(resourceName, "gke.0.network_tags.0", "ab"),
					resource.TestCheckResourceAttr(resourceName, "gke.0.network_tags.1", "bc"),
					resource.TestCheckResourceAttr(resourceName, "gke.0.zones.#", "0"),
					resource.TestCheckResourceAttr(resourceName, "gke.0.secondary_boot_disks.#", "0"),
					resource.TestCheckResourceAttr(resourceName, "gke.0.on_host_maintenance", "MIGRATE"),
				),
			},
			{
				Config: testAccGKENodeConfigurationConfigWithMaxPodsFormula(rName, clusterName, projectID),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(resourceName, "name", rName),
					resource.TestCheckResourceAttr(resourceName, "disk_cpu_ratio", "35"),
					resource.TestCheckResourceAttr(resourceName, "drain_timeout_sec", "10"),
					resource.TestCheckResourceAttr(resourceName, "min_disk_size", "122"),
					resource.TestCheckResourceAttr(resourceName, "aks.#", "0"),
					resource.TestCheckResourceAttr(resourceName, "eks.#", "0"),
					resource.TestCheckResourceAttr(resourceName, "kops.#", "0"),
					resource.TestCheckResourceAttr(resourceName, "gke.0.max_pods_per_node", "0"),
					resource.TestCheckResourceAttr(resourceName, "gke.0.max_pods_per_node_formula", "NUM_CPU"),
					resource.TestCheckResourceAttr(resourceName, "gke.0.disk_type", "pd-balanced"),
					resource.TestCheckResourceAttr(resourceName, "gke.0.network_tags.0", "ab"),
					resource.TestCheckResourceAttr(resourceName, "gke.0.network_tags.1", "bc"),
					resource.TestCheckResourceAttr(resourceName, "gke.0.zones.#", "0"),
					resource.TestCheckResourceAttr(resourceName, "gke.0.on_host_maintenance", "MIGRATE"),
				),
			},
			{
				Config: testAccGKENodeConfigurationUpdated(rName, clusterName, projectID),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(resourceName, "name", rName),
					resource.TestCheckResourceAttr(resourceName, "disk_cpu_ratio", "0"),
					resource.TestCheckResourceAttr(resourceName, "min_disk_size", "121"),
					resource.TestCheckResourceAttr(resourceName, "eks.#", "0"),
					resource.TestCheckResourceAttr(resourceName, "kops.#", "0"),
					resource.TestCheckResourceAttr(resourceName, "gke.0.max_pods_per_node", "32"),
					resource.TestCheckResourceAttr(resourceName, "gke.0.max_pods_per_node_formula", ""),
					resource.TestCheckResourceAttr(resourceName, "gke.0.disk_type", "pd-ssd"),
					resource.TestCheckResourceAttr(resourceName, "gke.0.network_tags.0", "bb"),
					resource.TestCheckResourceAttr(resourceName, "gke.0.network_tags.1", "dd"),
					resource.TestCheckResourceAttr(resourceName, "gke.0.zones.0", "us-central1-c"),
					resource.TestCheckResourceAttr(resourceName, "gke.0.use_ephemeral_storage_local_ssd", "true"),
					resource.TestCheckResourceAttr(resourceName, "gke.0.secure_boot", "false"),
					resource.TestCheckResourceAttr(resourceName, "gke.0.secondary_boot_disks.#", "1"),
					resource.TestCheckResourceAttr(resourceName, "gke.0.secondary_boot_disks.0.disk_image", fmt.Sprintf("projects/%s/global/images/ep-e2e-2dary-images-cache", projectID)),
					resource.TestCheckResourceAttr(resourceName, "gke.0.secondary_boot_disks.0.mode", "MODE_UNSPECIFIED"),
					resource.TestCheckResourceAttr(resourceName, "gke.0.loadbalancers.0.target_backend_pools.0.name", "tg-1"),
					resource.TestCheckResourceAttr(resourceName, "gke.0.loadbalancers.0.unmanaged_instance_groups.0.name", "ig-1"),
					resource.TestCheckResourceAttr(resourceName, "gke.0.loadbalancers.0.unmanaged_instance_groups.0.zone", "us-central1-c"),
					resource.TestCheckResourceAttr(resourceName, "gke.0.loadbalancers.0.unmanaged_instance_groups.1.name", "ig-2"),
					resource.TestCheckResourceAttr(resourceName, "gke.0.loadbalancers.0.unmanaged_instance_groups.1.zone", "us-central1-b"),
					resource.TestCheckResourceAttr(resourceName, "gke.0.loadbalancers.1.target_backend_pools.0.name", "tg-2"),
				),
			},
		},
	})
}

func testAccGKENodeConfigurationConfig(rName, clusterName, projectID string) string {
	gkeParams := fmt.Sprintf(`
		max_pods_per_node = 31
		network_tags = ["ab", "bc"]
		disk_type = "hyperdisk-balanced"
		provisioned_iops = 4000
		provisioned_throughput = 200
		secure_boot = true
		on_host_maintenance = "MIGRATE"
		secondary_boot_disks {
			disk_image = "projects/%[1]s/global/images/ep-e2e-2dary-images-cache"
			mode = "CONTAINER_IMAGE_CACHE"
		}
	`, projectID)
	return testAccGKENodeConfigurationConfigWithGKEConfig(rName, clusterName, projectID, gkeParams)
}

func testAccGKENodeConfigurationConfigWithoutMaxPods(rName, clusterName, projectID string) string {
	// disk_type is intentionally left unset: the service resolves the boot disk type at
	// provisioning time and the provisioned values are echoed back on read. This
	// exercises the non-hyperdisk resolved-type path (values ignored, no drift).
	const gkeParams = `
		network_tags = ["ab", "bc"]
		provisioned_iops = 4000
		provisioned_throughput = 200
		on_host_maintenance = "MIGRATE"
	`
	return testAccGKENodeConfigurationConfigWithGKEConfig(rName, clusterName, projectID, gkeParams)
}

func testAccGKENodeConfigurationConfigWithMaxPodsFormula(rName, clusterName, projectID string) string {
	const gkeParams = `
		max_pods_per_node_formula = "NUM_CPU"
		network_tags = ["ab", "bc"]
		disk_type = "pd-balanced"
		on_host_maintenance = "MIGRATE"
	`
	return testAccGKENodeConfigurationConfigWithGKEConfig(rName, clusterName, projectID, gkeParams)
}

func testAccGKENodeConfigurationConfigWithGKEConfig(rName, clusterName, projectID, gkeParams string) string {
	return ConfigCompose(testAccGKEClusterConfig(rName, clusterName, projectID), fmt.Sprintf(`
resource "castai_node_configuration" "test" {
  name   		    = %[1]q
  cluster_id        = castai_gke_cluster.test.id
  disk_cpu_ratio    = 35
  drain_timeout_sec = 10
  min_disk_size     = 122
  subnets   	    = [local.subnet_id]
  tags = {
    env = "development"
  }
  gke {
		%s
  }
}
`, rName, gkeParams))
}

func testAccGKENodeConfigurationUpdated(rName, clusterName, projectID string) string {
	return ConfigCompose(testAccGKEClusterConfig(rName, clusterName, projectID), fmt.Sprintf(`
resource "castai_node_configuration" "test" {
  name   		    = %[1]q
  cluster_id        = castai_gke_cluster.test.id
  disk_cpu_ratio    = 0
  min_disk_size     = 121
  subnets   	    = [local.subnet_id]
  tags = {
    env = "development"
  }
  gke {
	max_pods_per_node = 32
    network_tags = ["bb", "dd"]
    disk_type = "pd-ssd"
    zones = ["us-central1-c"]
    use_ephemeral_storage_local_ssd = true
    secure_boot = false
	secondary_boot_disks {
		disk_image = "projects/%[2]s/global/images/ep-e2e-2dary-images-cache"
		mode = "MODE_UNSPECIFIED"
	}
	loadbalancers {
		target_backend_pools {
			name = "tg-1"
		}
		unmanaged_instance_groups {
			name = "ig-1"
			zone = "us-central1-c"
     	}
		unmanaged_instance_groups {
			name = "ig-2"
			zone = "us-central1-b"
     	}
	}
	loadbalancers {
		target_backend_pools {
			name = "tg-2"
		}
  	}
  }
}
`, rName, projectID))
}
func testAccGKEClusterConfig(rName string, clusterName string, projectID string) string {
	castaiCreds := os.Getenv("CASTAI_GCP_CREDENTIALS")
	return ConfigCompose(testAccGCPConfig(rName, clusterName, projectID), fmt.Sprintf(`
resource "castai_gke_cluster" "test" {
  project_id       = %[1]q
  location         = "us-central1-c"
  name             = %[2]q
  credentials_json = %[3]q
}

`, projectID, clusterName, castaiCreds))
}

// CAST AI SA, custom role and bindings are pre-created by IaC
// e2e-core/gke-tf-acc.tf.
func testAccGCPConfig(_ string, clusterName, projectID string) string {

	return fmt.Sprintf(`

locals {
  cluster_name = %[1]q
  subnet_id = "projects/%[2]s/regions/us-central1/subnetworks/%[3]s"
}

`, clusterName, projectID, acceptanceTestClusterSubnetworkName)
}

func TestGKEConfigProvisionedIopsThroughput(t *testing.T) {
	cfg := toGKEConfig(map[string]interface{}{
		"provisioned_iops":       4000,
		"provisioned_throughput": 200,
	})
	require.NotNil(t, cfg.ProvisionedIops)
	require.NotNil(t, cfg.ProvisionedThroughput)
	require.Equal(t, int64(4000), *cfg.ProvisionedIops)
	require.Equal(t, int64(200), *cfg.ProvisionedThroughput)

	flat := flattenGKEConfig(cfg)
	require.Equal(t, int64(4000), flat[0]["provisioned_iops"])
	require.Equal(t, int64(200), flat[0]["provisioned_throughput"])
}

func TestGKEConfigProvisionedIopsThroughputEmpty(t *testing.T) {
	cfg := toGKEConfig(map[string]interface{}{})
	require.Nil(t, cfg.ProvisionedIops)
	require.Nil(t, cfg.ProvisionedThroughput)

	flat := flattenGKEConfig(&sdk.NodeconfigV1GKEConfig{})
	require.NotContains(t, flat[0], "provisioned_iops")
	require.NotContains(t, flat[0], "provisioned_throughput")
}

func TestGKEConfigSecureBoot(t *testing.T) {
	for _, enabled := range []bool{true, false} {
		cfg := toGKEConfig(map[string]any{"secure_boot": enabled})
		require.NotNil(t, cfg.SecureBoot)
		require.Equal(t, enabled, *cfg.SecureBoot)

		flat := flattenGKEConfig(cfg)
		require.Equal(t, enabled, flat[0]["secure_boot"])
	}
}

func TestGKEConfigSecureBootEmpty(t *testing.T) {
	cfg := toGKEConfig(map[string]any{})
	require.Nil(t, cfg.SecureBoot)

	flat := flattenGKEConfig(&sdk.NodeconfigV1GKEConfig{})
	require.NotContains(t, flat[0], "secure_boot")
}

func TestValidateGKEProvisionedDiskType(t *testing.T) {
	tests := []struct {
		name      string
		diskType  string
		wantError bool
	}{
		{name: "hyperdisk-balanced accepted", diskType: gkeDiskTypeHyperdiskBalanced, wantError: false},
		{name: "other disk type rejected", diskType: "pd-balanced", wantError: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateGKEProvisionedDiskType(tt.diskType)
			require.Equal(t, tt.wantError, err != nil)
		})
	}
}

func TestValidateGKEProvisionedDiskCoupling(t *testing.T) {
	tests := []struct {
		name             string
		iops, throughput int
		wantError        bool
	}{
		{name: "valid mid range", iops: 4000, throughput: 200, wantError: false},
		{name: "at coupling upper bound", iops: 4000, throughput: 1000, wantError: false},
		{name: "above coupling upper bound rejected", iops: 4000, throughput: 1001, wantError: true},
		{name: "at coupling lower bound", iops: 160000, throughput: 625, wantError: false},
		{name: "below coupling lower bound rejected", iops: 160000, throughput: 624, wantError: true},
		{name: "at GCP max throughput", iops: 160000, throughput: 2400, wantError: false},
		{name: "above GCP max throughput rejected", iops: 160000, throughput: 2401, wantError: true},
		{name: "iops at GCP min", iops: 3000, throughput: 750, wantError: false},
		{name: "iops at GCP min above max rejected", iops: 3000, throughput: 751, wantError: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateGKEProvisionedDiskCoupling(tt.iops, tt.throughput)
			require.Equal(t, tt.wantError, err != nil)
		})
	}
}

func TestGKEConfigSecondaryBootDisksMapping(t *testing.T) {
	tests := []struct {
		name     string
		give     []interface{}
		wantSend *[]sdk.NodeconfigV1SecondaryBootDisk
		want     []map[string]interface{}
	}{
		{
			name: "omitted mode is sent as MODE_UNSPECIFIED and reads back drift free",
			give: []interface{}{
				map[string]interface{}{"disk_image": "projects/p/global/images/img", "mode": ""},
			},
			wantSend: &[]sdk.NodeconfigV1SecondaryBootDisk{
				{
					DiskImage: toPtr("projects/p/global/images/img"),
					Mode:      toPtr(sdk.NodeconfigV1SecondaryBootDiskModeMODEUNSPECIFIED),
				},
			},
			want: []map[string]interface{}{
				{"disk_image": "projects/p/global/images/img", "mode": "MODE_UNSPECIFIED"},
			},
		},
		{
			name: "explicit MODE_UNSPECIFIED stays drift free",
			give: []interface{}{
				map[string]interface{}{"disk_image": "global/images/img", "mode": "MODE_UNSPECIFIED"},
			},
			wantSend: &[]sdk.NodeconfigV1SecondaryBootDisk{
				{
					DiskImage: toPtr("global/images/img"),
					Mode:      toPtr(sdk.NodeconfigV1SecondaryBootDiskModeMODEUNSPECIFIED),
				},
			},
			want: []map[string]interface{}{
				{"disk_image": "global/images/img", "mode": "MODE_UNSPECIFIED"},
			},
		},
		{
			name: "CONTAINER_IMAGE_CACHE round trips",
			give: []interface{}{
				map[string]interface{}{"disk_image": "global/images/img", "mode": "CONTAINER_IMAGE_CACHE"},
			},
			wantSend: &[]sdk.NodeconfigV1SecondaryBootDisk{
				{
					DiskImage: toPtr("global/images/img"),
					Mode:      toPtr(sdk.NodeconfigV1SecondaryBootDiskModeCONTAINERIMAGECACHE),
				},
			},
			want: []map[string]interface{}{
				{"disk_image": "global/images/img", "mode": "CONTAINER_IMAGE_CACHE"},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := toGKEConfig(map[string]interface{}{"secondary_boot_disks": tt.give})
			require.Equal(t, tt.wantSend, cfg.SecondaryBootDisks)

			flat := flattenGKEConfig(&sdk.NodeconfigV1GKEConfig{SecondaryBootDisks: cfg.SecondaryBootDisks})
			require.Equal(t, tt.want, flat[0]["secondary_boot_disks"])
		})
	}
}

func TestGKEConfigSecondaryBootDisksEmpty(t *testing.T) {
	cfg := toGKEConfig(map[string]interface{}{"secondary_boot_disks": []interface{}{}})
	require.Nil(t, cfg.SecondaryBootDisks)

	flat := flattenGKEConfig(&sdk.NodeconfigV1GKEConfig{SecondaryBootDisks: &[]sdk.NodeconfigV1SecondaryBootDisk{}})
	require.NotContains(t, flat[0], "secondary_boot_disks")
}

func TestGKEConfigDiskTypeAllowsHyperdiskBalanced(t *testing.T) {
	diskTypeSchema := resourceNodeConfiguration().Schema[FieldNodeConfigurationGKE].
		Elem.(*schema.Resource).Schema["disk_type"]

	tests := []struct {
		name      string
		give      string
		wantError bool
	}{
		{name: "hyperdisk-balanced accepted", give: "hyperdisk-balanced", wantError: false},
		{name: "pd-balanced accepted", give: "pd-balanced", wantError: false},
		{name: "unsupported type rejected", give: "hyperdisk-throughput", wantError: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			diags := diskTypeSchema.ValidateDiagFunc(tt.give, cty.Path{})
			require.Equal(t, tt.wantError, diags.HasError())
		})
	}
}

func TestGKEConfigSecondaryBootDisksDiskImageValidation(t *testing.T) {
	diskImageSchema := resourceNodeConfiguration().Schema[FieldNodeConfigurationGKE].
		Elem.(*schema.Resource).Schema["secondary_boot_disks"].
		Elem.(*schema.Resource).Schema["disk_image"]

	tests := []struct {
		name      string
		give      string
		wantError bool
	}{
		{name: "same project shorthand", give: "global/images/img", wantError: false},
		{name: "fully qualified", give: "projects/my-project/global/images/img", wantError: false},
		{name: "image family form rejected", give: "global/images/family/img", wantError: true},
		{name: "missing global scope rejected", give: "projects/my-project/images/img", wantError: true},
		{name: "bare image name rejected", give: "img", wantError: true},
		{name: "empty rejected", give: "", wantError: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			diags := diskImageSchema.ValidateDiagFunc(tt.give, cty.Path{})
			require.Equal(t, tt.wantError, diags.HasError())
		})
	}
}

func TestCustomizeNodeConfigurationDiffGKEBlock(t *testing.T) {
	tests := []struct {
		name    string
		giveGKE interface{}
		wantMax string
	}{
		{name: "empty gke block defaults max pods", giveGKE: []interface{}{map[string]interface{}{}}, wantMax: "110"},
		{name: "nil gke element defaults max pods", giveGKE: []interface{}{nil}, wantMax: "110"},
		{name: "unset max pods with other fields defaults", giveGKE: []interface{}{map[string]interface{}{"disk_type": "pd-balanced"}}, wantMax: "110"},
		{name: "explicit max pods preserved", giveGKE: []interface{}{map[string]interface{}{"max_pods_per_node": 31}}, wantMax: "31"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := require.New(t)
			cfg := terraform.NewResourceConfigRaw(map[string]interface{}{
				"cluster_id": "cluster-id",
				"name":       "test",
				"subnets":    []interface{}{"subnet-1"},
				"gke":        tt.giveGKE,
			})
			diff, err := resourceNodeConfiguration().SimpleDiff(context.Background(), &terraform.InstanceState{}, cfg, nil)
			r.NoError(err)
			r.NotNil(diff)
			r.Equal(tt.wantMax, diff.Attributes["gke.0.max_pods_per_node"].New)
		})
	}
}
