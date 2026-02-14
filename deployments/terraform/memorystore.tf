# ──────────────────────────────────────────────────────────────
# Google Cloud Memorystore for Redis
# ──────────────────────────────────────────────────────────────

resource "google_redis_instance" "sentinel" {
  name               = "sentinel-${var.environment}"
  tier               = var.redis_tier
  memory_size_gb     = var.redis_memory_size_gb
  region             = var.region
  redis_version      = var.redis_version
  display_name       = "Sentinel Rate Limiter Redis"

  authorized_network = google_compute_network.sentinel.id

  # Enable AUTH for security
  auth_enabled = true

  # Enable in-transit encryption
  transit_encryption_mode = "SERVER_AUTHENTICATION"

  # Persistence (RDB snapshots)
  persistence_config {
    persistence_mode    = "RDB"
    rdb_snapshot_period = "ONE_HOUR"
  }

  # Maintenance window (Tuesday 3 AM)
  maintenance_policy {
    weekly_maintenance_window {
      day = "TUESDAY"
      start_time {
        hours   = 3
        minutes = 0
      }
    }
  }

  redis_configs = {
    maxmemory-policy = "allkeys-lru"
    notify-keyspace-events = ""
  }

  labels = {
    environment = var.environment
    service     = "sentinel"
  }

  depends_on = [google_service_networking_connection.private_vpc]
}
