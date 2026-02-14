output "gke_cluster_name" {
  description = "GKE cluster name"
  value       = google_container_cluster.sentinel.name
}

output "gke_cluster_endpoint" {
  description = "GKE cluster endpoint"
  value       = google_container_cluster.sentinel.endpoint
  sensitive   = true
}

output "redis_host" {
  description = "Memorystore Redis host"
  value       = google_redis_instance.sentinel.host
}

output "redis_port" {
  description = "Memorystore Redis port"
  value       = google_redis_instance.sentinel.port
}

output "redis_auth_string" {
  description = "Memorystore Redis auth string"
  value       = google_redis_instance.sentinel.auth_string
  sensitive   = true
}

output "artifact_registry_url" {
  description = "Artifact Registry URL"
  value       = "${var.region}-docker.pkg.dev/${var.project_id}/${google_artifact_registry_repository.sentinel.repository_id}"
}

output "service_account_email" {
  description = "Sentinel service account email"
  value       = google_service_account.sentinel.email
}
