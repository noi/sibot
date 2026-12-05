output "bot_url" {
  description = "Point each Slack app's Event Subscriptions here (the admin UI's manifest does): <bot_url>/slack/events. Null until the first make deploy."
  value       = one(google_cloud_run_v2_service.bot[*].uri)
}

output "admin_url" {
  description = "The admin UI, through IAP. Null until the first make deploy."
  value       = one(google_cloud_run_v2_service.admin[*].uri)
}

output "deployed_image" {
  description = "The image the bot service runs; make deploy and make setup write it to image.auto.tfvars so that every apply keeps it."
  value       = one(google_cloud_run_v2_service.bot[*].template[0].containers[0].image)
}

output "deploy_env" {
  description = "The settings make deploy reads: tofu output -raw deploy_env > deploy.env (make setup writes it)."
  value       = <<-EOT
    PROJECT=${var.project_id}
    REGION=${var.region}
    IMAGE_REPOSITORY=${var.region}-docker.pkg.dev/${var.project_id}/${google_artifact_registry_repository.sibot.repository_id}
    BUILD_SERVICE_ACCOUNT=${google_service_account.build.email}
    SOURCE_BUCKET=${google_storage_bucket.build_source.name}
  EOT
}

output "anthropic_federation_subjects" {
  description = "The services' service accounts, by email and numeric ID (the sub claim), which their Anthropic federation rules match; make setup makes the rules."
  value = {
    for k, sa in { bot = google_service_account.bot, admin = google_service_account.admin } :
    k => { email = sa.email, sub = sa.unique_id }
  }
}
