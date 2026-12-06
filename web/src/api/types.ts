// The shapes the screens work with. src/api/store.ts builds them from what
// the sibot admin API (internal/admin) returns.

export type BotStatus = "running" | "stopped" | "starting" | "error"

// Whom a bot answers: everyone ("all"), or only those listed. A "listed"
// scope with an empty list answers no one.
export type Scope = "all" | "listed"

export interface AllowedChannel {
  id: string
  // As of when it was saved; Slack's own name may have changed since.
  name: string
}

export interface AllowedUser {
  id: string
  name: string
}

// What the bot's Slack app lists right now, for picking.
export interface SlackChannel {
  id: string
  name: string
  isPrivate: boolean
}

export interface SlackChannels {
  channels: SlackChannel[]
  // false when the app lacks groups:read, so private channels are missing.
  includesPrivate: boolean
}

export interface SlackUser {
  id: string
  // The handle; displayName falls back to the real name.
  name: string
  displayName: string
}

export interface SlackWorkspace {
  teamId: string
  name: string
  domain: string
}

export interface AuthTest {
  ok: boolean
  team: SlackWorkspace
  botUserId: string
  botUserName: string
  appId: string
  error?: string
}

export interface SlackCredentials {
  botTokenSet: boolean
  appTokenSet: boolean
  signingSecretSet: boolean
  updatedAt: string | null
  authTest: AuthTest | null
}

export interface AgentVersion {
  version: number
  createdAt: string
  // Empty for a version made outside sibot.
  summary: string
  bySibot: boolean
  model: string
  tools: string[]
  // The bot's part of the system prompt; all of it when fixedVersion is 0.
  prompt: string
  // What the API has: the bot's part followed by sibot's fixed part.
  systemPrompt: string
  // 0 when the prompt doesn't end with a fixed part sibot knows.
  fixedVersion: number
  // The fixed part's language; "" when fixedVersion is 0.
  fixedLanguage: PromptLanguage | ""
}

// The language of a bot's prompts. It belongs to the bot, not to the admin
// UI's language, so whoever saves the bot sends the same rules.
export type PromptLanguage = "en" | "ja"

export interface BotAgent {
  id: string
  name: string
  // versions[0] is the newest.
  versions: AgentVersion[]
  // null means "latest": each new session picks the newest version.
  pinnedVersion: number | null
  // The newest version wasn't made by sibot (someone edited it in the Console).
  changedOutside: boolean
  // The newest version doesn't have sibot's current fixed part in the
  // bot's language.
  fixedOutdated: boolean
  language: PromptLanguage
  // sibot's current fixed part, in language.
  fixedPrompt: string
  fixedVersion: number
}

export type NetworkingType = "limited" | "unrestricted"

export interface Networking {
  type: NetworkingType
  allowedHosts: string[]
  allowPackageManagers: boolean
  allowMcpServers: boolean
}

export interface BotEnvironment {
  id: string
  name: string
  // null when it couldn't be read from the API.
  networking: Networking | null
}

export type MemoryAccess = "read_write" | "read_only"

export interface Memory {
  path: string
  size: number
  updatedAt: string
}

export interface BotMemory {
  id: string
  name: string
  // The store always exists; only an enabled one is attached to sessions.
  enabled: boolean
  access: MemoryAccess
  instructions: string
  memories: Memory[]
}

export type RepoPermission = "read" | "write"

// A github_repository session resource. sibot mints its authorization_token
// from its GitHub App per session, scoped to this repository and
// permission.
export interface RepositoryBinding {
  id: string
  // owner/name; the resource url is https://github.com/<fullName>.
  fullName: string
  installationId: number
  permission: RepoPermission
  // null checks out the repository's default branch.
  checkout: { type: "branch"; name: string } | { type: "commit"; sha: string } | null
  // Empty mounts at /workspace/<repo-name>.
  mountPath: string
}

