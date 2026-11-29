import { useSyncExternalStore } from "react"

import * as seed from "./data"
import type {
  AgentTemplate,
  AllowedChannel,
  Bot,
  BotMemory,
  GitHubApp,
  GlobalSettings,
  Networking,
  SlackWorkspace,
  Thread,
} from "./types"

// In-memory stand-in for the future sibot API. Everything resets on reload.

export interface DB {
  bots: Bot[]
  threads: Thread[]
  settings: GlobalSettings
  templates: AgentTemplate[]
}

function shiftTimes<T>(v: T, deltaMs: number): T {
  if (Array.isArray(v)) return v.map((x) => shiftTimes(x, deltaMs)) as T
  if (v && typeof v === "object") {
    return Object.fromEntries(
      Object.entries(v).map(([k, x]) => [
        k,
        k.endsWith("At") && typeof x === "string" ? new Date(Date.parse(x) + deltaMs).toISOString() : shiftTimes(x, deltaMs),
      ]),
    ) as T
  }
  return v
}

let db: DB = shiftTimes(
  { bots: seed.bots, threads: seed.threads, settings: seed.globalSettings, templates: seed.templates },
  Date.now() - Date.parse(seed.MOCK_NOW),
)

const listeners = new Set<() => void>()

function subscribe(fn: () => void) {
  listeners.add(fn)
  return () => listeners.delete(fn)
}

function update(fn: (d: DB) => DB) {
  db = fn(db)
  listeners.forEach((l) => l())
}

export function useDB(): DB {
  return useSyncExternalStore(subscribe, () => db)
}

const now = () => new Date().toISOString()

function randomId(prefix: string) {
  const chars = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"
  let s = ""
  for (let i = 0; i < 24; i++) s += chars[Math.floor(Math.random() * chars.length)]
  return `${prefix}_01${s}`
}

function mapBot(d: DB, id: string, fn: (b: Bot) => Bot): DB {
  return { ...d, bots: d.bots.map((b) => (b.id === id ? fn(b) : b)) }
}

export interface NewBot {
  name: string
  description: string
  workspace: SlackWorkspace
  template: string
  model: string
  tools: string[]
  systemPrompt: string
  channels: AllowedChannel[]
}

export const actions = {
  updateBot(id: string, p: Partial<Bot>) {
    update((d) => mapBot(d, id, (b) => ({ ...b, ...p })))
  },

  // sibot creates the bot's agent, environment and memory store together.
  // The environment starts closed and the memory store starts detached.
  createBot(n: NewBot): string {
    const id = crypto.randomUUID().replaceAll("-", "")
    const t = now()
    const bot: Bot = {
      id,
      name: n.name,
      description: n.description,
      status: "stopped",
      workspace: n.workspace,
      agent: {
        id: randomId("agent"),
        name: `sibot-agent-${id}`,
        pinnedVersion: null,
        changedOutside: false,
        versions: [
          {
            version: 1,
            createdAt: t,
            summary: `Created from template ${n.template}`,
            model: n.model,
            tools: n.tools,
            systemPrompt: n.systemPrompt,
          },
        ],
      },
      environment: {
        id: randomId("env"),
        name: `sibot-env-${id}`,
        networking: { type: "limited", allowedHosts: [], allowPackageManagers: false, allowMcpServers: false },
        updatedAt: t,
      },
      memory: {
        id: randomId("memstore"),
        name: `sibot-memory-${id}`,
        enabled: false,
        access: "read_write",
        instructions: "",
        memories: [],
        versions: [{ version: 1, createdAt: t, change: "Created" }],
      },
      githubAppId: null,
      repositories: [],
      channels: n.channels,
      users: [],
      threadIdleArchive: null,
      credentials: {
        botTokenSet: true,
        appTokenSet: true,
        updatedAt: t,
        authTest: { ok: true, team: n.workspace, botUserId: "U09NEWBOT9", botUserName: n.name },
      },
      createdAt: t,
    }
    update((d) => ({ ...d, bots: [...d.bots, bot] }))
    return id
  },

  deleteBot(id: string) {
    update((d) => ({ ...d, bots: d.bots.filter((b) => b.id !== id) }))
  },

  saveAgentVersion(botId: string, p: { model: string; tools: string[]; systemPrompt: string; summary: string }): number {
    let version = 0
    update((d) =>
      mapBot(d, botId, (b) => {
        version = b.agent.versions[0].version + 1
        return {
          ...b,
          agent: {
            ...b.agent,
            changedOutside: false,
            versions: [{ version, createdAt: now(), ...p }, ...b.agent.versions],
          },
        }
      }),
    )
    return version
  },

  setPinnedVersion(botId: string, pinnedVersion: number | null) {
    update((d) => mapBot(d, botId, (b) => ({ ...b, agent: { ...b.agent, pinnedVersion } })))
  },

  updateNetworking(botId: string, networking: Networking) {
    update((d) => mapBot(d, botId, (b) => ({ ...b, environment: { ...b.environment, networking, updatedAt: now() } })))
  },

  updateMemory(botId: string, p: Partial<BotMemory>) {
    update((d) => mapBot(d, botId, (b) => ({ ...b, memory: { ...b.memory, ...p } })))
  },

  archiveThread(sessionId: string) {
    update((d) => ({
      ...d,
      threads: d.threads.map((t) => (t.sessionId === sessionId ? { ...t, status: "archived" } : t)),
    }))
  },

  addGitHubApp(app: GitHubApp) {
    update((d) => ({ ...d, settings: { ...d.settings, githubApps: [...d.settings.githubApps, app] } }))
  },
  updateGitHubApp(appId: number, p: Partial<GitHubApp>) {
    update((d) => ({
      ...d,
      settings: {
        ...d.settings,
        githubApps: d.settings.githubApps.map((a) => (a.appId === appId ? { ...a, ...p } : a)),
      },
    }))
  },
  removeGitHubApp(appId: number) {
    update((d) => ({
      ...d,
      settings: { ...d.settings, githubApps: d.settings.githubApps.filter((a) => a.appId !== appId) },
    }))
  },

  updateSettings(p: Partial<GlobalSettings>) {
    update((d) => ({ ...d, settings: { ...d.settings, ...p } }))
  },
}

export function botsUsingGitHubApp(d: DB, appId: number) {
  return d.bots.filter((b) => b.githubAppId === appId)
}

export function latestVersion(b: Bot) {
  return b.agent.versions[0]
}

// The version new sessions of this bot are created with.
export function effectiveVersion(b: Bot) {
  return b.agent.versions.find((v) => v.version === b.agent.pinnedVersion) ?? b.agent.versions[0]
}
