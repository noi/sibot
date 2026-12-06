// Made-up data for the stories. The repository is public: no real IDs,
// tokens or addresses here, only placeholders that look the part.

import type {
  AgentVersion,
  Bot,
  BotGCP,
  GCPSettingsInput,
  Defaults,
  GitHubApp,
  GlobalSettings,
  PromptLanguage,
  SlackChannels,
  SlackCredentials,
  SlackUser,
  SlackWorkspace,
  Thread,
} from "@/api/types"

// What GET api/threads sends: startedBy is a user ID, and there is no
// channel name; the store adds both from the bots.
export type ThreadJSON = Omit<Thread, "channelName" | "startedBy"> & { startedBy: string }

export interface Fixtures {
  bots: Bot[]
  threads: ThreadJSON[]
  settings: GlobalSettings
  defaults: Defaults
  githubApp: GitHubApp | null
  slackChannels: SlackChannels
  slackUsers: SlackUser[]
  // By bot ID; a bot missing here has no Google Cloud settings.
  gcp: Record<string, BotGCP>
}

const FIXED_VERSION = 3

const FIXED_PROMPTS: Record<PromptLanguage, string> = {
  en: "You are answering in a Slack thread. Keep replies short and use Slack's mrkdwn.",
  ja: "Slack のスレッドで回答しています。返信は短くし、Slack の mrkdwn を使ってください。",
}

const PROMPTS: Record<PromptLanguage, string> = {
  en: "You help the team with questions about its services.",
  ja: "チームのサービスに関する質問に答えます。",
}

export const workspace: SlackWorkspace = { teamId: "T0000EXAMPLE", name: "Example Inc", domain: "example-inc" }

const day = 86_400_000
// Relative to now, so "3 hours ago" stays true whenever the story is opened.
const ago = (ms: number) => new Date(Date.now() - ms).toISOString()

function version(n: number, p: Partial<AgentVersion> = {}): AgentVersion {
  const prompt = p.prompt ?? PROMPTS.en
  return {
    version: n,
    createdAt: ago((10 - n) * day),
    summary: n === 1 ? "Created by sibot" : `Edit ${n}`,
    bySibot: true,
    model: "claude-sonnet-5-5",
    tools: ["bash", "read", "grep", "web_fetch"],
    prompt,
    systemPrompt: `${prompt}\n\n${FIXED_PROMPTS.en}`,
    fixedVersion: FIXED_VERSION,
    fixedLanguage: "en",
    ...p,
  }
}

function credentials(botUserName: string, p: Partial<SlackCredentials> = {}): SlackCredentials {
  return {
    botTokenSet: true,
    appTokenSet: true,
    signingSecretSet: false,
    updatedAt: ago(20 * day),
    authTest: {
      ok: true,
      team: workspace,
      botUserId: "U0000BOT01",
      botUserName,
      appId: "A0000APP01",
    },
    ...p,
  }
}

// A running bot with everything set up; the others vary it.
export function makeBot(id: string, p: Partial<Bot> = {}): Bot {
  const name = p.name ?? "support-bot"
  return {
    id,
    name,
    description: "Answers questions about our services.",
    enabled: true,
    status: "running",
    workspace,
    agent: {
      id: `agent_${id.slice(0, 12)}`,
      name: `sibot-agent-${id}`,
      versions: [3, 2, 1].map((n) => version(n)),
      pinnedVersion: null,
      changedOutside: false,
      fixedOutdated: false,
      language: "en",
      fixedPrompt: FIXED_PROMPTS.en,
      fixedVersion: FIXED_VERSION,
    },
    environment: {
      id: `env_${id.slice(0, 12)}`,
      name: `sibot-env-${id}`,
      networking: {
        type: "limited",
        allowedHosts: ["api.example.com", "*.docs.example.com"],
        allowPackageManagers: true,
        allowMcpServers: false,
      },
    },
    memory: {
      id: `memstore_${id.slice(0, 12)}`,
      name: `sibot-memory-${id}`,
      enabled: true,
      access: "read_write",
      instructions: "Remember decisions the team makes in threads.",
      memories: [
        { path: "/decisions/2026-11.md", size: 2_340, updatedAt: ago(2 * day) },
        { path: "/people.md", size: 812, updatedAt: ago(9 * day) },
      ],
    },
    repositories: [
      {
        id: "repo_00000001",
        fullName: "example-org/handbook",
        installationId: 1001,
        permission: "read",
        checkout: null,
        mountPath: "",
      },
    ],
    channelScope: "listed",
    channels: [
      { id: "C0000000001", name: "help-desk" },
      { id: "C0000000002", name: "eng-questions" },
    ],
    userScope: "all",
    users: [],
    threadIdleArchive: null,
    credentials: credentials(name),
    complete: true,
    problems: [],
    createdAt: ago(30 * day),
    ...p,
  }
}

