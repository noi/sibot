# make deploy uploads the source here and has Cloud Build build the image
# as its own service account, which can push to the image repository, write
# its logs and read the source; nothing else.
resource "google_storage_bucket" "build_source" {
  name     = "${var.project_id}-sibot-build-source"
  location = var.region

  uniform_bucket_level_access = true
  public_access_prevention    = "enforced"
  force_destroy               = true

  lifecycle_rule {
    condition {
      age = 7
    }
    action {
      type = "Delete"
    }
  }

  depends_on = [google_project_service.apis]
}

resource "google_service_account" "build" {
  account_id   = "sibot-build"
  display_name = "sibot image builds (Cloud Build)"
}

resource "google_artifact_registry_repository_iam_member" "build_push" {
  repository = google_artifact_registry_repository.sibot.name
  location   = var.region
  role       = "roles/artifactregistry.writer"
  member     = google_service_account.build.member
}

resource "google_project_iam_member" "build_logs" {
  project = var.project_id
  role    = "roles/logging.logWriter"
  member  = google_service_account.build.member
}

resource "google_storage_bucket_iam_member" "build_source_read" {
  bucket = google_storage_bucket.build_source.name
  role   = "roles/storage.objectViewer"
  member = google_service_account.build.member
}

# The deployers: submit builds as the build service account (and follow
# their logs), then deploy the two services as their own service accounts.
locals {
  deploy_services = {
    bot   = google_cloud_run_v2_service.bot.name
    admin = google_cloud_run_v2_service.admin.name
  }
  deploy_runtime_accounts = {
    bot   = google_service_account.bot.name
    admin = google_service_account.admin.name
  }
}

resource "google_project_iam_member" "deployers_project" {
  for_each = {
    for p in setproduct(var.deployers, ["roles/cloudbuild.builds.editor", "roles/logging.viewer"]) :
    "${p[0]} ${p[1]}" => { member = p[0], role = p[1] }
  }

  project = var.project_id
  role    = each.value.role
  member  = each.value.member
}

resource "google_service_account_iam_member" "deployers_build_as" {
  for_each = toset(var.deployers)

  service_account_id = google_service_account.build.name
  role               = "roles/iam.serviceAccountUser"
  member             = each.value
}

# gcloud checks that the staging bucket exists before uploading to it.
resource "google_storage_bucket_iam_member" "deployers_source" {
  for_each = {
    for p in setproduct(var.deployers, ["roles/storage.objectCreator", "roles/storage.legacyBucketReader"]) :
    "${p[0]} ${p[1]}" => { member = p[0], role = p[1] }
  }

  bucket = google_storage_bucket.build_source.name
  role   = each.value.role
  member = each.value.member
}

resource "google_cloud_run_v2_service_iam_member" "deployers" {
  for_each = {
    for p in setproduct(var.deployers, keys(local.deploy_services)) :
    "${p[0]} ${p[1]}" => { member = p[0], service = local.deploy_services[p[1]] }
  }

  name     = each.value.service
  location = var.region
  role     = "roles/run.developer"
  member   = each.value.member
}

resource "google_service_account_iam_member" "deployers_act_as" {
  for_each = {
    for p in setproduct(var.deployers, keys(local.deploy_runtime_accounts)) :
    "${p[0]} ${p[1]}" => { member = p[0], account = local.deploy_runtime_accounts[p[1]] }
  }

  service_account_id = each.value.account
  role               = "roles/iam.serviceAccountUser"
  member             = each.value.member
}
