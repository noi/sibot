import { useEffect, useSyncExternalStore } from "react"
import { toast } from "sonner"

import { ApiError, request } from "./client"
import type {
  AgentVersion,
  AllowedChannel,
  AllowedUser,
  AuthTest,
  Bot,
  Defaults,
  GitHubApp,
  GlobalSettings,
  Networking,
  RepositoryBinding,
  Thread,
} from "./types"

// A cache of what the admin API returned, shared by every screen. Each change
// goes to the API first; the cache takes what the API answers, never a guess.

export interface DB {
  loaded: boolean
  error: string | null
  bots: Bot[]
  threads: Thread[]
  settings: GlobalSettings
  defaults: Defaults | null
  githubApps: GitHubApp[]
}

let db: DB = {
  loaded: false,
  error: null,
  bots: [],
  threads: [],
  settings: { threadIdleArchive: "72h", defaultModel: "" },
  defaults: null,
  githubApps: [],
}

const listeners = new Set<() => void>()

function subscribe(fn: () => void) {
  listeners.add(fn)
  return () => listeners.delete(fn)
}

function update(fn: (d: DB) => DB) {
  db = fn(db)
  listeners.forEach((l) => l())
}

// Bot states change on the server (a connection drops, a bot comes up), and
// threads come and go, so the screens poll while they are visible: the
// bots' states often, since that costs sibot nothing, and everything else,
// which costs it calls to the Claude API for every bot, rarely.
const STATUS_POLL_MS = 5_000
const RELOAD_POLL_MS = 60_000

let users = 0
let timers: ReturnType<typeof setInterval>[] = []

function visible() {
  return document.visibilityState === "visible"
}

export function useDB(): DB {
  useEffect(() => {
    if (users++ === 0) {
      if (!db.loaded) void reload()
      timers = [
        setInterval(() => visible() && void pollStatus(), STATUS_POLL_MS),
        setInterval(() => visible() && void reload(), RELOAD_POLL_MS),
      ]
    }
    return () => {
      if (--users === 0) timers.forEach(clearInterval)
    }
  }, [])
  return useSyncExternalStore(subscribe, () => db)
}

interface StatusJSON {
  id: string
  enabled: boolean
  status: Bot["status"]
  statusMessage?: string
}

async function pollStatus() {
  try {
    const st = await request<StatusJSON[]>("GET", "status")
    const by = new Map(st.map((s) => [s.id, s]))
    update((d) => ({
      ...d,
      error: null,
      bots: d.bots.map((b) => {
        const s = by.get(b.id)
        if (!s || (s.status === b.status && s.enabled === b.enabled && s.statusMessage === b.statusMessage)) return b
        return { ...b, enabled: s.enabled, status: s.status, statusMessage: s.statusMessage }
      }),
    }))
  } catch (e) {
    update((d) => ({ ...d, error: e instanceof Error ? e.message : String(e) }))
  }
}

// The JSON the API sends; see internal/admin/views.go.
type BotJSON = Omit<Bot, "githubAppId" | "repositories"> & {
  githubAppId?: number | null
  repositories?: RepositoryBinding[]
}

interface ThreadJSON {
  sessionId: string
  botId: string
  teamId: string
  channelId: string
  threadTs: string
  startedBy: string
  turns: number
  status: Thread["status"]
  startedAt: string
  lastActivityAt: string
}

function toBot(b: BotJSON): Bot {
  return { ...b, githubAppId: b.githubAppId ?? null, repositories: b.repositories ?? [] }
}

function toThread(t: ThreadJSON, bots: Bot[]): Thread {
  const bot = bots.find((b) => b.id === t.botId)
  const user = bot?.users.find((u) => u.id === t.startedBy)
  return {
    ...t,
    channelName: bot?.channels.find((c) => c.id === t.channelId)?.name || t.channelId,
    startedBy: { id: t.startedBy, name: user?.name || t.startedBy },
  }
}

let reloading: Promise<void> | null = null

export function reload(): Promise<void> {
  reloading ??= (async () => {
    try {
      const [bots, threads, settings, defaults, githubApps] = await Promise.all([
        request<BotJSON[]>("GET", "bots"),
        request<ThreadJSON[]>("GET", "threads"),
        request<GlobalSettings>("GET", "settings"),
        request<Defaults>("GET", "defaults"),
        request<GitHubApp[]>("GET", "github/apps").catch((e) => {
          // Until the server knows GitHub Apps, there are none.
          if (e instanceof ApiError && e.status === 404) return []
          throw e
        }),
      ])
      const bs = bots.map(toBot)
      update((d) => ({
        ...d,
        loaded: true,
        error: null,
        bots: bs,
        threads: threads.map((t) => toThread(t, bs)),
        settings,
        defaults,
        githubApps,
      }))
    } catch (e) {
      update((d) => ({ ...d, loaded: true, error: e instanceof Error ? e.message : String(e) }))
    } finally {
      reloading = null
    }
  })()
  return reloading
}

function putBot(b: BotJSON): Bot {
  const bot = toBot(b)
  update((d) => ({
    ...d,
    bots: d.bots.some((x) => x.id === bot.id) ? d.bots.map((x) => (x.id === bot.id ? bot : x)) : [...d.bots, bot],
  }))
  return bot
}

// perform runs a change and reports how it went: ok's message on success,
// the API's own message on failure. It resolves to the result, or undefined
// after a failure.
export async function perform<T>(fn: () => Promise<T>, ok?: string | ((v: T) => string)): Promise<T | undefined> {
  try {
    const v = await fn()
    if (ok) toast.success(typeof ok === "string" ? ok : ok(v))
    return v
  } catch (e) {
    toast.error(e instanceof Error ? e.message : String(e))
    return undefined
  }
}

