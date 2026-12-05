# sibot admin UI

Static SPA for managing sibot bots and their Claude Managed Agents resources.
It is embedded into the Go binary (`web/embed.go`, `go:embed`) and served by
`sibot run` at `/`, so it uses hash routing and relative asset paths and works
from any URL path. It talks only to sibot's admin API (`/api/`,
`internal/admin`); sibot talks to Slack and the Anthropic API.

Build it before building sibot, or the binary has no UI (it says so at `/`).
`dist/` is committed holding only `.gitkeep`, which `public/.gitkeep` puts back
on every build, so `go build` works either way.

Each bot owns one agent, one environment and one memory store, which sibot
creates for it and names `sibot-{agent,env,memory}-<bot id>` (the bot id is a
UUID without hyphens). They are edited on the bot's tabs; there are no
separate screens for Claude resources.

Stack: React, TypeScript, Vite, shadcn/ui (Tailwind, Radix), TanStack Table,
react-hook-form and zod.

```sh
npm install
npm run dev        # http://localhost:5173, proxying /api to a `sibot run` on 127.0.0.1:8484
npm run typecheck
npm run lint
npm run build      # writes dist/, which the next `go build` embeds
npm run storybook  # http://127.0.0.1:6006, every screen on mock data (make storybook)
npm run build-storybook  # writes storybook-static/ (make storybook-build)
```

Layout:

- `src/pages/`: one file per screen (bots list, bot detail, new bot wizard, threads, settings)
- `src/components/bot/`: the bot detail tabs (agent, environment, memory, repositories)
- `src/components/app/`: shared app components (layout, tables, Slack and GitHub App helpers)
- `src/components/ui/`: shadcn/ui components, added with `npx shadcn@latest add <name>`
- `src/i18n/`: English/Japanese switch; Japanese strings in `src/i18n/ja/`, keyed by the English text, or by `ctx(place, text)` where one English string needs different translations in different places
- `src/api/`: the API client, the shared cache of what it returned (`store.ts`), and the types the screens use
- `src/routes.tsx`: the screens' routes, shared by the app and Storybook
- `src/pages/*.stories.tsx`: Storybook stories, one file per screen
- `src/stories/`: what the stories share: the example data (`fixtures.ts`), the MSW handlers standing in for the admin API (`handlers.ts`) and `AppAt`, the app opened at a path
- `.storybook/`: Storybook's config; `preview.tsx` adds the language and theme toolbar, and `public/mockServiceWorker.js` is MSW's worker, which `npx msw init .storybook/public` regenerates

## Storybook

A story renders the whole app (`AppAt`) at a path, so it shows the screen as a user would see it, sidebar included. Before each story the cache in `store.ts` is emptied (`resetDB`) and MSW serves `mockApi()`, an in-memory sibot on the data in `fixtures.ts`; a story replaces it with `serve(...)`:

```tsx
export const Empty = meta.story(serve(() => mockApi({ bots: [], threads: [] })))
export const ApiError = meta.story(serve(() => failingApi()))
export const Loading = meta.story(serve(pendingApi))
```

The new bot wizard keeps its step in React state, so its later steps are stories with a `play` function that fills in the earlier ones. The data is made up: keep real Slack, GitHub and Anthropic IDs, tokens and addresses out of it, since the repository is public.

Channels and users are picked from what the bot's Slack app lists: the
channels it is a member of, and the workspace's people.
