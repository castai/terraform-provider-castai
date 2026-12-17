package castai

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/go-cty/cty"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/acctest"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/stretchr/testify/require"

	"github.com/castai/terraform-provider-castai/castai/sdk"
	"github.com/samber/lo"
)

func TestAccEKS_ResourceNodeConfiguration(t *testing.T) {
	rName := fmt.Sprintf("%v-node-config-%v", ResourcePrefix, acctest.RandString(8))
	resourceName := "castai_node_configuration.test"
	clusterName, _ := lo.Coalesce(os.Getenv("CLUSTER_NAME"), "core-tf-acc-21-08-2025")

	resource.Test(t, resource.TestCase{
		PreCheck:          func() { testAccPreCheck(t) },
		ProviderFactories: providerFactories,
		CheckDestroy:      testAccCheckNodeConfigurationDestroy,
		Steps: []resource.TestStep{
			{
				Config: testAccEKSNodeConfigurationConfig(rName, clusterName),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(resourceName, "name", rName),
					resource.TestCheckResourceAttr(resourceName, "disk_cpu_ratio", "35"),
					resource.TestCheckResourceAttr(resourceName, "min_disk_size", "122"),
					resource.TestCheckResourceAttr(resourceName, "image", ""),
					resource.TestCheckResourceAttr(resourceName, "ssh_public_key", ""),
					resource.TestCheckResourceAttr(resourceName, "init_script", "IyEvYmluL2Jhc2gKZWNobyAiaGVsbG8iCg=="),
					resource.TestCheckResourceAttr(resourceName, "container_runtime", "DOCKERD"),
					resource.TestCheckResourceAttr(resourceName, "docker_config", "{\"insecure-registries\":[\"registry.com:5000\"],\"max-concurrent-downloads\":10}"),
					resource.TestCheckResourceAttr(resourceName, "kubelet_config", "{\"registryBurst\":20,\"registryPullQPS\":10}"),
					resource.TestCheckResourceAttr(resourceName, "subnets.#", "3"),
					resource.TestCheckResourceAttr(resourceName, "tags.%", "1"),
					resource.TestCheckResourceAttr(resourceName, "tags.env", "development"),
					resource.TestCheckResourceAttrSet(resourceName, "eks.0.instance_profile_arn"),
					resource.TestCheckResourceAttr(resourceName, "eks.0.dns_cluster_ip", "10.100.0.10"),
					resource.TestCheckResourceAttr(resourceName, "eks.0.security_groups.#", "1"),
					resource.TestCheckResourceAttr(resourceName, "eks.0.key_pair_id", ""),
					resource.TestCheckResourceAttr(resourceName, "eks.0.volume_type", "gp3"),
					resource.TestCheckResourceAttr(resourceName, "eks.0.volume_iops", "3100"),
					resource.TestCheckResourceAttr(resourceName, "eks.0.volume_throughput", "131"),
					resource.TestCheckResourceAttr(resourceName, "eks.0.imds_v1", "true"),
					resource.TestCheckResourceAttr(resourceName, "eks.0.imds_hop_limit", "3"),
					resource.TestCheckResourceAttr(resourceName, "eks.0.volume_kms_key_arn", "arn:aws:kms:us-east-1:123456789012:key/1234abcd-12ab-34cd-56ef-1234567890ab"),
					resource.TestCheckResourceAttr(resourceName, "eks.0.target_group.#", "1"),
					resource.TestCheckResourceAttr(resourceName, "eks.0.max_pods_per_node_formula", "NUM_IP_PER_PREFIX-NUM_MAX_NET_INTERFACES"),
					resource.TestCheckResourceAttr(resourceName, "eks.0.ips_per_prefix", "4"),
					resource.TestCheckResourceAttr(resourceName, "eks.0.eks_image_family", "al2023"),
					resource.TestCheckResourceAttr(resourceName, "eks.0.target_group.0.arn", "arn:aws:test"),
					resource.TestCheckResourceAttr(resourceName, "aks.#", "0"),
					resource.TestCheckResourceAttr(resourceName, "kops.#", "0"),
					resource.TestCheckResourceAttr(resourceName, "gke.#", "0"),
					resource.TestCheckResourceAttr(resourceName, "eks.0.node_group_arn", "arn:aws:iam::000000000000:role/aws_node_group"),
					resource.TestCheckResourceAttr(resourceName, "eks.0.threads_per_cpu", "1"),
					resource.TestCheckResourceAttr(resourceName, "eks.0.local_storage.#", "1"),
					resource.TestCheckResourceAttr(resourceName, "eks.0.local_storage.0.cast.#", "1"),
					resource.TestCheckResourceAttr(resourceName, "eks.0.local_storage.0.cast.0.device_role", "DEVICE_ROLE_EPHEMERAL"),
					resource.TestCheckResourceAttr(resourceName, "eks.0.local_storage.0.cast.0.pooling_mode", "POOLING_MODE_RAID0"),
					resource.TestCheckResourceAttr(resourceName, "eks.0.local_storage.0.customer.#", "0"),
					resource.TestCheckResourceAttr(resourceName, "eks.0.nested_virtualisation", "enabled"),
				),
			},
			{
				ResourceName: resourceName,
				ImportStateIdFunc: func(s *terraform.State) (string, error) {
					clusterID := s.RootModule().Resources["castai_eks_cluster.test"].Primary.ID
					return fmt.Sprintf("%v/%v", clusterID, rName), nil
				},
				ImportState:       true,
				ImportStateVerify: true,
			},
			{
				Config: testAccEKSNodeConfigurationUpdated(rName, clusterName),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(resourceName, "disk_cpu_ratio", "0"),
					resource.TestCheckResourceAttr(resourceName, "drain_timeout_sec", "120"),
					resource.TestCheckResourceAttr(resourceName, "min_disk_size", "100"),
					resource.TestCheckResourceAttr(resourceName, "image", "amazon-eks-node-al2023-x86_64-standard-1.36-v20260810"),
					resource.TestCheckResourceAttr(resourceName, "init_script", ""),
					resource.TestCheckResourceAttr(resourceName, "container_runtime", "CONTAINERD"),
					resource.TestCheckResourceAttr(resourceName, "docker_config", ""),
					resource.TestCheckResourceAttr(resourceName, "kubelet_config", "{\"eventRecordQPS\":10}"),
					resource.TestCheckResourceAttr(resourceName, "tags.%", "0"),
					resource.TestCheckResourceAttr(resourceName, "eks.0.dns_cluster_ip", ""),
					resource.TestCheckResourceAttr(resourceName, "eks.0.security_groups.#", "1"),
					resource.TestCheckResourceAttr(resourceName, "eks.0.volume_throughput", "130"),
					resource.TestCheckResourceAttr(resourceName, "eks.0.max_pods_per_node_formula", "NUM_IP_PER_PREFIX+NUM_MAX_NET_INTERFACES"),
					resource.TestCheckResourceAttr(resourceName, "eks.0.ips_per_prefix", "3"),
					resource.TestCheckResourceAttr(resourceName, "eks.0.eks_image_family", "al2023"),
					resource.TestCheckResourceAttr(resourceName, "eks.0.target_group.#", "1"),
					resource.TestCheckResourceAttr(resourceName, "eks.0.target_group.0.arn", "arn:aws:test2"),
					resource.TestCheckResourceAttr(resourceName, "eks.0.target_group.0.port", "80"),
					resource.TestCheckResourceAttr(resourceName, "eks.0.local_storage.#", "1"),
					resource.TestCheckResourceAttr(resourceName, "eks.0.local_storage.0.cast.#", "0"),
					resource.TestCheckResourceAttr(resourceName, "eks.0.local_storage.0.customer.#", "1"),
					resource.TestCheckResourceAttr(resourceName, "eks.0.local_storage.0.customer.0.ephemeral_storage_percent", "75"),
					resource.TestCheckResourceAttr(resourceName, "eks.0.local_storage.0.customer.0.reserved_gib", "20"),
					resource.TestCheckResourceAttr(resourceName, "eks.0.local_storage.0.customer.0.description", "customer-managed NVMe"),
				),
			},
		},
		ExternalProviders: map[string]resource.ExternalProvider{
			"aws": {
				Source:            "hashicorp/aws",
				VersionConstraint: "~> 4.0",
			},
		},
	})
}

