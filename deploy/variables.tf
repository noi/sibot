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
  description = "Workload identity federation with Anthropic, from the Claude Console's federation rule. Leave rule_id empty until the rule exists (it needs the service accounts' IDs from this module's outputs)."
  type = object({
    rule_id            = optional(string, "")
    organization_id    = optional(string, "")
    workspace_id       = optional(string, "")
    service_account_id = optional(string, "")
  })
  default = {}
}
