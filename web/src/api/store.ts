import { useEffect, useSyncExternalStore } from "react"
import { toast } from "sonner"

import { request } from "./client"
import type {
  AgentVersion,
  AllowedChannel,
  AllowedUser,
  AuthTest,
  Bot,
  BotGCP,
  Defaults,
  GCPSettingsInput,
  GitHubApp,
  GlobalSettings,
  Networking,
  PromptLanguage,
  RepositoryBinding,
  Scope,
  SlackChannels,
  SlackUser,
  Thread,
} from "./types"

// A cache of what the admin API returned, shared by every screen. Each change
// goes to the API first; the cache takes what the API answers, never a guess.

export interface DB {
  // True once a reload has succeeded. Until then the lists are empty because
  // nothing has come yet, not because sibot has nothing, and the screens
  // say so instead of showing them.
  loaded: boolean
  // What the last request that failed said, until one succeeds.
  error: string | null
  bots: Bot[]
  threads: Thread[]
  settings: GlobalSettings
  defaults: Defaults | null
  // null until an admin registers sibot's one App.
  githubApp: GitHubApp | null
}

const EMPTY: DB = {
  loaded: false,
  error: null,
  bots: [],
  threads: [],
  settings: { threadIdleArchive: "72h", defaultModel: "" },
  defaults: null,
  githubApp: null,
}

let db = EMPTY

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
  // A status poll succeeding before the first load would clear that load's
  // error with nothing to show for it.
  if (!db.loaded) return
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

// The thread JSON the API sends (internal/admin); bots come as Bot.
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

// Forgets everything loaded, as a fresh page load would: Storybook calls it
// before each story so stories don't see each other's data. A reload still
// in flight is dropped: what it returns is ignored.
let generation = 0

export function resetDB() {
  generation++
  reloading = null
  update(() => EMPTY)
}

export function reload(): Promise<void> {
  reloading ??= (async () => {
    const gen = generation
    const apply = (fn: (d: DB) => DB) => gen === generation && update(fn)
    try {
      const [bots, threads, settings, defaults, githubApp] = await Promise.all([
        request<Bot[]>("GET", "bots"),
        request<ThreadJSON[]>("GET", "threads"),
        request<GlobalSettings>("GET", "settings"),
        request<Defaults>("GET", "defaults"),
        request<GitHubApp | null>("GET", "github/app"),
      ])
      const bs = bots
      apply((d) => ({
        ...d,
        loaded: true,
        error: null,
        bots: bs,
        threads: threads.map((t) => toThread(t, bs)),
        settings,
        defaults,
        githubApp,
      }))
    } catch (e) {
      apply((d) => ({ ...d, error: e instanceof Error ? e.message : String(e) }))
    } finally {
      if (gen === generation) reloading = null
    }
  })()
  return reloading
}

