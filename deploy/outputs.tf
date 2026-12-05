output "bot_url" {
  description = "Point each Slack app's Event Subscriptions here (the admin UI's manifest does): <bot_url>/slack/events."
  value       = google_cloud_run_v2_service.bot.uri
}

output "admin_url" {
  description = "The admin UI, through IAP."
  value       = google_cloud_run_v2_service.admin.uri
}

output "deploy_env" {
  description = "The settings make deploy reads: tofu output -raw deploy_env > deploy.env"
  value       = <<-EOT
    PROJECT=${var.project_id}
    REGION=${var.region}
    IMAGE_REPOSITORY=${var.region}-docker.pkg.dev/${var.project_id}/${google_artifact_registry_repository.sibot.repository_id}
    BUILD_SERVICE_ACCOUNT=${google_service_account.build.email}
    SOURCE_BUCKET=${google_storage_bucket.build_source.name}
  EOT
}

output "anthropic_federation_subjects" {
  description = "For the Claude Console's federation rules, one per service: the services' service accounts, by email and numeric ID (the sub claim)."
  value = {
    for k, sa in { bot = google_service_account.bot, admin = google_service_account.admin } :
    k => { email = sa.email, sub = sa.unique_id }
  }
}
