import preview from "../../.storybook/preview"
import { AppAt } from "@/stories/app-at"
import { BOT_ID, EMPTY, LONG } from "@/stories/fixtures"
import { failingApi, mockApi, pendingApi, serve } from "@/stories/handlers"

const meta = preview.meta({
  title: "Pages/Threads",
  component: AppAt,
  args: { path: "/threads" },
})

export const Default = meta.story({})

export const FilteredByBot = meta.story({ args: { path: `/threads?bot=${BOT_ID}&status=active` } })

export const Empty = meta.story(serve(() => mockApi(EMPTY)))

export const Loading = meta.story(serve(pendingApi))

export const ApiError = meta.story(serve(() => failingApi()))

export const LongInput = meta.story(serve(() => mockApi(LONG)))
