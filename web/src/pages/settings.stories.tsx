import preview from "../../.storybook/preview"
import { AppAt } from "@/stories/app-at"
import { githubApp, LONG } from "@/stories/fixtures"
import { failingApi, mockApi, pendingApi, serve } from "@/stories/handlers"

const meta = preview.meta({
  title: "Pages/Settings",
  component: AppAt,
  args: { path: "/settings" },
})

export const Default = meta.story({})

export const NoGitHubApp = meta.story(serve(() => mockApi({ githubApp: null })))

// sibot has the App but GitHub didn't answer for its installations.
export const GitHubAppUnreachable = meta.story(
  serve(() =>
    mockApi({
      githubApp: { ...githubApp, installations: [], error: "github: 401 Bad credentials: the App's private key was revoked" },
    }),
  ),
)

export const Loading = meta.story(serve(pendingApi))

export const ApiError = meta.story(serve(() => failingApi()))

export const LongInput = meta.story(
  serve(() =>
    mockApi({
      ...LONG,
      githubApp: {
        ...githubApp,
        slug: "an-example-github-app-with-a-very-long-slug-name",
        installations: [
          ...githubApp.installations,
          {
            id: 1002,
            account: "an-example-organization-with-a-very-long-account-name",
            accountType: "Organization",
            contents: "read",
            repositories: Array.from(
              { length: 30 },
              (_, i) => `an-example-organization-with-a-very-long-account-name/repository-${i + 1}`,
            ),
          },
        ],
      },
    }),
  ),
)
