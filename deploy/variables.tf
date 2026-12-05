variable "project_id" {
  description = "The GCP project sibot runs in."
  type        = string
}

variable "region" {
  description = "Where the services, the image repository and the Firestore database live."
  type        = string
  default     = "asia-northeast1"
}

variable "admin_members" {
  description = "Who may open the admin UI through IAP, as IAM members (user:alice@example.com, group:sibot-admins@example.com)."
  type        = list(string)
  default     = []
}

variable "deployers" {
  description = "Who may run make deploy, as IAM members: submit builds as the build service account and deploy the two services."
  type        = list(string)
  default     = []
}

variable "image" {
  description = "The image both services run. Empty until the first make deploy, which creates the services with it; make deploy keeps the deployed image in deploy/image.auto.tfvars so that later applies keep the services."
  type        = string
  default     = ""
}

variable "state_bucket" {
  description = "The GCS bucket holding this module's state (make setup sets it). The deployers may read and write it, since make deploy runs tofu."
  type        = string
  default     = ""
}

variable "firestore_database" {
  description = "The Firestore database. Only (default) gets the free tier."
  type        = string
  default     = "(default)"
}

variable "anthropic" {
  description = "Workload identity federation with Anthropic: one Claude Console federation rule per service, both targeting the same Anthropic service account. Leave a service's rule ID empty until its rule exists (it needs the service accounts' IDs from this module's outputs); that service then gets no federation settings."
  type = object({
    bot_rule_id        = optional(string, "")
    admin_rule_id      = optional(string, "")
    organization_id    = optional(string, "")
    workspace_id       = optional(string, "")
    service_account_id = optional(string, "")
  })
  default = {}

  validation {
    condition     = (var.anthropic.bot_rule_id == "" && var.anthropic.admin_rule_id == "") || var.anthropic.organization_id != ""
    error_message = "anthropic.organization_id is needed once a rule ID is set."
  }
}
