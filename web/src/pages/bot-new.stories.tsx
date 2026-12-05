import { expect, userEvent, waitFor, within } from "storybook/test"

import preview from "../../.storybook/preview"
import { AppAt } from "@/stories/app-at"
import { defaults } from "@/stories/fixtures"
import { failingApi, mockApi, pendingApi, serve } from "@/stories/handlers"

const meta = preview.meta({
  title: "Pages/New bot",
  component: AppAt,
  args: { path: "/bots/new" },
})

// The wizard keeps its step in state, so the later steps are reached by
// filling in the earlier ones. Buttons are found by their English or
// Japanese label, whichever the toolbar picked.
const button = (el: HTMLElement, en: string, ja: string) =>
  within(el).findByRole("button", { name: new RegExp(`^(${en}|${ja})$`) })

const field = (el: HTMLElement, id: string) =>
  waitFor(() => {
    const f = el.querySelector<HTMLElement>(`#${id}`)
    if (!f) throw new Error(`no #${id} yet`)
    return f
  })

async function nameStep(el: HTMLElement, name = "support-bot", description = "") {
  await userEvent.type(await field(el, "name"), name)
  if (description) await userEvent.type(await field(el, "desc"), description)
  await userEvent.click(await button(el, "Next", "次へ"))
}

async function pasteTokens(el: HTMLElement) {
  await userEvent.type(await field(el, "botToken"), "xoxb-example")
  await userEvent.type(await field(el, "appToken"), "xapp-example")
  await userEvent.click(await button(el, "Verify tokens", "トークンを検証"))
}

async function slackStep(el: HTMLElement) {
  await pasteTokens(el)
  await within(el).findByText(/^(Tokens ok|トークンを確認しました)$/)
  await userEvent.click(await button(el, "Next", "次へ"))
}

export const NameStep = meta.story({})

export const NameInvalid = meta.story({
  play: async ({ canvasElement }) => {
    await nameStep(canvasElement, "Not Valid!")
    await expect(await within(canvasElement).findByText(/Lowercase/)).toBeVisible()
  },
})

export const SlackStep = meta.story({
  play: async ({ canvasElement }) => nameStep(canvasElement),
})

export const SlackStepOverHttp = meta.story({
  ...serve(() => mockApi({ defaults: { ...defaults, slack: { transport: "http", eventsUrl: "https://bot.example.com/slack/events" } } })),
  play: async ({ canvasElement }) => nameStep(canvasElement),
})

export const SlackTokensRejected = meta.story({
  ...serve(() => failingApi(400, "slack: invalid_auth", ["slack/verify"])),
  play: async ({ canvasElement }) => {
    await nameStep(canvasElement)
    await pasteTokens(canvasElement)
  },
})

export const AgentStep = meta.story({
  play: async ({ canvasElement }) => {
    await nameStep(canvasElement)
    await slackStep(canvasElement)
  },
})

export const AccessStep = meta.story({
  play: async ({ canvasElement }) => {
    await nameStep(canvasElement)
    await slackStep(canvasElement)
    await userEvent.click(await button(canvasElement, "Next", "次へ"))
  },
})

export const LongInput = meta.story({
  play: async ({ canvasElement }) =>
    nameStep(canvasElement, "a-bot-with-the-longest-name-allowed", "A description that goes on and on. ".repeat(4).trim()),
})

// Loading never finishes, so the wizard, which starts from the defaults,
// doesn't open.
export const Loading = meta.story(serve(pendingApi))

export const ApiError = meta.story(serve(() => failingApi()))
