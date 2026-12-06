// MSW handlers standing in for sibot's admin API (internal/admin). The
// client fetches api/<path> relative to the page, so each path is matched
// under any prefix.

import { delay, http, HttpResponse, type HttpHandler } from "msw"
import type { MswApi } from "msw-storybook-addon"

import type {
  AllowedChannel,
  AllowedUser,
  AuthTest,
  Bot,
  GCPSettingsInput,
  GitHubApp,
  GlobalSettings,
  Networking,
  RepositoryBinding,
  Scope,
} from "@/api/types"
import { fixtures, gcpFrom, gcpOff, githubApp as exampleApp, makeBot, workspace, type Fixtures } from "./fixtures"

const api = (path: string) => `*/api/${path}`

// How long the mock bot service takes to answer a GCP check.
const CHECK_DELAY = 4000

function notFound(what: string) {
  return HttpResponse.json({ error: `${what} not found` }, { status: 404 })
}

const okAuth: AuthTest = {
  ok: true,
  team: workspace,
  botUserId: "U0000BOT99",
  botUserName: "new-bot",
  appId: "A0000APP99",
}

// A small in-memory sibot: changes made in a story stick until the next
// story, so a save shows what the API would answer.
export function mockApi(p: Partial<Fixtures> = {}): HttpHandler[] {
  const s = structuredClone(fixtures(p))
  const find = (id: string) => s.bots.find((b) => b.id === id)
  const patch = (id: string, fn: (b: Bot) => Partial<Bot>) => {
    const b = find(id)
    if (!b) return notFound("bot")
    Object.assign(b, fn(b))
    return HttpResponse.json(b)
  }
  const body = async <T>(r: Request) => (await r.json()) as T
  const checkAsked = new Map<string, number>()

  return [
    http.get(api("bots"), () => HttpResponse.json(s.bots)),
    http.get(api("threads"), () => HttpResponse.json(s.threads)),
    http.get(api("settings"), () => HttpResponse.json(s.settings)),
    http.get(api("defaults"), () => HttpResponse.json(s.defaults)),
    http.get(api("github/app"), () => HttpResponse.json(s.githubApp)),
    http.get(api("status"), () =>
      HttpResponse.json(s.bots.map(({ id, enabled, status, statusMessage }) => ({ id, enabled, status, statusMessage }))),
    ),

    http.post(api("slack/verify"), () => HttpResponse.json(okAuth)),
    http.post(api("bots"), async ({ request }) => {
      const n = await body<{ name: string; description: string; channelScope: Scope; userScope: Scope }>(request)
      const id = crypto.randomUUID().replaceAll("-", "")
      const b = makeBot(id, {
        name: n.name,
        description: n.description,
        enabled: false,
        status: "stopped",
        channelScope: n.channelScope,
        channels: [],
        userScope: n.userScope,
        repositories: [],
      })
      s.bots.push(b)
      return HttpResponse.json(b)
    }),

    http.get(api("bots/:id"), ({ params }) => {
      const b = find(String(params.id))
      return b ? HttpResponse.json(b) : notFound("bot")
    }),
    http.patch(api("bots/:id"), async ({ params, request }) => {
      const p = await body<{ name?: string; description?: string; threadIdleArchive?: string }>(request)
      return patch(String(params.id), () => ({
        ...(p.name === undefined ? {} : { name: p.name }),
        ...(p.description === undefined ? {} : { description: p.description }),
        ...(p.threadIdleArchive === undefined ? {} : { threadIdleArchive: p.threadIdleArchive || null }),
      }))
    }),
    http.delete(api("bots/:id"), ({ params }) => {
      s.bots = s.bots.filter((b) => b.id !== params.id)
      return new HttpResponse(null, { status: 204 })
    }),
    http.post(api("bots/:id/start"), ({ params }) =>
      patch(String(params.id), () => ({ enabled: true, status: "running", statusMessage: undefined })),
    ),
    http.post(api("bots/:id/stop"), ({ params }) =>
      patch(String(params.id), () => ({ enabled: false, status: "stopped", statusMessage: undefined })),
    ),
    http.post(api("bots/:id/repair"), ({ params }) =>
      patch(String(params.id), (b) => {
        const { agent, environment, memory } = makeBot(b.id)
        return { agent, environment, memory, complete: true, problems: [] }
      }),
    ),
    http.put(api("bots/:id/slack"), ({ params }) =>
      patch(String(params.id), (b) => ({
        workspace,
        credentials: { ...b.credentials, botTokenSet: true, appTokenSet: true, updatedAt: new Date().toISOString(), authTest: okAuth },
      })),
    ),
    http.post(api("bots/:id/slack/test"), ({ params }) => {
      const b = find(String(params.id))
      return b ? HttpResponse.json(b.credentials.authTest ?? okAuth) : notFound("bot")
    }),
    http.get(api("bots/:id/slack/channels"), () => HttpResponse.json(s.slackChannels)),
    http.get(api("bots/:id/slack/users"), () => HttpResponse.json(s.slackUsers)),
    http.put(api("bots/:id/channels"), async ({ params, request }) => {
      const { scope, channels } = await body<{ scope: Scope; channels: AllowedChannel[] }>(request)
      return patch(String(params.id), () => ({ channelScope: scope, channels }))
    }),
    http.put(api("bots/:id/users"), async ({ params, request }) => {
      const { scope, users } = await body<{ scope: Scope; users: AllowedUser[] }>(request)
      return patch(String(params.id), () => ({ userScope: scope, users }))
    }),
    http.post(api("bots/:id/agent/versions"), async ({ params, request }) => {
      const v = await body<{ model: string; tools: string[]; prompt: string; summary: string }>(request)
      const b = find(String(params.id))
      if (!b?.agent) return notFound("agent")
      const latest = b.agent.versions[0]
      const version = latest.version + 1
      b.agent.versions.unshift({
        ...latest,
        ...v,
        version,
        createdAt: new Date().toISOString(),
        bySibot: true,
        systemPrompt: `${v.prompt}\n\n${b.agent.fixedPrompt}`,
      })
      b.agent.changedOutside = false
      return HttpResponse.json({ version })
    }),
    http.put(api("bots/:id/agent/pin"), async ({ params, request }) => {
      const { version } = await body<{ version: number | null }>(request)
      return patch(String(params.id), (b) => ({ agent: b.agent && { ...b.agent, pinnedVersion: version } }))
    }),
    http.put(api("bots/:id/environment/networking"), async ({ params, request }) => {
      const networking = await body<Networking>(request)
      return patch(String(params.id), (b) => ({ environment: b.environment && { ...b.environment, networking } }))
    }),
    http.put(api("bots/:id/memory"), async ({ params, request }) => {
      const m = await body<{ enabled: boolean; access: "read_write" | "read_only"; instructions: string }>(request)
      return patch(String(params.id), (b) => ({ memory: b.memory && { ...b.memory, ...m } }))
    }),
    http.get(api("bots/:id/gcp"), ({ params }) => {
      const id = String(params.id)
      if (!find(id)) return notFound("bot")
      const g = s.gcp[id] ?? gcpOff
      // The bot service answers a check a few seconds after it is asked.
      if (g.check.pending && Date.now() - (checkAsked.get(id) ?? 0) > CHECK_DELAY) {
        g.check = { ...g.check, pending: false, checkedAt: new Date().toISOString() }
      }
      return HttpResponse.json(g)
    }),
    http.put(api("bots/:id/gcp"), async ({ params, request }) => {
      const id = String(params.id)
      if (!find(id)) return notFound("bot")
      const in_ = await body<GCPSettingsInput>(request)
      const old = s.gcp[id] ?? gcpOff
      const off = old.services.some((x) => x.enabled && !in_.services[x.key]?.enabled)
      checkAsked.set(id, Date.now())
      s.gcp[id] = gcpFrom(in_, {
        sharedWith: old.sharedWith,
        botPrincipalKnown: old.botPrincipalKnown,
        check: { ...old.check, pending: in_.serviceAccount !== "" },
      })
      return HttpResponse.json({ ...s.gcp[id], interrupted: off ? 1 : 0 })
    }),
    http.post(api("bots/:id/gcp/check"), ({ params }) => {
      const id = String(params.id)
      const g = s.gcp[id]
      if (!g) return notFound("bot")
      checkAsked.set(id, Date.now())
      g.check = { ...g.check, pending: true }
      return HttpResponse.json(g)
    }),
    http.put(api("bots/:id/repositories"), async ({ params, request }) => {
      const { repositories } = await body<{ repositories: RepositoryBinding[] }>(request)
      return patch(String(params.id), () => ({ repositories }))
    }),

    http.post(api("threads/:sid/archive"), ({ params }) => {
      const t = s.threads.find((t) => t.sessionId === params.sid)
      if (!t) return notFound("thread")
      t.status = "archived"
      return new HttpResponse(null, { status: 204 })
    }),
    http.put(api("settings"), async ({ request }) => {
      s.settings = await body<GlobalSettings>(request)
      return HttpResponse.json(s.settings)
    }),

    http.put(api("github/app"), async ({ request }) => {
      const { appId } = await body<{ appId: number }>(request)
      s.githubApp = { ...exampleApp, appId, keyUpdatedAt: new Date().toISOString() } satisfies GitHubApp
      return HttpResponse.json(s.githubApp)
    }),
    http.put(api("github/app/key"), () => {
      if (!s.githubApp) return notFound("GitHub App")
      s.githubApp = { ...s.githubApp, keyUpdatedAt: new Date().toISOString() }
      return HttpResponse.json(s.githubApp)
    }),
    http.delete(api("github/app"), () => {
      s.githubApp = null
      return new HttpResponse(null, { status: 204 })
    }),
  ]
}

