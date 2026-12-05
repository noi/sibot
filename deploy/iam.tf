# The master key that seals the credentials in Firestore. OpenTofu makes the
# secret but never its value, so the key stays out of the state:
#   sibot keygen | gcloud secrets versions add sibot-master-key --data-file=-
resource "google_secret_manager_secret" "master_key" {
  secret_id = "sibot-master-key"
  replication {
    auto {}
  }
  depends_on = [google_project_service.apis]
}

# One identity per service. Both read and write Firestore and read the
# master key; neither can change secrets, IAM or the services themselves.
# Nothing is admin-only yet: rights only the admin service needs (such as
# writing secrets) go on sibot-admin alone.
resource "google_service_account" "bot" {
  account_id   = "sibot-bot"
  display_name = "sibot bot service"
}

resource "google_service_account" "admin" {
  account_id   = "sibot-admin"
  display_name = "sibot admin service"
}

locals {
  runtime = {
    bot   = google_service_account.bot.member
    admin = google_service_account.admin.member
  }
}

resource "google_project_iam_member" "firestore" {
  for_each = local.runtime

  project = var.project_id
  role    = "roles/datastore.user"
  member  = each.value
}

resource "google_secret_manager_secret_iam_member" "master_key" {
  for_each = local.runtime

  secret_id = google_secret_manager_secret.master_key.id
  role      = "roles/secretmanager.secretAccessor"
  member    = each.value
}

# make admin-cloud runs the admin UI on a person's machine as sibot-admin,
# through Application Default Credentials that impersonate it: access tokens
# for Firestore and Secret Manager, and an ID token for Anthropic's federation.
# Token Creator on this one service account is all it takes; nothing is
# granted on the project.
resource "google_service_account_iam_member" "local_admins" {
  for_each = toset(var.local_admins)

  service_account_id = google_service_account.admin.name
  role               = "roles/iam.serviceAccountTokenCreator"
  member             = each.value
}
