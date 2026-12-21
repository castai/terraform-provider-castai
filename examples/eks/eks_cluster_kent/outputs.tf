output "castai_cluster_id" {
  description = "CAST AI cluster ID."
  value       = castai_eks_cluster.this.id
}

output "castai_kentroller_role_arn" {
  description = "IAM role used by castai-kentroller through EKS Pod Identity."
  value       = aws_iam_role.castai_kentroller.arn
}

output "castai_kent" {
  description = "KENT status reported by CAST AI. Empty until the agent reports; run `terraform refresh` to update."
  value       = castai_eks_cluster.this.kent
}
