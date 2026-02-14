# ──────────────────────────────────────────────────────────────
# GKE Autopilot Cluster
# ──────────────────────────────────────────────────────────────

resource "google_container_cluster" "sentinel" {
  name     = "sentinel-${var.environment}"
  location = var.region

  # Enable Autopilot mode
  enable_autopilot = true

  network    = google_compute_network.sentinel.name
  subnetwork = google_compute_subnetwork.sentinel.name

  ip_allocation_policy {
    cluster_secondary_range_name  = "pods"
    services_secondary_range_name = "services"
  }

  # Workload Identity for secure service-to-GCP communication
  workload_identity_config {
    workload_pool = "${var.project_id}.svc.id.goog"
  }

  # Private cluster — nodes don't get public IPs
  private_cluster_config {
    enable_private_nodes    = true
    enable_private_endpoint = false
    master_ipv4_cidr_block  = "172.16.0.0/28"
  }

  # Release channel for automatic upgrades
  release_channel {
    channel = "REGULAR"
  }

  # Maintenance window (Sunday 2-6 AM UTC)
  maintenance_policy {
    recurring_window {
      start_time = "2024-01-01T02:00:00Z"
      end_time   = "2024-01-01T06:00:00Z"
      recurrence = "FREQ=WEEKLY;BYDAY=SU"
    }
  }

  deletion_protection = false
}

# ──────────────────────────────────────────────────────────────
# Artifact Registry for Docker Images
# ──────────────────────────────────────────────────────────────

resource "google_artifact_registry_repository" "sentinel" {
  location      = var.region
  repository_id = "sentinel"
  format        = "DOCKER"
  description   = "Sentinel rate limiter Docker images"

  cleanup_policies {
    id     = "keep-latest-10"
    action = "KEEP"
    most_recent_versions {
      keep_count = 10
    }
  }
}

# ──────────────────────────────────────────────────────────────
# Service Account for Workload Identity
# ──────────────────────────────────────────────────────────────

resource "google_service_account" "sentinel" {
  account_id   = "sentinel-${var.environment}"
  display_name = "Sentinel Rate Limiter Service Account"
}

# Bind the K8s service account to the GCP service account
resource "google_service_account_iam_binding" "sentinel_workload_identity" {
  service_account_id = google_service_account.sentinel.name
  role               = "roles/iam.workloadIdentityUser"
  members = [
    "serviceAccount:${var.project_id}.svc.id.goog[sentinel/sentinel]",
  ]
}

# Grant Redis access
resource "google_project_iam_member" "sentinel_redis" {
  project = var.project_id
  role    = "roles/redis.editor"
  member  = "serviceAccount:${google_service_account.sentinel.email}"
}

# Grant monitoring metric writer
resource "google_project_iam_member" "sentinel_monitoring" {
  project = var.project_id
  role    = "roles/monitoring.metricWriter"
  member  = "serviceAccount:${google_service_account.sentinel.email}"
}

# Grant trace writer
resource "google_project_iam_member" "sentinel_trace" {
  project = var.project_id
  role    = "roles/cloudtrace.agent"
  member  = "serviceAccount:${google_service_account.sentinel.email}"
}
