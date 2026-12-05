resource "google_firestore_database" "sibot" {
  name        = var.firestore_database
  location_id = var.region
  type        = "FIRESTORE_NATIVE"

  delete_protection_state = "DELETE_PROTECTION_ENABLED"
  deletion_policy         = "ABANDON"

  depends_on = [google_project_service.apis]
}

# Remembered Slack event IDs are deleted some time after expireAt (48 hours
# after they were seen); sibot treats an expired one as gone meanwhile.
resource "google_firestore_field" "seen_events_ttl" {
  database   = google_firestore_database.sibot.name
  collection = "seenEvents"
  field      = "expireAt"

  ttl_config {}
  # No single-field index: nothing queries on it.
  index_config {}
}

# The queries internal/store/firestore makes beyond single fields.
resource "google_firestore_index" "threads_idle" {
  database   = google_firestore_database.sibot.name
  collection = "threads"

  fields {
    field_path = "botId"
    order      = "ASCENDING"
  }
  fields {
    field_path = "active"
    order      = "ASCENDING"
  }
  fields {
    field_path = "lastActiveAt"
    order      = "ASCENDING"
  }
}

resource "google_firestore_index" "threads_by_bot" {
  database   = google_firestore_database.sibot.name
  collection = "threads"

  fields {
    field_path = "botId"
    order      = "ASCENDING"
  }
  fields {
    field_path = "lastActiveAt"
    order      = "DESCENDING"
  }
}

resource "google_firestore_index" "seen_events_by_bot" {
  database   = google_firestore_database.sibot.name
  collection = "seenEvents"

  fields {
    field_path = "botId"
    order      = "ASCENDING"
  }
  fields {
    field_path = "seenAt"
    order      = "ASCENDING"
  }
}