func testAccEKSNodeConfigurationConfig(rName, clusterName string) string {
	return ConfigCompose(testAccEKSClusterConfig(rName, clusterName), fmt.Sprintf(`
variable "init_script" {
  type = string
  default = <<EOF
#!/bin/bash
echo "hello"
EOF
}

resource "castai_node_configuration" "test" {
  name   		    = %[1]q
  cluster_id        = castai_eks_cluster.test.id
  disk_cpu_ratio    = 35
  min_disk_size     = 122
  subnets   	    = data.aws_eks_cluster.core.vpc_config[0].subnet_ids
  init_script       = base64encode(var.init_script)
  docker_config     = jsonencode({
    "insecure-registries"      = ["registry.com:5000"],
    "max-concurrent-downloads" = 10
  })
  kubelet_config     = jsonencode({
	"registryBurst": 20,
	"registryPullQPS": 10
  })
  container_runtime = "dockerd"
  tags = {
    env = "development"
  }
  eks {
	  instance_profile_arn = aws_iam_instance_profile.test.arn
    node_group_arn = "arn:aws:iam::000000000000:role/aws_node_group"
    dns_cluster_ip       = "10.100.0.10"
	  security_groups      = [data.aws_security_group.test.id]
	  volume_type 		 = "gp3"
    volume_iops		     = 3100
	  volume_throughput 	 = 131
    volume_kms_key_arn   = "arn:aws:kms:us-east-1:123456789012:key/1234abcd-12ab-34cd-56ef-1234567890ab"
	  imds_v1				 = true
	  imds_hop_limit       = 3
    max_pods_per_node_formula = "NUM_IP_PER_PREFIX-NUM_MAX_NET_INTERFACES"
	  ips_per_prefix = 4
	  eks_image_family = "al2023"
	  target_group {
	    arn = "arn:aws:test"
    }
		threads_per_cpu = 1
		local_storage {
		  cast {
		    device_role  = "DEVICE_ROLE_EPHEMERAL"
		    pooling_mode = "POOLING_MODE_RAID0"
		  }
		}
		nested_virtualisation = "enabled"
  }
}
`, rName))
}