export const BOT_ID = "0a1b2c3d4e5f40718293a4b5c6d7e8f9"
export const STOPPED_ID = "1b2c3d4e5f6a40718293a4b5c6d7e8f0"
export const ERROR_ID = "2c3d4e5f6a7b40718293a4b5c6d7e8f1"
export const INCOMPLETE_ID = "3d4e5f6a7b8c40718293a4b5c6d7e8f2"
export const LONG_ID = "4e5f6a7b8c9d40718293a4b5c6d7e8f3"

const runningBot = makeBot(BOT_ID)

const stoppedBase = makeBot(STOPPED_ID)
const stoppedBot = makeBot(STOPPED_ID, {
  name: "research-bot",
  description: "",
  enabled: false,
  status: "stopped",
  agent: {
    ...stoppedBase.agent!,
    versions: [
      version(5, { bySibot: false, summary: "", model: "claude-opus-5-5" }),
      ...[4, 3, 2, 1].map((n) => version(n, { model: "claude-opus-5-5" })),
    ],
    pinnedVersion: 4,
    changedOutside: true,
  },
  environment: {
    ...stoppedBase.environment!,
    networking: { type: "unrestricted", allowedHosts: [], allowPackageManagers: false, allowMcpServers: false },
  },
  memory: { ...stoppedBase.memory!, enabled: false, memories: [] },
  repositories: [],
  channelScope: "all",
  userScope: "listed",
  users: [],
  threadIdleArchive: "24h",
})

const errorBot = makeBot(ERROR_ID, {
  name: "ops-bot",
  status: "error",
  statusMessage: "slack: invalid_auth",
  credentials: credentials("ops-bot", {
    authTest: {
      ok: false,
      team: workspace,
      botUserId: "",
      botUserName: "",
      appId: "",
      error: "invalid_auth",
    },
  }),
})

const incompleteBot = makeBot(INCOMPLETE_ID, {
  name: "draft-bot",
  enabled: false,
  status: "stopped",
  workspace: null,
  agent: null,
  environment: null,
  memory: null,
  repositories: [],
  channels: [],
  credentials: { botTokenSet: false, appTokenSet: false, signingSecretSet: false, updatedAt: null, authTest: null },
  complete: false,
  problems: ["environment sibot-env-3d4e5f6a7b8c40718293a4b5c6d7e8f2: not found"],
})

const longText = (s: string, n: number) => Array.from({ length: n }, () => s).join(" ")

const longBase = makeBot(LONG_ID)

