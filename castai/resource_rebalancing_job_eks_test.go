package castai

import (
	"context"
	"fmt"
	"os"
	"testing"

	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/samber/lo"
)

func TestAccEKS_ResourceRebalancingJob(t *testing.T) {
	rName := fmt.Sprintf("%v-rebalancing-job-%v", ResourcePrefix, acctest.RandString(8))
	clusterName, _ := lo.Coalesce(os.Getenv("CLUSTER_NAME"), "core-tf-acc-21-08-2025")
	var createdJobID string
	resource.Test(t, resource.TestCase{
		PreCheck: func() { testAccPreCheck(t) },

		ProviderFactories: providerFactories,
		Steps: []resource.TestStep{
			{
				Config: makeInitialRebalancingJobConfig(rName, clusterName),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("castai_rebalancing_job.test", "enabled", "true"),
				),
			},
			{
				ResourceName: "castai_rebalancing_job.test",
				ImportStateIdFunc: func(s *terraform.State) (string, error) {
					clusterID := s.RootModule().Resources["castai_eks_cluster.test"].Primary.ID
					return fmt.Sprintf("%v/%v", clusterID, rName), nil
				},
				ImportState:       true,
				ImportStateVerify: true,
			},
			{
				Config: makeUpdatedRebalancingJobConfig(rName, clusterName),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("castai_rebalancing_job.test", "enabled", "false"),
					func(s *terraform.State) error {
						createdJobID = s.RootModule().Resources["castai_rebalancing_job.test"].Primary.ID
						return nil
					},
				),
			},
			{
				Config: makeReassignedRebalancingJobConfig(rName, clusterName),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttrPair(
						"castai_rebalancing_job.test",
						"rebalancing_schedule_id",
						"castai_rebalancing_schedule.alternate",
						"id",
					),
					func(s *terraform.State) error {
						if s.RootModule().Resources["castai_rebalancing_job.test"].Primary.ID != createdJobID {
							return fmt.Errorf("rebalancing job was replaced during schedule update")
						}
						return nil
					},
					testAccCheckNoRebalancingJobForSchedule("castai_eks_cluster.test", "castai_rebalancing_schedule.test"),
				),
			},
			{
				ResourceName: "castai_rebalancing_job.test",
				ImportStateIdFunc: func(s *terraform.State) (string, error) {
					clusterID := s.RootModule().Resources["castai_eks_cluster.test"].Primary.ID
					return fmt.Sprintf("%v/%v alternate", clusterID, rName), nil
				},
				ImportState:       true,
				ImportStateVerify: true,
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

func makeRebalancingJobConfig(rName, config string) string {
	template := `
resource "castai_rebalancing_schedule" "test" {
	name = %[1]q
	schedule {
		cron = "5 4 * * *"
	}
	trigger_conditions {
		savings_percentage = 15.25
	}
	launch_configuration {
		execution_conditions {
			enabled = false
			achieved_savings_percentage = 0
		}
	}
}

resource "castai_rebalancing_job" "test" {
	cluster_id = castai_eks_cluster.test.id
	rebalancing_schedule_id = castai_rebalancing_schedule.test.id
	%[2]s
}
`
	return fmt.Sprintf(template, rName, config)
}

func makeInitialRebalancingJobConfig(rName, clusterName string) string {
	return ConfigCompose(testAccEKSClusterConfig(rName, clusterName), makeRebalancingJobConfig(rName, ""))
}

func makeUpdatedRebalancingJobConfig(rName, clusterName string) string {
	return ConfigCompose(testAccEKSClusterConfig(rName, clusterName), makeRebalancingJobConfig(rName, "enabled=false"))
}

func makeReassignedRebalancingJobConfig(rName, clusterName string) string {
	template := `
resource "castai_rebalancing_schedule" "test" {
	name = %[1]q
	schedule {
		cron = "5 4 * * *"
	}
	trigger_conditions {
		savings_percentage = 15.25
	}
	launch_configuration {
		execution_conditions {
			enabled = false
			achieved_savings_percentage = 0
		}
	}
}

resource "castai_rebalancing_schedule" "alternate" {
	name = %[2]q
	schedule {
		cron = "5 4 * * *"
	}
	trigger_conditions {
		savings_percentage = 15.25
	}
	launch_configuration {
		execution_conditions {
			enabled = false
			achieved_savings_percentage = 0
		}
	}
}

resource "castai_rebalancing_job" "test" {
	cluster_id = castai_eks_cluster.test.id
	rebalancing_schedule_id = castai_rebalancing_schedule.alternate.id
	enabled = false
}
`
	return ConfigCompose(testAccEKSClusterConfig(rName, clusterName), fmt.Sprintf(template, rName, rName+" alternate"))
}

func TestAccEKS_ResourceRebalancingJob_oldProviderKeepsSchedule(t *testing.T) {
	rName := fmt.Sprintf("%v-rebalancing-job-old-provider-%v", ResourcePrefix, acctest.RandString(8))
	clusterName, _ := lo.Coalesce(os.Getenv("CLUSTER_NAME"), "core-tf-acc-21-08-2025")
	oldProviders := map[string]resource.ExternalProvider{
		"aws": {
			Source:            "hashicorp/aws",
			VersionConstraint: "~> 4.0",
		},
		"castai": {
			Source:            "castai/castai",
			VersionConstraint: "9.28.0",
		},
	}
	scheduleMatches := resource.TestCheckResourceAttrPair(
		"castai_rebalancing_job.test", "rebalancing_schedule_id",
		"castai_rebalancing_schedule.test", "id",
	)

	resource.Test(t, resource.TestCase{
		PreCheck: func() { testAccPreCheck(t) },
		Steps: []resource.TestStep{
			{
				ExternalProviders: oldProviders,
				Config:            makeOldProviderRebalancingJobConfig(rName, clusterName, false),
				Check:             scheduleMatches,
			},
			{
				ExternalProviders: oldProviders,
				Config:            makeOldProviderRebalancingJobConfig(rName, clusterName, true),
				Check:             scheduleMatches,
			},
			{
				ExternalProviders: oldProviders,
				Config:            makeOldProviderRebalancingJobConfig(rName, clusterName, false),
				Check:             scheduleMatches,
			},
			{
				ProviderFactories: providerFactories,
				ExternalProviders: map[string]resource.ExternalProvider{
					"aws": oldProviders["aws"],
				},
				Config:   makeOldProviderRebalancingJobConfig(rName, clusterName, false),
				PlanOnly: true,
			},
		},
	})
}

func makeOldProviderRebalancingJobConfig(rName, clusterName string, enabled bool) string {
	template := `
resource "castai_rebalancing_schedule" "test" {
	name = %[1]q
	schedule {
		cron = "5 4 * * *"
	}
	trigger_conditions {
		savings_percentage = 99
	}
	launch_configuration {
		execution_conditions {
			enabled = false
			achieved_savings_percentage = 0
		}
	}
}

resource "castai_rebalancing_job" "test" {
	cluster_id = castai_eks_cluster.test.id
	rebalancing_schedule_id = castai_rebalancing_schedule.test.id
	enabled = %[2]t
}
`
	return ConfigCompose(testAccEKSClusterConfig(rName, clusterName), fmt.Sprintf(template, rName, enabled))
}

func testAccCheckNoRebalancingJobForSchedule(clusterRes, scheduleRes string) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		client := testAccProvider.Meta().(*ProviderConfig).api
		clusterID := s.RootModule().Resources[clusterRes].Primary.ID
		scheduleID := s.RootModule().Resources[scheduleRes].Primary.ID
		_, found, err := getRebalancingJobByScheduleId(context.Background(), client, clusterID, scheduleID)
		if err != nil {
			return err
		}
		if found {
			return fmt.Errorf("schedule %s still has a job on cluster %s", scheduleID, clusterID)
		}
		return nil
	}
}

