# ──────────────────────────────────────────────────────────────
# VPC Network
# ──────────────────────────────────────────────────────────────

resource "google_compute_network" "sentinel" {
  name                    = "sentinel-${var.environment}-vpc"
  auto_create_subnetworks = false
}

resource "google_compute_subnetwork" "sentinel" {
  name          = "sentinel-${var.environment}-subnet"
  ip_cidr_range = "10.0.0.0/20"
  region        = var.region
  network       = google_compute_network.sentinel.id

  secondary_ip_range {
    range_name    = "pods"
    ip_cidr_range = "10.4.0.0/14"
  }

  secondary_ip_range {
    range_name    = "services"
    ip_cidr_range = "10.8.0.0/20"
  }

  private_ip_google_access = true
}

# Private service connection for Memorystore
resource "google_compute_global_address" "private_ip" {
  name          = "sentinel-${var.environment}-private-ip"
  purpose       = "VPC_PEERING"
  address_type  = "INTERNAL"
  prefix_length = 16
  network       = google_compute_network.sentinel.id
}

resource "google_service_networking_connection" "private_vpc" {
  network                 = google_compute_network.sentinel.id
  service                 = "servicenetworking.googleapis.com"
  reserved_peering_ranges = [google_compute_global_address.private_ip.name]
}

# Cloud NAT for egress (pulling images, etc.)
resource "google_compute_router" "sentinel" {
  name    = "sentinel-${var.environment}-router"
  region  = var.region
  network = google_compute_network.sentinel.id
}

resource "google_compute_router_nat" "sentinel" {
  name                               = "sentinel-${var.environment}-nat"
  router                             = google_compute_router.sentinel.name
  region                             = var.region
  nat_ip_allocate_option             = "AUTO_ONLY"
  source_subnetwork_ip_ranges_to_nat = "ALL_SUBNETWORKS_ALL_IP_RANGES"
}