func testAccEKSNodeConfigurationUpdated(rName, clusterName string) string {
	return ConfigCompose(testAccEKSClusterConfig(rName, clusterName), fmt.Sprintf(`
resource "castai_node_configuration" "test" {
  name   		    = %[1]q
  cluster_id        = castai_eks_cluster.test.id
  drain_timeout_sec = 120
  subnets   	    = data.aws_eks_cluster.core.vpc_config[0].subnet_ids
  image             = "amazon-eks-node-al2023-x86_64-standard-1.36-v20260810" 
  container_runtime = "containerd"
  kubelet_config     = jsonencode({
    "eventRecordQPS": 10
  })
  eks {
	instance_profile_arn = aws_iam_instance_profile.test.arn
    security_groups      = [data.aws_security_group.test.id]
    volume_throughput 	 = 130
    max_pods_per_node_formula = "NUM_IP_PER_PREFIX+NUM_MAX_NET_INTERFACES"
	ips_per_prefix = 3
	eks_image_family = "al2023"
    target_group 	     {
	   arn = "arn:aws:test2"
       port = 80
    }
    local_storage {
      customer {
        ephemeral_storage_percent = 75
        reserved_gib              = 20
        description               = "customer-managed NVMe"
      }
    }
  }
}`, rName))
}

