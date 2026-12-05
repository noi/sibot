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
}

# The bot service: public, since Slack posts events to it; every request is
# checked against the app's signing secret. One instance with CPU always
# allocated, since bots stream replies and archive idle threads between
# requests. During a deploy the old and new revisions overlap; the Firestore
# lease keeps the bots running in one of them.
resource "google_cloud_run_v2_service" "bot" {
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

  # make deploy deploys new images.
  lifecycle {
    ignore_changes = [template[0].containers[0].image, client, client_version]
  }

  depends_on = [google_project_service.apis, google_secret_manager_secret_iam_member.master_key]
}

resource "google_cloud_run_v2_service_iam_member" "bot_public" {
  name     = google_cloud_run_v2_service.bot.name
  location = var.region
  role     = "roles/run.invoker"
  member   = "allUsers"
}

# The admin service: Identity-Aware Proxy in front of it, on the service
# itself (no load balancer); sibot checks IAP's signed header on every
# request too. Billed per request and scaled to zero.
resource "google_cloud_run_v2_service" "admin" {
  name        = local.admin_service
  location    = var.region
  ingress     = "INGRESS_TRAFFIC_ALL"
  iap_enabled = true
  # IAP on Cloud Run without a load balancer was a preview feature; BETA
  # allows it either way.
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
          SIBOT_PUBLIC_URL   = google_cloud_run_v2_service.bot.uri
          SIBOT_IAP_AUDIENCE = "/projects/${data.google_project.this.number}/locations/${var.region}/services/${local.admin_service}"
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

  lifecycle {
    ignore_changes = [template[0].containers[0].image, client, client_version]
  }

  depends_on = [google_project_service.apis, google_secret_manager_secret_iam_member.master_key]
}

# IAP calls the service as its service agent; nobody else may invoke it.
resource "google_cloud_run_v2_service_iam_member" "admin_iap" {
  name     = google_cloud_run_v2_service.admin.name
  location = var.region
  role     = "roles/run.invoker"
  member   = google_project_service_identity.iap.member
}

resource "google_iap_web_cloud_run_service_iam_member" "admin_users" {
  for_each = toset(var.admin_members)

  project                = var.project_id
  location               = var.region
  cloud_run_service_name = google_cloud_run_v2_service.admin.name
  role                   = "roles/iap.httpsResourceAccessor"
  member                 = each.value
}
