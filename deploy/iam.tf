# The master key that seals the credentials in Firestore. OpenTofu makes the
# secret but never its value, so the key stays out of the state; make setup
# adds the value straight from sibot keygen.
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

  depends_on = [google_project_service.apis]
}

resource "google_service_account" "admin" {
  account_id   = "sibot-admin"
  display_name = "sibot admin service"

  depends_on = [google_project_service.apis]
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