func TestEKSLocalStorageMapping(t *testing.T) {
	tests := []struct {
		name     string
		give     map[string]interface{}
		wantSend *sdk.NodeconfigV1EC2LocalStorage
		want     map[string]interface{}
	}{
		{
			name: "CAST ephemeral storage with RAID0",
			give: map[string]interface{}{
				"cast": []interface{}{map[string]interface{}{
					"device_role":  eksLocalStorageDeviceRoleEphemeral,
					"pooling_mode": eksLocalStoragePoolingModeRAID0,
				}},
			},
			wantSend: &sdk.NodeconfigV1EC2LocalStorage{
				Cast: &sdk.NodeconfigV1CastEC2LocalStorageSetup{
					DeviceRole:  toPtr(sdk.NodeconfigV1CastEC2LocalStorageSetupDeviceRoleDEVICEROLEEPHEMERAL),
					PoolingMode: toPtr(sdk.NodeconfigV1CastEC2LocalStorageSetupPoolingModePOOLINGMODERAID0),
				},
			},
			want: map[string]interface{}{
				"cast": []map[string]interface{}{{
					"device_role":  eksLocalStorageDeviceRoleEphemeral,
					"pooling_mode": eksLocalStoragePoolingModeRAID0,
				}},
			},
		},
		{
			name: "CAST local disks with a mount path",
			give: map[string]interface{}{
				"cast": []interface{}{map[string]interface{}{
					"device_role": eksLocalStorageDeviceRoleLocalDisk,
					"mount_path":  "/mnt/local-disks",
				}},
			},
			wantSend: &sdk.NodeconfigV1EC2LocalStorage{
				Cast: &sdk.NodeconfigV1CastEC2LocalStorageSetup{
					DeviceRole: toPtr(sdk.NodeconfigV1CastEC2LocalStorageSetupDeviceRoleDEVICEROLELOCALDISK),
					MountPath:  toPtr("/mnt/local-disks"),
				},
			},
			want: map[string]interface{}{
				"cast": []map[string]interface{}{{
					"device_role": eksLocalStorageDeviceRoleLocalDisk,
					"mount_path":  "/mnt/local-disks",
				}},
			},
		},
		{
			name: "customer-managed storage with all fields",
			give: map[string]interface{}{
				"customer": []interface{}{map[string]interface{}{
					"ephemeral_storage_percent": 75,
					"reserved_gib":              20,
					"description":               "customer-managed NVMe",
				}},
			},
			wantSend: &sdk.NodeconfigV1EC2LocalStorage{
				Customer: &sdk.NodeconfigV1CustomerEC2LocalStorageSetup{
					EphemeralStoragePercent: toPtr(int32(75)),
					ReservedGib:             toPtr("20"),
					Description:             toPtr("customer-managed NVMe"),
				},
			},
			want: map[string]interface{}{
				"customer": []map[string]interface{}{{
					"ephemeral_storage_percent": 75,
					"reserved_gib":              20,
					"description":               "customer-managed NVMe",
				}},
			},
		},
		{
			name: "customer-managed storage preserves zero values",
			give: map[string]interface{}{
				"customer": []interface{}{map[string]interface{}{
					"ephemeral_storage_percent": 0,
					"reserved_gib":              0,
				}},
			},
			wantSend: &sdk.NodeconfigV1EC2LocalStorage{
				Customer: &sdk.NodeconfigV1CustomerEC2LocalStorageSetup{
					EphemeralStoragePercent: toPtr(int32(0)),
					ReservedGib:             toPtr("0"),
				},
			},
			want: map[string]interface{}{
				"customer": []map[string]interface{}{{
					"ephemeral_storage_percent": 0,
					"reserved_gib":              0,
				}},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := toEKSConfig(map[string]interface{}{
				FieldNodeConfigurationEKSLocalStorage: []interface{}{tt.give},
			})
			require.Equal(t, tt.wantSend, cfg.LocalStorage)

			flat := flattenEKSConfig(&sdk.NodeconfigV1EKSConfig{LocalStorage: cfg.LocalStorage})
			require.Equal(t, []map[string]interface{}{tt.want}, flat[0][FieldNodeConfigurationEKSLocalStorage])
		})
	}
}

func TestEKSLocalStorageEmpty(t *testing.T) {
	cfg := toEKSConfig(map[string]interface{}{FieldNodeConfigurationEKSLocalStorage: []interface{}{}})
	require.Nil(t, cfg.LocalStorage)
	require.Nil(t, toEKSLocalStorage(map[string]interface{}{}))

	flat := flattenEKSConfig(&sdk.NodeconfigV1EKSConfig{})
	require.NotContains(t, flat[0], FieldNodeConfigurationEKSLocalStorage)
	require.Nil(t, flattenEKSLocalStorage(&sdk.NodeconfigV1EC2LocalStorage{}))
}

