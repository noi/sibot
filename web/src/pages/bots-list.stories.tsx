import preview from "../../.storybook/preview"
import { reload } from "@/api/store"
import { AppAt } from "@/stories/app-at"
import { EMPTY, LONG } from "@/stories/fixtures"
import { failingAfterFirst, failingApi, mockApi, pendingApi, serve } from "@/stories/handlers"

const meta = preview.meta({
  title: "Pages/Bots list",
  component: AppAt,
  args: { path: "/bots" },
})

export const Default = meta.story({})

export const Empty = meta.story(serve(() => mockApi(EMPTY)))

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

export const LongInput = meta.story(serve(() => mockApi(LONG)))
