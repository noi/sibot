import { ThemeProvider } from "next-themes"
import { createHashRouter, Navigate, RouterProvider } from "react-router"

import { AppLayout } from "@/components/app/layout"
import { I18nProvider } from "@/i18n/provider"
import { Toaster } from "@/components/ui/sonner"
import { TooltipProvider } from "@/components/ui/tooltip"
import { BotDetailPage } from "@/pages/bot-detail"
import { BotNewPage } from "@/pages/bot-new"
import { BotsListPage } from "@/pages/bots-list"
import { SettingsPage } from "@/pages/settings"
import { ThreadsPage } from "@/pages/threads"

const router = createHashRouter([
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
])

export function App() {
  return (
    <ThemeProvider attribute="class" defaultTheme="system" enableSystem disableTransitionOnChange>
      <I18nProvider>
        <TooltipProvider>
          <RouterProvider router={router} />
          <Toaster richColors />
        </TooltipProvider>
      </I18nProvider>
    </ThemeProvider>
  )
}
