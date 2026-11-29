// sibot's own records (bots, threads, settings) plus, per bot, the Claude
// Managed Agents resources sibot creates for it: one agent, one environment
// and one memory store, named sibot-{agent,env,memory}-<bot id>.

export type BotStatus = "running" | "stopped" | "error"

export type ChannelMode = "thread"

export interface AllowedChannel {
  id: string
  name: string
  mode: ChannelMode
}

export interface AllowedUser {
  id: string
  name: string
}

export interface SlackWorkspace {
  teamId: string
  name: string
  domain: string
}

export interface SlackCredentials {
  botTokenSet: boolean
  appTokenSet: boolean
  updatedAt: string | null
  authTest: {
    ok: boolean
    team: SlackWorkspace
    botUserId: string
    botUserName: string
    error?: string
  } | null
}

export interface AgentVersion {
  version: number
  createdAt: string
  summary: string
  model: string
  tools: string[]
  systemPrompt: string
}

export interface BotAgent {
  id: string
  name: string
  // versions[0] is the newest.
  versions: AgentVersion[]
  // null means "latest": each new session picks the newest version.
  pinnedVersion: number | null
  // The newest version wasn't made by sibot (someone edited it in the Console).
  changedOutside: boolean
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
  networking: Networking
  updatedAt: string
}

export type MemoryAccess = "read_write" | "read_only"

export interface Memory {
  path: string
  content: string
  updatedAt: string
}

export interface MemoryStoreVersion {
  version: number
  createdAt: string
  change: string
}

export interface BotMemory {
  id: string
  name: string
  // The store always exists; only an enabled one is attached to sessions.
  enabled: boolean
  access: MemoryAccess
  instructions: string
  memories: Memory[]
  versions: MemoryStoreVersion[]
}

export type RepoPermission = "read" | "write"

// A github_repository session resource. sibot mints its authorization_token
// from the bot's GitHub App per session, scoped to this repository and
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
  status: BotStatus
  statusMessage?: string
  workspace: SlackWorkspace
  agent: BotAgent
  environment: BotEnvironment
  memory: BotMemory
  // At most one App per bot, so what a bot can reach is bounded by that App's
  // installations on GitHub. null when the bot binds no repositories.
  githubAppId: number | null
  repositories: RepositoryBinding[]
  channels: AllowedChannel[]
  users: AllowedUser[]
  // null inherits the global default.
  threadIdleArchive: string | null
  credentials: SlackCredentials
  createdAt: string
}

export type ThreadStatus = "active" | "archived"

export interface Thread {
  sessionId: string
  botId: string
  channelId: string
  channelName: string
  threadTs: string
  startedBy: AllowedUser
  title: string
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
}

// A starting point for a new bot's agent, imported from agents/*.md.
export interface AgentTemplate {
  name: string
  description: string
  model: string
  tools: string[]
  systemPrompt: string
}

export interface GlobalSettings {
  // Each bot uses at most one App. Empty until an admin registers one;
  // repositories can't be bound before.
  githubApps: GitHubApp[]
  threadIdleArchive: string
  defaultModel: string
}