// Every field at or past what the UI expects, to see what wraps and what
// overflows.
export const longBot = makeBot(LONG_ID, {
  name: "a-bot-with-the-longest-name-allowed",
  description: longText("A description that goes on and on.", 4),
  status: "error",
  statusMessage: longText("slack: connection closed unexpectedly while reconnecting;", 4),
  workspace: { ...workspace, name: "Example Incorporated International Holdings Workspace" },
  agent: {
    ...longBase.agent!,
    versions: [
      version(12, {
        summary: longText("Reworded the instructions for escalations.", 5),
        prompt: longText("Answer only from the handbook and say when you can't find the answer.", 30),
        tools: ["bash", "read", "write", "edit", "glob", "grep", "web_fetch", "web_search"],
      }),
      ...Array.from({ length: 11 }, (_, i) => version(11 - i)),
    ],
  },
  environment: {
    ...longBase.environment!,
    networking: {
      type: "limited",
      allowedHosts: [
        "a-very-long-subdomain-name-for-testing.internal-services.example.com",
        ...Array.from({ length: 14 }, (_, i) => `host-${i + 1}.example.com`),
      ],
      allowPackageManagers: true,
      allowMcpServers: true,
    },
  },
  memory: {
    ...longBase.memory!,
    instructions: longText("Keep notes about recurring questions and the answers the team agreed on.", 10),
    memories: Array.from({ length: 20 }, (_, i) => ({
      path: `/notes/${"deeply/nested/".repeat(4)}note-${i + 1}-with-a-long-file-name.md`,
      size: 1_000 * (i + 1),
      updatedAt: ago(i * day),
    })),
  },
  repositories: [
    {
      id: "repo_00000002",
      fullName: "example-organization-with-a-long-name/a-repository-with-a-very-long-name",
      installationId: 1001,
      permission: "write",
      checkout: { type: "branch", name: "feature/a-branch-name-that-keeps-going-and-going" },
      mountPath: "/workspace/some/deeply/nested/mount/path/for/the/repository",
    },
    {
      id: "repo_00000003",
      fullName: "example-org/handbook",
      installationId: 1001,
      permission: "read",
      checkout: { type: "commit", sha: "0123456789abcdef0123456789abcdef01234567" },
      mountPath: "",
    },
  ],
  channels: Array.from({ length: 25 }, (_, i) => ({
    id: `C00000001${String(i).padStart(2, "0")}`,
    name: i === 0 ? "a-channel-name-that-uses-all-eighty-characters-slack-allows-for-a-channel-name-x" : `channel-${i + 1}`,
  })),
  userScope: "listed",
  users: Array.from({ length: 25 }, (_, i) => ({
    id: `U00000001${String(i).padStart(2, "0")}`,
    name: i === 0 ? "someone.with.a.very.long.slack.handle.indeed" : `user${i + 1}`,
  })),
  problems: [longText("memory store sibot-memory-4e5f6a7b8c9d40718293a4b5c6d7e8f3: 503 Service Unavailable;", 3)],
})

export const defaults: Defaults = {
  slack: { transport: "socket", eventsUrl: "" },
  model: "claude-sonnet-5-5",
  tools: ["bash", "read", "grep", "web_fetch"],
  knownTools: ["bash", "read", "write", "edit", "glob", "grep", "web_fetch", "web_search"],
  languages: ["en", "ja"],
  prompts: PROMPTS,
  fixedPrompts: FIXED_PROMPTS,
  fixedVersion: FIXED_VERSION,
}

export const githubApp: GitHubApp = {
  appId: 100001,
  slug: "example-sibot",
  privateKeySet: true,
  keyUpdatedAt: ago(40 * day),
  installations: [
    {
      id: 1001,
      account: "example-org",
      accountType: "Organization",
      contents: "write",
      repositories: ["example-org/handbook", "example-org/services", "example-org/infra"],
    },
  ],
}

function thread(i: number, botId: string, p: Partial<ThreadJSON> = {}): ThreadJSON {
  const startedAt = ago((i + 1) * 5 * 3_600_000)
  return {
    sessionId: `sesn_${String(i).padStart(24, "0")}`,
    botId,
    teamId: workspace.teamId,
    channelId: "C0000000001",
    // A Slack ts is the message's Unix time.
    threadTs: `${Math.floor(Date.parse(startedAt) / 1000)}.000100`,
    startedBy: "U0000000001",
    status: "active",
    turns: (i * 3) % 11 + 1,
    startedAt,
    lastActivityAt: ago(i * 3_600_000 + 60_000),
    ...p,
  }
}