func TestEKSLocalStorageFieldValidation(t *testing.T) {
	localStorage := resourceNodeConfiguration().Schema[FieldNodeConfigurationEKS].
		Elem.(*schema.Resource).Schema[FieldNodeConfigurationEKSLocalStorage].Elem.(*schema.Resource)
	cast := localStorage.Schema["cast"].Elem.(*schema.Resource)
	customer := localStorage.Schema["customer"].Elem.(*schema.Resource)

	setupFields := []string{
		FieldNodeConfigurationEKS + ".0." + FieldNodeConfigurationEKSLocalStorage + ".0.cast",
		FieldNodeConfigurationEKS + ".0." + FieldNodeConfigurationEKSLocalStorage + ".0.customer",
	}
	require.ElementsMatch(t, setupFields, localStorage.Schema["cast"].ExactlyOneOf)
	require.ElementsMatch(t, setupFields, localStorage.Schema["customer"].ExactlyOneOf)

	for _, tt := range []struct {
		name      string
		field     *schema.Schema
		value     interface{}
		wantError bool
	}{
		{name: "ephemeral device role", field: cast.Schema["device_role"], value: eksLocalStorageDeviceRoleEphemeral},
		{name: "local disk device role", field: cast.Schema["device_role"], value: eksLocalStorageDeviceRoleLocalDisk},
		{name: "unspecified device role", field: cast.Schema["device_role"], value: "DEVICE_ROLE_UNSPECIFIED", wantError: true},
		{name: "RAID0 pooling", field: cast.Schema["pooling_mode"], value: eksLocalStoragePoolingModeRAID0},
		{name: "unspecified pooling", field: cast.Schema["pooling_mode"], value: "POOLING_MODE_UNSPECIFIED", wantError: true},
		{name: "absolute mount path", field: cast.Schema["mount_path"], value: "/mnt/local-disks"},
		{name: "relative mount path", field: cast.Schema["mount_path"], value: "mnt/local-disks", wantError: true},
		{name: "too long mount path", field: cast.Schema["mount_path"], value: "/" + strings.Repeat("a", 256), wantError: true},
		{name: "minimum percentage", field: customer.Schema["ephemeral_storage_percent"], value: 0},
		{name: "maximum percentage", field: customer.Schema["ephemeral_storage_percent"], value: 100},
		{name: "negative percentage", field: customer.Schema["ephemeral_storage_percent"], value: -1, wantError: true},
		{name: "percentage above maximum", field: customer.Schema["ephemeral_storage_percent"], value: 101, wantError: true},
		{name: "zero reserved capacity", field: customer.Schema["reserved_gib"], value: 0},
		{name: "negative reserved capacity", field: customer.Schema["reserved_gib"], value: -1, wantError: true},
		{name: "maximum length description", field: customer.Schema["description"], value: strings.Repeat("a", 1000)},
		{name: "too long description", field: customer.Schema["description"], value: strings.Repeat("a", 1001), wantError: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			diags := tt.field.ValidateDiagFunc(tt.value, cty.Path{})
			require.Equal(t, tt.wantError, diags.HasError())
		})
	}
}

func TestEKSLocalStorageCrossFieldValidation(t *testing.T) {
	for _, tt := range []struct {
		name        string
		deviceRole  string
		poolingMode string
		mountPath   string
		wantError   string
	}{
		{name: "ephemeral RAID0", deviceRole: eksLocalStorageDeviceRoleEphemeral, poolingMode: eksLocalStoragePoolingModeRAID0},
		{name: "ephemeral requires pooling", deviceRole: eksLocalStorageDeviceRoleEphemeral, wantError: "pooling_mode is required"},
		{name: "ephemeral rejects mount path", deviceRole: eksLocalStorageDeviceRoleEphemeral, poolingMode: eksLocalStoragePoolingModeRAID0, mountPath: "/mnt/local-disks", wantError: "mount_path is allowed only"},
		{name: "local disk with mount path", deviceRole: eksLocalStorageDeviceRoleLocalDisk, mountPath: "/mnt/local-disks"},
		{name: "local disk with default mount path", deviceRole: eksLocalStorageDeviceRoleLocalDisk},
		{name: "local disk rejects pooling", deviceRole: eksLocalStorageDeviceRoleLocalDisk, poolingMode: eksLocalStoragePoolingModeRAID0, wantError: "pooling_mode is allowed only"},
		{name: "unknown role", deviceRole: "DEVICE_ROLE_UNSPECIFIED", wantError: "device_role must be one of"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			err := validateEKSLocalStorageCast(tt.deviceRole, tt.poolingMode, tt.mountPath)
			if tt.wantError == "" {
				require.NoError(t, err)
			} else {
				require.ErrorContains(t, err, tt.wantError)
			}
		})
	}
}

