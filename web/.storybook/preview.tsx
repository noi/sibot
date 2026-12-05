import { definePreview } from "@storybook/react-vite"
import addonMsw from "msw-storybook-addon"
import { ThemeProvider } from "next-themes"

import "../src/index.css"
import { resetDB } from "@/api/store"
import { Toaster } from "@/components/ui/sonner"
import { TooltipProvider } from "@/components/ui/tooltip"
import { storeLang, type Lang } from "@/i18n/lang"
import { I18nProvider } from "@/i18n/provider"
import { mockApi } from "@/stories/handlers"

const preview = definePreview({
  addons: [addonMsw()],
  globalTypes: {
    locale: {
      description: "UI language",
      toolbar: {
        title: "Language",
        icon: "globe",
        items: [
          { value: "ja", title: "日本語" },
          { value: "en", title: "English" },
        ],
        dynamicTitle: true,
      },
    },
    theme: {
      description: "Light or dark theme",
      toolbar: {
        title: "Theme",
        icon: "mirror",
        items: [
          { value: "light", title: "Light", icon: "sun" },
          { value: "dark", title: "Dark", icon: "moon" },
        ],
        dynamicTitle: true,
      },
    },
  },
  initialGlobals: { locale: "ja", theme: "light" },
  parameters: { layout: "fullscreen" },
  // Each story starts from an empty cache and the example data; a story's
  // own handlers take precedence over these.
  beforeEach({ msw }) {
    resetDB()
    msw.use(...mockApi())
  },
  decorators: [
    (Story, { globals, id }) => {
      const lang: Lang = globals.locale === "en" ? "en" : "ja"
      storeLang(lang)
      return (
        <ThemeProvider attribute="class" forcedTheme={globals.theme === "dark" ? "dark" : "light"} disableTransitionOnChange>
          {/* Keyed so a new story or language mounts afresh and loads again. */}
          <I18nProvider key={`${id}-${lang}`}>
            <TooltipProvider>
              <Story />
              <Toaster richColors />
            </TooltipProvider>
          </I18nProvider>
        </ThemeProvider>
      )
    },
  ],
})

export default preview
