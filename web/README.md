# sibot admin UI

Static SPA for managing sibot bots and their Claude Managed Agents resources.
It will be embedded into the Go binary with `go:embed`, so it uses hash
routing and relative asset paths and works from any URL path.

**Status: screen mock.** All data comes from `src/mock/` and lives in memory;
nothing is sent to sibot or the Anthropic API, and a reload resets it. Form
validation is switched off so every screen can be clicked through; set
`VALIDATE` in `src/lib/form.ts` to `true` to see the checks.

Each bot owns one agent, one environment and one memory store, which sibot
creates for it and names `sibot-{agent,env,memory}-<bot id>` (the bot id is a
UUID without hyphens). They are edited on the bot's tabs; there are no
separate screens for Claude resources.

Stack: React, TypeScript, Vite, shadcn/ui (Tailwind, Radix), TanStack Table,
react-hook-form and zod.

```sh
npm install
npm run dev        # http://localhost:5173
npm run typecheck
npm run lint
npm run build      # writes dist/
```

Layout:

- `src/pages/`: one file per screen (bots list, bot detail, new bot wizard, threads, settings)
- `src/components/bot/`: the bot detail tabs (agent, environment, memory, repositories)
- `src/components/app/`: shared app components (layout, tables, Slack and GitHub App helpers)
- `src/components/ui/`: shadcn/ui components, added with `npx shadcn@latest add <name>`
- `src/i18n/`: English/Japanese switch; Japanese strings in `src/i18n/ja/`, keyed by the English text
- `src/mock/`: types, seed data and the in-memory store