function putBot(bot: Bot): Bot {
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

// Empty appToken or signingSecret keeps the saved one when replacing a
// bot's tokens.
export interface Tokens {
  botToken: string
  appToken: string
  signingSecret: string
}

export interface NewBot {
  name: string
  description: string
  model: string
  tools: string[]
  prompt: string
  language: PromptLanguage
  channelScope: Scope
  userScope: Scope
  slack: Tokens
}

const bot = (id: string, rest = "") => `bots/${encodeURIComponent(id)}${rest}`

export const actions = {
  verifySlack: (t: Tokens) => request<AuthTest>("POST", "slack/verify", t),

  async createBot(n: NewBot): Promise<Bot> {
    return putBot(await request<Bot>("POST", "bots", n))
  },

  async updateBot(id: string, p: { name?: string; description?: string; threadIdleArchive?: string | null }) {
    const body = { ...p, threadIdleArchive: p.threadIdleArchive === null ? "" : p.threadIdleArchive }
    return putBot(await request<Bot>("PATCH", bot(id), body))
  },

  async startBot(id: string) {
    return putBot(await request<Bot>("POST", bot(id, "/start")))
  },

  async stopBot(id: string) {
    return putBot(await request<Bot>("POST", bot(id, "/stop")))
  },

  async repairBot(id: string) {
    return putBot(await request<Bot>("POST", bot(id, "/repair")))
  },

  async deleteBot(id: string, deleteMemory: boolean) {
    await request<void>("DELETE", bot(id, deleteMemory ? "?deleteMemory=true" : ""))
    update((d) => ({ ...d, bots: d.bots.filter((b) => b.id !== id), threads: d.threads.filter((t) => t.botId !== id) }))
  },

  async setSlackTokens(id: string, t: Tokens) {
    return putBot(await request<Bot>("PUT", bot(id, "/slack"), t))
  },

  testSlack: (id: string) => request<AuthTest>("POST", bot(id, "/slack/test")),

  async setChannels(id: string, scope: Scope, channels: AllowedChannel[]) {
    return putBot(await request<Bot>("PUT", bot(id, "/channels"), { scope, channels }))
  },

  async setUsers(id: string, scope: Scope, users: AllowedUser[]) {
    return putBot(await request<Bot>("PUT", bot(id, "/users"), { scope, users }))
  },

  // The server reuses a listing for a minute; reload asks it to list again.
  listSlackChannels: (id: string, reload = false) =>
    request<SlackChannels>("GET", bot(id, `/slack/channels${reload ? "?reload=true" : ""}`)),

  listSlackUsers: (id: string, reload = false) =>
    request<SlackUser[]>("GET", bot(id, `/slack/users${reload ? "?reload=true" : ""}`)),

  // baseVersion is the version the edit started from; the API refuses the
  // save if the agent has moved on since.
  async saveAgentVersion(
    id: string,
    p: Pick<AgentVersion, "model" | "tools" | "prompt" | "summary"> & { language: PromptLanguage },
    baseVersion: number,
  ): Promise<number> {
    const { version } = await request<{ version: number }>("POST", bot(id, "/agent/versions"), { ...p, baseVersion })
    putBot(await request<Bot>("GET", bot(id)))
    return version
  },

  async setPinnedVersion(id: string, version: number | null) {
    return putBot(await request<Bot>("PUT", bot(id, "/agent/pin"), { version }))
  },

  async updateNetworking(id: string, n: Networking) {
    return putBot(await request<Bot>("PUT", bot(id, "/environment/networking"), n))
  },

  getGCP: (id: string) => request<BotGCP>("GET", bot(id, "/gcp")),
  setGCP: (id: string, g: GCPSettingsInput) => request<BotGCP>("PUT", bot(id, "/gcp"), g),
  checkGCP: (id: string) => request<BotGCP>("POST", bot(id, "/gcp/check")),
  async updateMemory(id: string, m: { enabled: boolean; access: string; instructions: string }) {
    return putBot(await request<Bot>("PUT", bot(id, "/memory"), m))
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

  async setRepositories(id: string, p: { repositories: RepositoryBinding[] }) {
    return putBot(await request<Bot>("PUT", bot(id, "/repositories"), p))
  },

  // Registers the App, or replaces it with another one or the same one under
  // a new key.
  async saveGitHubApp(appId: number, privateKey: string) {
    const githubApp = await request<GitHubApp>("PUT", "github/app", { appId, privateKey })
    update((d) => ({ ...d, githubApp }))
    return githubApp
  },

  async replaceGitHubAppKey(privateKey: string) {
    const githubApp = await request<GitHubApp>("PUT", "github/app/key", { privateKey })
    update((d) => ({ ...d, githubApp }))
    return githubApp
  },

  async checkGitHubApp() {
    const githubApp = await request<GitHubApp | null>("GET", "github/app")
    update((d) => ({ ...d, githubApp }))
    return githubApp
  },

  async removeGitHubApp() {
    await request<void>("DELETE", "github/app")
    update((d) => ({ ...d, githubApp: null }))
  },
}

// The bots whose repositories go through the GitHub App; while there are
// any, the App can't be removed or replaced by another.
export function botsWithRepositories(d: DB) {
  return d.bots.filter((b) => b.repositories.length > 0)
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

export const MODELS = ["claude-opus-5-5", "claude-sonnet-5-5", "claude-haiku-5-5", "claude-fable-5-1"]
