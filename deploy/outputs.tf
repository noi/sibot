output "bot_url" {
  description = "Point each Slack app's Event Subscriptions here (the admin UI's manifest does): <bot_url>/slack/events."
  value       = google_cloud_run_v2_service.bot.uri
}

output "admin_url" {
  description = "The admin UI, through IAP."
  value       = google_cloud_run_v2_service.admin.uri
}

output "image_repository" {
  description = "Where GitHub Actions pushes images (GitHub variable AR_REPOSITORY)."
  value       = "${var.region}-docker.pkg.dev/${var.project_id}/${google_artifact_registry_repository.sibot.repository_id}"
}

output "github_wif_provider" {
  description = "GitHub variable GCP_WIF_PROVIDER."
  value       = google_iam_workload_identity_pool_provider.github.name
}

output "github_deployer" {
  description = "GitHub variable GCP_DEPLOYER."
  value       = google_service_account.deployer.email
}

output "anthropic_federation_subjects" {
  description = "For the Claude Console's federation rule: the services' service accounts, by email and numeric ID (the sub claim)."
  value = {
    for k, sa in { bot = google_service_account.bot, admin = google_service_account.admin } :
    k => { email = sa.email, sub = sa.unique_id }
  }
}