const threads: ThreadJSON[] = [
  thread(0, BOT_ID),
  thread(1, BOT_ID, { channelId: "C0000000002", startedBy: "U0000000002" }),
  thread(2, ERROR_ID, { status: "archived" }),
  thread(3, BOT_ID, { status: "archived", channelId: "C0000000099" }),
  thread(4, STOPPED_ID, { turns: 42 }),
]

export const slackChannels: SlackChannels = {
  channels: [
    { id: "C0000000001", name: "help-desk", isPrivate: false },
    { id: "C0000000002", name: "eng-questions", isPrivate: false },
    { id: "C0000000003", name: "random", isPrivate: false },
    { id: "C0000000004", name: "leadership", isPrivate: true },
  ],
  includesPrivate: true,
}

export const slackUsers: SlackUser[] = [
  { id: "U0000000001", name: "alex", displayName: "Alex Example" },
  { id: "U0000000002", name: "sam", displayName: "Sam Sample" },
  { id: "U0000000003", name: "kim", displayName: "Kim Placeholder" },
]

// Google Cloud: what internal/admin's gcp.go would answer.

export const INVESTIGATE_SA = "sibot-investigate@example-sa-project.iam.gserviceaccount.com"
const BOT_SA = "sibot-bot@example-sibot-project.iam.gserviceaccount.com"

const CATALOG = [
  { key: "logging", host: "logging.googleapis.com", fields: [{ key: "projects", multiple: true, resource: "project", role: "roles/logging.viewer" }] },
  {
    key: "bigquery",
    host: "bigquery.googleapis.com",
    fields: [
      { key: "job_project", multiple: false, resource: "project", role: "roles/bigquery.jobUser" },
      { key: "data_projects", multiple: true, resource: "project", role: "roles/bigquery.dataViewer" },
    ],
  },
]

// gcpFrom builds the answer for saved settings, commands included.
export function gcpFrom(in_: GCPSettingsInput, p: Partial<BotGCP> = {}): BotGCP {
  const sa = in_.serviceAccount
  const services = CATALOG.map((c) => ({
    key: c.key,
    host: c.host,
    enabled: in_.services[c.key]?.enabled ?? false,
    fields: c.fields.map((f) => ({ ...f, values: in_.services[c.key]?.settings[f.key] ?? [] })),
  }))
  const setup: string[] = []
  if (sa) {
    const [name, rest] = sa.split("@")
    const project = rest.replace(".iam.gserviceaccount.com", "")
    setup.push(`gcloud iam service-accounts create ${name} --project=${project} --display-name="sibot investigation"`)
    for (const s of services.filter((s) => s.enabled))
      for (const f of s.fields)
        for (const v of f.values)
          setup.push(`gcloud projects add-iam-policy-binding ${v} --member=serviceAccount:${sa} --role=${f.role} --condition=None`)
    const member = p.botPrincipalKnown === false ? "user:YOUR_EMAIL" : `serviceAccount:${BOT_SA}`
    setup.push(
      `gcloud iam service-accounts add-iam-policy-binding ${sa} --project=${project} --member=${member} --role=roles/iam.serviceAccountTokenCreator`,
    )
  }
  return {
    serviceAccount: sa,
    services,
    sharedWith: [],
    commands: { setup, cleanup: [] },
    botPrincipalKnown: true,
    check: { pending: false, checkedAt: null, error: "", findings: [], turnError: "", turnErrorAt: null },
    ...p,
  }
}

export const gcpOff = gcpFrom({ serviceAccount: "", services: {} })

const bothOn: GCPSettingsInput = {
  serviceAccount: INVESTIGATE_SA,
  services: {
    logging: { enabled: true, settings: { projects: ["example-app-prod", "example-app-stg"] } },
    bigquery: { enabled: true, settings: { job_project: ["example-analytics"], data_projects: ["example-analytics", "example-app-prod"] } },
  },
}

