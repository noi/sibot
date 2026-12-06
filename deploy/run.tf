locals {
  db = var.firestore_database == "(default)" ? "firestore://${var.project_id}" : "firestore://${var.project_id}/${var.firestore_database}"

  # The same image and settings for both services; each runs its own
  # subcommand.
  common_env = {
    SIBOT_DB              = local.db
    SIBOT_SLACK_TRANSPORT = "http"
    SIBOT_MASTER_KEY_FILE = "/secrets/master-key/key"
  }

  # Each service exchanges its own identity token under its own federation
  # rule, so either rule can be revoked alone.
  anthropic_env = { for svc, rule_id in { bot = var.anthropic.bot_rule_id, admin = var.anthropic.admin_rule_id } :
    svc => rule_id == "" ? {} : merge(
      {
        ANTHROPIC_FEDERATION_RULE_ID = rule_id
        ANTHROPIC_ORGANIZATION_ID    = var.anthropic.organization_id
      },
      var.anthropic.workspace_id == "" ? {} : { ANTHROPIC_WORKSPACE_ID = var.anthropic.workspace_id },
      var.anthropic.service_account_id == "" ? {} : { ANTHROPIC_SERVICE_ACCOUNT_ID = var.anthropic.service_account_id },
    )
  }

  admin_service = "sibot-admin"

  # make setup leaves the services out; the first make deploy creates them.
  deployed = var.image != ""
}

# The bot service: public, since Slack posts events to it; every request is
# checked against the app's signing secret. One instance with CPU always
# allocated, since bots stream replies and archive idle threads between
# requests. During a deploy the old and new revisions overlap; the Firestore
# lease keeps the bots running in one of them.
resource "google_cloud_run_v2_service" "bot" {
  count = local.deployed ? 1 : 0

  name                = "sibot-bot"
  location            = var.region
  ingress             = "INGRESS_TRAFFIC_ALL"
  deletion_protection = false

  scaling {
    min_instance_count = 1
    max_instance_count = 1
  }

  template {
    service_account = google_service_account.bot.email

    scaling {
      min_instance_count = 1
      max_instance_count = 1
    }

    containers {
      image = var.image
      args  = ["bot"]

      resources {
        cpu_idle          = false
        startup_cpu_boost = true
        limits = {
          cpu    = "1"
          memory = "512Mi"
        }
      }

      dynamic "env" {
        for_each = merge(local.common_env, local.anthropic_env.bot)
        content {
          name  = env.key
          value = env.value
        }
      }

      volume_mounts {
        name       = "master-key"
        mount_path = "/secrets/master-key"
      }

      startup_probe {
        http_get {
          path = "/health"
        }
      }
    }

    volumes {
      name = "master-key"
      secret {
        secret = google_secret_manager_secret.master_key.secret_id
        items {
          version = "latest"
          path    = "key"
        }
      }
    }
  }

  # A rollback pins traffic to an old revision by hand; the next deploy or
  # apply sends it back to the latest.
  traffic {
    type    = "TRAFFIC_TARGET_ALLOCATION_TYPE_LATEST"
    percent = 100
  }

  # An apply with the image unset would delete the service; this stops it.
  # Teardown deletes the whole project instead.
  lifecycle {
    ignore_changes  = [client, client_version]
    prevent_destroy = true
  }

  depends_on = [google_project_service.apis, google_secret_manager_secret_iam_member.master_key]
}

resource "google_cloud_run_v2_service_iam_member" "bot_public" {
  count = local.deployed ? 1 : 0

  name     = google_cloud_run_v2_service.bot[0].name
  location = var.region
  role     = "roles/run.invoker"
  member   = "allUsers"
}

# The admin service: Identity-Aware Proxy in front of it, on the service
# itself (no load balancer); sibot checks IAP's signed header on every
# request too. Billed per request and scaled to zero.
resource "google_cloud_run_v2_service" "admin" {
  count = local.deployed ? 1 : 0

  name        = local.admin_service
  location    = var.region
  ingress     = "INGRESS_TRAFFIC_ALL"
  iap_enabled = true
  # IAP on Cloud Run without a load balancer was a preview feature; BETA
  # allows it either way. Cloud Run reports GA once nothing in the service
  # needs more, so the difference is ignored after creation.
  launch_stage        = "BETA"
  deletion_protection = false

  template {
    service_account = google_service_account.admin.email

    scaling {
      min_instance_count = 0
      max_instance_count = 2
    }

    containers {
      image = var.image
      args  = ["admin"]

      resources {
        cpu_idle = true
        limits = {
          cpu    = "1"
          memory = "512Mi"
        }
      }

      dynamic "env" {
        for_each = merge(local.common_env, local.anthropic_env.admin, {
          SIBOT_PUBLIC_URL   = one(google_cloud_run_v2_service.bot[*].uri)
          SIBOT_IAP_AUDIENCE = "/projects/${data.google_project.this.number}/locations/${var.region}/services/${local.admin_service}"
          # For the gcloud commands the admin UI shows: the bot service's
          # account is the one that impersonates each bot's.
          SIBOT_BOT_SERVICE_ACCOUNT = google_service_account.bot.email
        })
        content {
          name  = env.key
          value = env.value
        }
      }

      volume_mounts {
        name       = "master-key"
        mount_path = "/secrets/master-key"
      }
    }

    volumes {
      name = "master-key"
      secret {
        secret = google_secret_manager_secret.master_key.secret_id
        items {
          version = "latest"
          path    = "key"
        }
      }
    }
  }

  traffic {
    type    = "TRAFFIC_TARGET_ALLOCATION_TYPE_LATEST"
    percent = 100
  }

  lifecycle {
    ignore_changes  = [client, client_version, launch_stage]
    prevent_destroy = true
  }

  depends_on = [google_project_service.apis, google_secret_manager_secret_iam_member.master_key]
}

# IAP calls the service as its service agent; nobody else may invoke it.
resource "google_cloud_run_v2_service_iam_member" "admin_iap" {
  count = local.deployed ? 1 : 0

  name     = google_cloud_run_v2_service.admin[0].name
  location = var.region
  role     = "roles/run.invoker"
  member   = google_project_service_identity.iap.member
}

# Granted on the project's IAP web resources, which the admin service is the
# only one of, so access is in place before make deploy creates the service.
resource "google_iap_web_iam_member" "admin_users" {
  for_each = toset(var.admin_members)

  project = var.project_id
  role    = "roles/iap.httpsResourceAccessor"
  member  = each.value

  depends_on = [google_project_service.apis]
}
