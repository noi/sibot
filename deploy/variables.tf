variable "project_id" {
  description = "The GCP project sibot runs in."
  type        = string
}

variable "region" {
  description = "Where the services, the image repository and the Firestore database live."
  type        = string
  default     = "asia-northeast1"
}

variable "github_repository" {
  description = "owner/name of the GitHub repository whose main branch may deploy."
  type        = string
  default     = "noi/sibot"
}

variable "admin_members" {
  description = "Who may open the admin UI through IAP, as IAM members (user:alice@example.com, group:sibot-admins@example.com)."
  type        = list(string)
  default     = []
}

variable "image" {
  description = "The image the services start with. GitHub Actions deploys new ones; OpenTofu leaves them alone after the first apply."
  type        = string
  default     = "us-docker.pkg.dev/cloudrun/container/hello"
}

variable "firestore_database" {
  description = "The Firestore database. Only (default) gets the free tier."
  type        = string
  default     = "(default)"
}

variable "anthropic" {
  description = "Workload identity federation with Anthropic, from the Claude Console's federation rule. Leave rule_id empty until the rule exists (it needs the service accounts' IDs from this module's outputs)."
  type = object({
    rule_id            = optional(string, "")
    organization_id    = optional(string, "")
    workspace_id       = optional(string, "")
    service_account_id = optional(string, "")
  })
  default = {}
}
