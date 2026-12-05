import { currentLang } from "@/i18n/lang"
import type { Bot, PromptLanguage, SlackSetup, Thread } from "@/api/types"

export const SOCKET_MODE: SlackSetup = { transport: "socket", eventsUrl: "" }

// Slack app manifest for one sibot bot: app_mention only, over Socket Mode or
// to the bot service's events URL, as the server is set up. The history
// scopes are for reading the thread with conversations.replies when
// mentioned, not for receiving message events. Keep the scopes in step with
// README's "Slack app setup".
export function slackManifest(name: string, description: string, setup: SlackSetup = SOCKET_MODE) {
  const http = setup.transport === "http"
  return {
    display_information: {
      name,
      description: description || "Claude Managed Agents in Slack threads (sibot)",
    },
    features: {
      bot_user: { display_name: name, always_online: true },
    },
    oauth_config: {
      scopes: {
        bot: [
          "app_mentions:read",
          "channels:history",
          "groups:history",
          "channels:read",
          "groups:read",
          "chat:write",
          "users:read",
        ],
      },
    },
    settings: {
      event_subscriptions: {
        ...(http && setup.eventsUrl ? { request_url: setup.eventsUrl } : {}),
        bot_events: ["app_mention"],
      },
      interactivity: { is_enabled: false },
      org_deploy_enabled: false,
      socket_mode_enabled: !http,
      token_rotation_enabled: false,
    },
  }
}

// Opens Slack's create-app flow with the manifest filled in; the user only
// picks the workspace. Compact JSON keeps the URL short.
export function slackCreateAppURL(name: string, description: string, setup: SlackSetup = SOCKET_MODE): string {
  return (
    "https://api.slack.com/apps?new_app=1&manifest_json=" +
    encodeURIComponent(JSON.stringify(slackManifest(name, description, setup)))
  )
}

// Bare hostname, optionally with a leading "*." wildcard. No scheme, port or path.
const HOST_RE = /^(\*\.)?([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}$/

export function validateHost(raw: string): string | null {
  const h = raw.trim()
  if (!h) return "Enter a hostname."
  if (/^[a-z]+:\/\//i.test(h)) return "Remove the scheme (https://)."
  if (h.includes("/")) return "Remove the path."
  if (/:\d+$/.test(h)) return "Remove the port."
  if (h !== h.toLowerCase()) return "Use lowercase."
  if (h.includes("*") && !h.startsWith("*.")) return "Wildcards are only allowed as a leading \"*.\"."
  if (!HOST_RE.test(h)) return "Not a valid hostname."
  return null
}

const DURATION_RE = /^(\d+)(m|h|d)$/

export function durationMinutes(s: string): number | null {
  const m = DURATION_RE.exec(s.trim())
  if (!m) return null
  const n = Number(m[1])
  return m[2] === "m" ? n : m[2] === "h" ? n * 60 : n * 1440
}

export function validateIdleArchive(s: string): string | null {
  const min = durationMinutes(s)
  if (min === null) return "Use a number with m, h or d (e.g. 30m, 72h, 7d)."
  if (min < 1) return "Must be at least 1 minute."
  return null
}

export function slackPermalink(domain: string, t: Thread) {
  return `https://${domain}.slack.com/archives/${t.channelId}/p${t.threadTs.replace(".", "")}`
}

export function consoleSessionUrl(sessionId: string) {
  return `https://platform.claude.com/workspaces/default/sessions/${sessionId}`
}

export function consoleAgentUrl(agentId: string) {
  return `https://platform.claude.com/workspaces/default/agents/${agentId}`
}

export function timeAgo(iso: string, nowMs = Date.now()) {
  const rtf = new Intl.RelativeTimeFormat(currentLang(), { numeric: "auto" })
  const diff = (Date.parse(iso) - nowMs) / 1000
  const abs = Math.abs(diff)
  if (abs < 60) return rtf.format(Math.round(diff), "second")
  if (abs < 3600) return rtf.format(Math.round(diff / 60), "minute")
  if (abs < 86400) return rtf.format(Math.round(diff / 3600), "hour")
  return rtf.format(Math.round(diff / 86400), "day")
}

export function formatDate(iso: string) {
  return new Date(iso).toLocaleString(currentLang(), {
    year: "numeric",
    month: "short",
    day: "numeric",
    hour: "2-digit",
    minute: "2-digit",
  })
}

// answersNoOne says which of a bot's lists, under "only these", has nobody
// on it: such a bot answers no one.
export function answersNoOne(bot: Pick<Bot, "channelScope" | "channels" | "userScope" | "users">) {
  return {
    channels: bot.channelScope === "listed" && bot.channels.length === 0,
    users: bot.userScope === "listed" && bot.users.length === 0,
  }
}

// Each language by its own name, whatever the UI's language.
export const LANGUAGE_NAMES: Record<PromptLanguage, string> = { en: "English", ja: "日本語" }
