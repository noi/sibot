import { ThemeProvider } from "next-themes"
import { createHashRouter, RouterProvider } from "react-router"

import { I18nProvider } from "@/i18n/provider"
import { Toaster } from "@/components/ui/sonner"
import { TooltipProvider } from "@/components/ui/tooltip"
import { routes } from "@/routes"

const router = createHashRouter(routes)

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
