import { Navigate, type RouteObject } from "react-router"

import { AppLayout } from "@/components/app/layout"
import { BotDetailPage } from "@/pages/bot-detail"
import { BotNewPage } from "@/pages/bot-new"
import { BotsListPage } from "@/pages/bots-list"
import { SettingsPage } from "@/pages/settings"
import { ThreadsPage } from "@/pages/threads"

// Shared by the app's hash router and Storybook's memory router.
export const routes: RouteObject[] = [
  {
    element: <AppLayout />,
    children: [
      { index: true, element: <Navigate to="/bots" replace /> },
      { path: "bots", element: <BotsListPage /> },
      { path: "bots/new", element: <BotNewPage /> },
      { path: "bots/:id", element: <BotDetailPage /> },
      { path: "threads", element: <ThreadsPage /> },
      { path: "settings", element: <SettingsPage /> },
      { path: "*", element: <Navigate to="/bots" replace /> },
    ],
  },
]
