import preview from "../../.storybook/preview"
import { AppAt } from "@/stories/app-at"
import { EMPTY, LONG } from "@/stories/fixtures"
import { failingApi, mockApi, pendingApi, serve } from "@/stories/handlers"

const meta = preview.meta({
  title: "Pages/Bots list",
  component: AppAt,
  args: { path: "/bots" },
})

export const Default = meta.story({})

export const Empty = meta.story(serve(() => mockApi(EMPTY)))

export const Loading = meta.story(serve(pendingApi))

export const ApiError = meta.story(serve(() => failingApi()))

export const LongInput = meta.story(serve(() => mockApi(LONG)))