func testAccEKSClusterConfig(rName string, clusterName string) string {
	return ConfigCompose(testAccAWSConfig(rName), fmt.Sprintf(`
data "aws_eks_cluster" "core" {
  name = %[1]q
}

resource "castai_eks_clusterid" "test" {
  account_id   = data.aws_caller_identity.current.account_id
  region       = "eu-central-1"
  cluster_name = %[1]q
}

resource "castai_eks_user_arn" "test" {
  cluster_id = castai_eks_clusterid.test.id
}

resource "castai_eks_cluster" "test" {
  account_id      = data.aws_caller_identity.current.account_id
  region          = "eu-central-1"
  name            = %[1]q
  assume_role_arn = aws_iam_role.test.arn
}
`, clusterName))
}

func testAccAWSConfig(rName string) string {
	return fmt.Sprintf(`
provider "aws" {
  region = "eu-central-1"
}

data "aws_caller_identity" "current" {}

# Pre-created by IaC e2e-core/eks-tf-acc.tf.
data "aws_iam_policy" "castai" {
  name = "terraform-provider-acc-castai"
}

# Pre-created by IaC e2e-core/eks-tf-acc.tf in the shared e2e VPC.
data "aws_security_group" "test" {
  tags = {
    Name = "terraform-provider-acc"
  }
}

resource "aws_iam_role" "test" {
  name               = %[1]q
  assume_role_policy = jsonencode({
    Version   = "2012-10-17"
    Statement = [
      {
        Action    = "sts:AssumeRole"
        Effect    = "Allow"
        Principal = {
          AWS = castai_eks_user_arn.test.arn
        }
      },
    ]
  })

  # Ignoring because AWS changes the ARN to an internal ID whenever a role is recreated and it causes flakiness
  # due to occasional drift
  # https://docs.aws.amazon.com/IAM/latest/UserGuide/reference_policies_elements_principal.html#principal-roles
  lifecycle {
    ignore_changes = [assume_role_policy]
  }
}

resource "aws_iam_role_policy_attachment" "test_castai" {
  role       = aws_iam_role.test.name
  policy_arn = data.aws_iam_policy.castai.arn
}

resource "aws_iam_role_policy_attachment" "test_ec2_readonly" {
  role       = aws_iam_role.test.name
  policy_arn = "arn:aws:iam::aws:policy/AmazonEC2ReadOnlyAccess"
}

resource "aws_iam_role_policy_attachment" "test_iam_readonly" {
  role       = aws_iam_role.test.name
  policy_arn = "arn:aws:iam::aws:policy/IAMReadOnlyAccess"
}

resource "aws_iam_instance_profile" "test" {
  name = "%[1]v-node-profile"
  role = aws_iam_role.node.name
}

resource "aws_iam_role" "node" {
  name = "%[1]v-node"
  assume_role_policy = jsonencode({
    Version   = "2012-10-17"
    Statement = [
      {
        Action    = "sts:AssumeRole"
        Effect    = "Allow"
        Principal = {
          "Service": "ec2.amazonaws.com"
        }
      },
    ]
  })
}
`, rName)
}

func testAccCheckNodeConfigurationDestroy(s *terraform.State) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	client := testAccProvider.Meta().(*ProviderConfig).api
	for _, rs := range s.RootModule().Resources {
		if rs.Type != "castai_node_configuration" {
			continue
		}

		id := rs.Primary.ID
		clusterID := rs.Primary.Attributes["cluster_id"]
		response, err := client.NodeConfigurationAPIGetConfigurationWithResponse(ctx, clusterID, id)
		if err != nil {
			return err
		}
		if response.StatusCode() == http.StatusNotFound {
			return nil
		}
		if response.JSON200.Default {
			// Default node config can't be deleted.
			return nil
		}

		return fmt.Errorf("node configuration %s still exists", rs.Primary.ID)
	}

	return nil
}
