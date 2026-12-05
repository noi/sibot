import preview from "../../.storybook/preview"
import { reload } from "@/api/store"
import { AppAt } from "@/stories/app-at"
import { BOT_ID, ERROR_ID, INCOMPLETE_ID, LONG, LONG_ID, STOPPED_ID } from "@/stories/fixtures"
import { failingAfterFirst, failingApi, mockApi, pendingApi, serve } from "@/stories/handlers"

const meta = preview.meta({
  title: "Pages/Bot detail",
  component: AppAt,
  args: { path: `/bots/${BOT_ID}` },
})

const at = (id: string, tab?: string) => ({ path: `/bots/${id}${tab ? `?tab=${tab}` : ""}` })

export const Overview = meta.story({ args: at(BOT_ID, "overview") })
export const Agent = meta.story({ args: at(BOT_ID, "agent") })
export const Environment = meta.story({ args: at(BOT_ID, "environment") })
export const Memory = meta.story({ args: at(BOT_ID, "memory") })
export const Repositories = meta.story({ args: at(BOT_ID, "repositories") })
export const Access = meta.story({ args: at(BOT_ID, "access") })
export const SlackApp = meta.story({ args: at(BOT_ID, "slack") })
export const Others = meta.story({ args: at(BOT_ID, "others") })

// Stopped, its agent edited in the Console and pinned to an older version,
// open network, memory off, answering no one.
export const StoppedOverview = meta.story({ args: at(STOPPED_ID, "overview") })
export const StoppedAgent = meta.story({ args: at(STOPPED_ID, "agent") })
export const StoppedEnvironment = meta.story({ args: at(STOPPED_ID, "environment") })
export const StoppedRepositories = meta.story({ args: at(STOPPED_ID, "repositories") })

// Slack rejects the bot's token.
export const ErrorOverview = meta.story({ args: at(ERROR_ID, "overview") })
export const ErrorSlackApp = meta.story({ args: at(ERROR_ID, "slack") })

// Its Claude resources were never made; no Slack tokens yet.
export const IncompleteOverview = meta.story({ args: at(INCOMPLETE_ID, "overview") })
export const IncompleteAgent = meta.story({ args: at(INCOMPLETE_ID, "agent") })
export const IncompleteSlackApp = meta.story({ args: at(INCOMPLETE_ID, "slack") })

export const NotFound = meta.story({ args: at("00000000000000000000000000000000") })

export const NoGitHubApp = meta.story({
  args: at(BOT_ID, "repositories"),
  ...serve(() => mockApi({ githubApp: null })),
})

export const Loading = meta.story(serve(pendingApi))

export const ApiError = meta.story(serve(() => failingApi()))

// sibot stopped answering after the first load: the page keeps what it
// loaded and the sidebar says sibot can't be reached.
export const ReloadFailing = meta.story({
  ...serve(() => [...failingAfterFirst(), ...mockApi()]),
  play: async () => {
    await reload()
    await reload()
  },
})

// The Slack listings fail; the saved channels and users still show.
export const AccessListingError = meta.story({
  args: at(BOT_ID, "access"),
  ...serve(() => failingApi(502, "slack: ratelimited", ["bots/:id/slack/channels", "bots/:id/slack/users"])),
})

const long = serve(() => mockApi(LONG))

export const LongOverview = meta.story({ args: at(LONG_ID, "overview"), ...long })
export const LongAgent = meta.story({ args: at(LONG_ID, "agent"), ...long })
export const LongEnvironment = meta.story({ args: at(LONG_ID, "environment"), ...long })
export const LongMemory = meta.story({ args: at(LONG_ID, "memory"), ...long })
export const LongRepositories = meta.story({ args: at(LONG_ID, "repositories"), ...long })
export const LongAccess = meta.story({ args: at(LONG_ID, "access"), ...long })
export const LongSlackApp = meta.story({ args: at(LONG_ID, "slack"), ...long })
export const LongOthers = meta.story({ args: at(LONG_ID, "others"), ...long })