func TestAccEKS_ResourceRebalancingJobWithDataSource(t *testing.T) {
	rName := fmt.Sprintf("%v-rebalancing-job-with-data-source-%v", ResourcePrefix, acctest.RandString(8))
	clusterName, _ := lo.Coalesce(os.Getenv("CLUSTER_NAME"), "core-tf-acc-21-08-2025")
	resource.Test(t, resource.TestCase{
		PreCheck: func() { testAccPreCheck(t) },

		ProviderFactories: providerFactories,
		Steps: []resource.TestStep{
			{
				Config: makeRebalancingScheduleConfig(rName),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("castai_rebalancing_schedule.test-with-data-source", "name", rName),
				),
			},
			{
				Config: makeRebalancingJobWithDataSource(rName, clusterName),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("data.castai_rebalancing_schedule.data-source-for-rebalancing-schedule", "name", rName),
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

func makeRebalancingScheduleConfig(rName string) string {
	template := `
resource "castai_rebalancing_schedule" "test-with-data-source" {
	name = %[1]q
	schedule {
		cron = "5 4 * * *"
	}
	trigger_conditions {
		savings_percentage = 15.25
	}
	launch_configuration {
		execution_conditions {
			enabled = false
			achieved_savings_percentage = 0
		}
	}
}
`
	return fmt.Sprintf(template, rName)
}

func makeRebalancingJobWithDataSourceConfig(rName string) string {
	template := `
resource "castai_rebalancing_schedule" "test-with-data-source" {
	name = %[1]q
	schedule {
		cron = "5 4 * * *"
	}
	trigger_conditions {
		savings_percentage = 15.25
	}
	launch_configuration {
		execution_conditions {
			enabled = false
			achieved_savings_percentage = 0
		}
	}
}

data "castai_rebalancing_schedule" "data-source-for-rebalancing-schedule" {
  name = %[1]q
}

resource "castai_rebalancing_job" "test-with-data-source" {
	cluster_id = castai_eks_cluster.test.id
	rebalancing_schedule_id = data.castai_rebalancing_schedule.data-source-for-rebalancing-schedule.id
}
`
	return fmt.Sprintf(template, rName)
}

func makeRebalancingJobWithDataSource(rName, clusterName string) string {
	return ConfigCompose(testAccEKSClusterConfig(rName, clusterName), makeRebalancingJobWithDataSourceConfig(rName))
}