const checked = { pending: false, checkedAt: ago(5 * 60_000), error: "", findings: [], turnError: "", turnErrorAt: null }

export const gcpOn = gcpFrom(bothOn, { check: checked })

// BigQuery turned off, its roles still granted; Logging lacks a role on
// one project.
export const gcpFindings = gcpFrom(
  { ...bothOn, services: { ...bothOn.services, bigquery: { ...bothOn.services.bigquery, enabled: false } } },
  {
    commands: {
      setup: [],
      cleanup: [
        `gcloud projects remove-iam-policy-binding example-analytics --member=serviceAccount:${INVESTIGATE_SA} --role=roles/bigquery.jobUser`,
        `gcloud projects remove-iam-policy-binding example-analytics --member=serviceAccount:${INVESTIGATE_SA} --role=roles/bigquery.dataViewer`,
      ],
    },
    check: {
      ...checked,
      findings: [
        {
          service: "logging",
          field: "projects",
          resource: "example-app-stg",
          missing: ["logging.logEntries.list"],
          unneeded: [],
          error: "",
        },
        {
          service: "bigquery",
          field: "job_project",
          resource: "example-analytics",
          missing: [],
          unneeded: ["bigquery.jobs.create"],
          error: "",
        },
        {
          service: "bigquery",
          field: "data_projects",
          resource: "example-analytics",
          missing: [],
          unneeded: ["bigquery.datasets.get", "bigquery.tables.list", "bigquery.tables.getData"],
          error: "",
        },
      ],
    },
  },
)
// The setup commands are the ones for what is on.
gcpFindings.commands.setup = gcpFrom({
  ...bothOn,
  services: { logging: bothOn.services.logging },
}).commands.setup

export const gcpPending = gcpFrom(bothOn, { check: { ...checked, pending: true } })

const denied =
  "gcp: generate access token for " +
  INVESTIGATE_SA +
  ": 403 Forbidden: Permission 'iam.serviceAccounts.getAccessToken' denied on resource (or it may not exist)."

export const gcpTokenFailing = gcpFrom(bothOn, {
  check: { ...checked, error: denied, turnError: denied, turnErrorAt: ago(20 * 60_000) },
})

export const gcpShared = gcpFrom(bothOn, {
  check: checked,
  sharedWith: [
    { id: STOPPED_ID, name: "ops-bot" },
    { id: ERROR_ID, name: "broken-bot" },
  ],
})

export const gcpLocal = gcpFrom(bothOn, { check: checked, botPrincipalKnown: false })

export function fixtures(p: Partial<Fixtures> = {}): Fixtures {
  return {
    bots: [runningBot, stoppedBot, errorBot, incompleteBot],
    threads,
    settings: { threadIdleArchive: "72h", defaultModel: "claude-sonnet-5-5" },
    defaults,
    githubApp,
    slackChannels,
    slackUsers,
    gcp: { [BOT_ID]: gcpOn },
    ...p,
  }
}

export const EMPTY: Partial<Fixtures> = { bots: [], threads: [], githubApp: null }

export const LONG: Partial<Fixtures> = {
  bots: [longBot, ...fixtures().bots],
  threads: [
    ...threads,
    ...Array.from({ length: 40 }, (_, i) =>
      thread(i + 5, LONG_ID, {
        channelId: "C0000000100",
        startedBy: "U0000000100",
        turns: 1000 + i,
        status: i % 3 ? "active" : "archived",
      }),
    ),
  ],
  slackChannels: {
    channels: longBot.channels.map((c) => ({ ...c, isPrivate: false })),
    includesPrivate: false,
  },
  slackUsers: longBot.users.map((u) => ({ ...u, displayName: `${u.name} ${"Longname ".repeat(4)}`.trim() })),
}

