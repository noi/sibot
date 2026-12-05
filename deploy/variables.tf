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
  description = "Who may open the deployed admin service through IAP (optional; local_admins run it on their machines instead), as IAM members (user:alice@example.com, group:sibot-admins@example.com)."
  type        = list(string)
  default     = []
}

variable "local_admins" {
  description = "Who may run the admin UI on their own machine (make admin-cloud) as the sibot-admin service account, as IAM members (user:alice@example.com). They get roles/iam.serviceAccountTokenCreator on sibot-admin alone, so they can do what it can: read and write Firestore, read the master key, and call Claude under its federation rule."
  type        = list(string)
  default     = []
}

variable "deployers" {
  description = "Who may run make deploy, as IAM members: submit builds as the build service account and deploy the two services."
  type        = list(string)
  default     = []
}

variable "image" {
  description = "The image the services start with. make deploy deploys new ones; OpenTofu leaves them alone after the first apply."
  type        = string
  default     = "us-docker.pkg.dev/cloudrun/container/hello"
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