export interface Bot {
  // UUID without hyphens (32 hex digits); also the suffix of the Claude
  // resource names, so renaming the bot doesn't rename them.
  id: string
  name: string
  description: string
  // Whether the bot should run; status is whether it does.
  enabled: boolean
  status: BotStatus
  statusMessage?: string
  // null until the Slack tokens are saved.
  workspace: SlackWorkspace | null
  // null until made; see complete.
  agent: BotAgent | null
  environment: BotEnvironment | null
  memory: BotMemory | null
  repositories: RepositoryBinding[]
  // "all" is every channel the bot is a member of; the list is kept but
  // unused then.
  channelScope: Scope
  channels: AllowedChannel[]
  userScope: Scope
  users: AllowedUser[]
  // null inherits the global default.
  threadIdleArchive: string | null
  credentials: SlackCredentials
  // false while any of the Claude resources is missing; repair makes them.
  complete: boolean
  // What sibot couldn't read or finish; the rest of the bot is still shown.
  problems: string[]
  createdAt: string
}

export type ThreadStatus = "active" | "archived"

export interface Thread {
  sessionId: string
  botId: string
  teamId: string
  channelId: string
  // The channel's name when the bot lists it, else its ID.
  channelName: string
  threadTs: string
  startedBy: AllowedUser
  status: ThreadStatus
  turns: number
  startedAt: string
  lastActivityAt: string
}

export interface GitHubInstallation {
  id: number
  account: string
  accountType: "Organization" | "User"
  // The most the App may ask for on these repositories.
  contents: RepoPermission
  repositories: string[]
}

export interface GitHubApp {
  appId: number
  slug: string
  privateKeySet: boolean
  keyUpdatedAt: string | null
  installations: GitHubInstallation[]
  // Why the installations couldn't be read, if they couldn't.
  error?: string
}

export interface GlobalSettings {
  threadIdleArchive: string
  defaultModel: string
}

// How sibot gets Slack's events: over Socket Mode (each app's app-level
// token), or over HTTP from the Events API (each app's signing secret, and
// eventsUrl in its manifest; empty when the server doesn't know its public
// URL).
export interface SlackSetup {
  transport: "socket" | "http"
  eventsUrl: string
}

// What a new bot starts with, and sibot's fixed part of every system prompt.
export interface Defaults {
  slack: SlackSetup
  model: string
  tools: string[]
  knownTools: string[]
  languages: PromptLanguage[]
  // By language.
  prompts: Record<PromptLanguage, string>
  fixedPrompts: Record<PromptLanguage, string>
  fixedVersion: number
}

// A setting of a GCP service: the resources it reaches, each of which the
// bot's service account must be granted role on.
export interface GCPField {
  key: string
  // Takes a list, or one value.
  multiple: boolean
  // "project" for now.
  resource: string
  role: string
  values: string[]
}

export interface GCPService {
  key: string
  host: string
  enabled: boolean
  fields: GCPField[]
}

// One resource the check found wrong: permissions an enabled service lacks,
// or ones a disabled service still holds, or why it couldn't be checked.
export interface GCPFinding {
  service: string
  field: string
  resource: string
  missing: string[]
  unneeded: string[]
  error: string
}

export interface GCPCheck {
  // The bot service hasn't answered the last request yet.
  pending: boolean
  checkedAt: string | null
  // Why the check couldn't run at all.
  error: string
  findings: GCPFinding[]
  // Why the token couldn't be minted before the last turn; empty once one
  // was.
  turnError: string
  turnErrorAt: string | null
}

export interface BotGCP {
  // Empty for none.
  serviceAccount: string
  // In catalog order.
  services: GCPService[]
  // Other bots acting as the same service account.
  sharedWith: { id: string; name: string }[]
  // gcloud commands; empty without a service account.
  commands: { setup: string[]; cleanup: string[] }
  // false when the commands name YOUR_EMAIL for whoever runs sibot.
  botPrincipalKnown: boolean
  check: GCPCheck
  // How many running turns a save stopped.
  interrupted?: number
}

export interface GCPSettingsInput {
  serviceAccount: string
  services: Record<string, { enabled: boolean; settings: Record<string, string[]> }>
}