// A story's handlers, made afresh each time it renders so that changes from
// an earlier visit don't carry over. They take precedence over the default
// mockApi() that .storybook/preview.tsx sets up.
export function serve(handlers: () => HttpHandler[]) {
  return {
    beforeEach: ({ msw }: { msw: MswApi }) => {
      msw.use(...handlers())
    },
  }
}

// Requests to paths fail as sibot fails: a JSON body with the message.
export function failingApi(status = 500, error = "store: database is locked", paths = ["*"]): HttpHandler[] {
  return paths.map((p) => http.all(api(p), () => HttpResponse.json({ error }, { status })))
}

// Each request is answered by the handlers after these the first time and
// fails from then on, status polls always: the first load succeeds and the
// reloads after it fail, as when sibot goes away while a screen is open.
export function failingAfterFirst(status = 500, error = "store: database is locked"): HttpHandler[] {
  const seen = new Set<string>()
  return [
    http.all(api("*"), ({ request }) => {
      const key = `${request.method} ${new URL(request.url).pathname}`
      if (!seen.has(key) && !key.endsWith("/api/status")) {
        seen.add(key)
        return
      }
      return HttpResponse.json({ error }, { status })
    }),
  ]
}

// No request ever answers, to show what the screens show while loading.
export function pendingApi(): HttpHandler[] {
  return [
    http.all(api("*"), async () => {
      await delay("infinite")
      return new HttpResponse(null, { status: 204 })
    }),
  ]
}