export interface Tokens {
  botToken: string
  appToken: string
}

export interface NewBot {
  name: string
  description: string
  model: string
  tools: string[]
  prompt: string
  channels: AllowedChannel[]
  slack: Tokens
}

const bot = (id: string, rest = "") => `bots/${encodeURIComponent(id)}${rest}`

export const actions = {
  verifySlack: (t: Tokens) => request<AuthTest>("POST", "slack/verify", t),

  async createBot(n: NewBot): Promise<Bot> {
    return putBot(await request<BotJSON>("POST", "bots", n))
  },

  async updateBot(id: string, p: { name?: string; description?: string; threadIdleArchive?: string | null }) {
    const body = { ...p, threadIdleArchive: p.threadIdleArchive === null ? "" : p.threadIdleArchive }
    return putBot(await request<BotJSON>("PATCH", bot(id), body))
  },

  async startBot(id: string) {
    return putBot(await request<BotJSON>("POST", bot(id, "/start")))
  },

  async stopBot(id: string) {
    return putBot(await request<BotJSON>("POST", bot(id, "/stop")))
  },

  async repairBot(id: string) {
    return putBot(await request<BotJSON>("POST", bot(id, "/repair")))
  },

  async deleteBot(id: string, deleteMemory: boolean) {
    await request<void>("DELETE", bot(id, deleteMemory ? "?deleteMemory=true" : ""))
    update((d) => ({ ...d, bots: d.bots.filter((b) => b.id !== id), threads: d.threads.filter((t) => t.botId !== id) }))
  },

  async setSlackTokens(id: string, t: Tokens) {
    return putBot(await request<BotJSON>("PUT", bot(id, "/slack"), t))
  },

  testSlack: (id: string) => request<AuthTest>("POST", bot(id, "/slack/test")),

  async setChannels(id: string, channels: AllowedChannel[]) {
    return putBot(await request<BotJSON>("PUT", bot(id, "/channels"), channels))
  },

  async setUsers(id: string, users: AllowedUser[]) {
    return putBot(await request<BotJSON>("PUT", bot(id, "/users"), users))
  },

  // baseVersion is the version the edit started from; the API refuses the
  // save if the agent has moved on since.
  async saveAgentVersion(
    id: string,
    p: Pick<AgentVersion, "model" | "tools" | "prompt" | "summary">,
    baseVersion: number,
  ): Promise<number> {
    const { version } = await request<{ version: number }>("POST", bot(id, "/agent/versions"), { ...p, baseVersion })
    putBot(await request<BotJSON>("GET", bot(id)))
    return version
  },

  async setPinnedVersion(id: string, version: number | null) {
    return putBot(await request<BotJSON>("PUT", bot(id, "/agent/pin"), { version }))
  },

  async updateNetworking(id: string, n: Networking) {
    return putBot(await request<BotJSON>("PUT", bot(id, "/environment/networking"), n))
  },

  async updateMemory(id: string, m: { enabled: boolean; access: string; instructions: string }) {
    return putBot(await request<BotJSON>("PUT", bot(id, "/memory"), m))
  },

  async archiveThread(sessionId: string) {
    await request<void>("POST", `threads/${encodeURIComponent(sessionId)}/archive`)
    update((d) => ({
      ...d,
      threads: d.threads.map((t) => (t.sessionId === sessionId ? { ...t, status: "archived" } : t)),
    }))
  },

  async updateSettings(s: GlobalSettings) {
    const settings = await request<GlobalSettings>("PUT", "settings", s)
    update((d) => ({ ...d, settings }))
    void reload()
    return settings
  },

  async setRepositories(id: string, p: { githubAppId: number | null; repositories: RepositoryBinding[] }) {
    return putBot(await request<BotJSON>("PUT", bot(id, "/repositories"), p))
  },

  async addGitHubApp(appId: number, privateKey: string) {
    const app = await request<GitHubApp>("POST", "github/apps", { appId, privateKey })
    update((d) => ({ ...d, githubApps: [...d.githubApps.filter((a) => a.appId !== app.appId), app] }))
    return app
  },

  async replaceGitHubAppKey(appId: number, privateKey: string) {
    const app = await request<GitHubApp>("PUT", `github/apps/${appId}/key`, { privateKey })
    update((d) => ({ ...d, githubApps: d.githubApps.map((a) => (a.appId === appId ? app : a)) }))
    return app
  },

  async checkGitHubApp(appId: number) {
    const app = await request<GitHubApp>("GET", `github/apps/${appId}`)
    update((d) => ({ ...d, githubApps: d.githubApps.map((a) => (a.appId === appId ? app : a)) }))
    return app
  },

  async removeGitHubApp(appId: number) {
    await request<void>("DELETE", `github/apps/${appId}`)
    update((d) => ({ ...d, githubApps: d.githubApps.filter((a) => a.appId !== appId) }))
  },
}

export function botsUsingGitHubApp(d: DB, appId: number) {
  return d.bots.filter((b) => b.githubAppId === appId)
}

export function latestVersion(b: Bot): AgentVersion | undefined {
  return b.agent?.versions[0]
}

// The version new sessions of this bot are created with.
export function effectiveVersion(b: Bot): AgentVersion | undefined {
  const a = b.agent
  if (!a) return undefined
  return a.versions.find((v) => v.version === a.pinnedVersion) ?? a.versions[0]
}

// GITHUB turns on the GitHub App and repository screens; the server side
// comes in the next change.
export const GITHUB = false

export const MODELS = ["claude-opus-5-5", "claude-sonnet-5-5", "claude-haiku-5-5", "claude-fable-5-1"]
