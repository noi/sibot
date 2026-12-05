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

  depends_on = [google_project_service.apis]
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

# The deployers run make deploy: submit builds as the build service account
# (and follow their logs), then apply the two services with tofu, which
# reads and writes the state and deploys each service as its own service
# account. The first deploy, which creates the services and their IAM, needs
# the project's owner.
locals {
  # Empty until the first make deploy.
  deploy_services = { for k, s in {
    bot   = google_cloud_run_v2_service.bot
    admin = google_cloud_run_v2_service.admin
  } : k => s[0].name if length(s) > 0 }
  deploy_runtime_accounts = {
    bot   = google_service_account.bot.name
    admin = google_service_account.admin.name
  }
}

# What tofu reads to plan the services, beyond the services and the service
# accounts: the project, the enabled APIs, and the master key's secret and
# its IAM (never its value). Its calls are billed to the project
# (serviceusage.services.use), since deploy/lib.sh sets the quota project.
resource "google_project_iam_custom_role" "deploy_reader" {
  role_id     = "sibotDeployReader"
  title       = "sibot deploy reader"
  description = "What make deploy's tofu plan reads besides the services."
  permissions = [
    "resourcemanager.projects.get",
    "secretmanager.secrets.get",
    "secretmanager.secrets.getIamPolicy",
    "serviceusage.services.get",
    "serviceusage.services.list",
    "serviceusage.services.use",
  ]

  depends_on = [google_project_service.apis]
}

resource "google_project_iam_member" "deployers_project" {
  for_each = {
    for p in setproduct(var.deployers, [
      "roles/cloudbuild.builds.editor",
      "roles/logging.viewer",
      # Not .name, which isn't known until the role exists.
      "projects/${var.project_id}/roles/${google_project_iam_custom_role.deploy_reader.role_id}",
    ]) :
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

# make deploy skips the build when the commit's image is already there.
resource "google_artifact_registry_repository_iam_member" "deployers_read" {
  for_each = toset(var.deployers)

  repository = google_artifact_registry_repository.sibot.name
  location   = var.region
  role       = "roles/artifactregistry.reader"
  member     = each.value
}

# The state bucket isn't managed here: it must exist before tofu init.
resource "google_storage_bucket_iam_member" "deployers_state" {
  for_each = var.state_bucket == "" ? toset([]) : toset(var.deployers)

  bucket = var.state_bucket
  role   = "roles/storage.objectUser"
  member = each.value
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
