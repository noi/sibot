import { defineMain } from "@storybook/react-vite/node"

// Storybook takes vite.config.ts as it is (the @ alias, Tailwind), apart
// from the dev proxy: an API call MSW doesn't answer must not reach a real
// sibot. Storybook's own runtime makes the preview bundle larger than the
// app's.
export default defineMain({
  framework: "@storybook/react-vite",
  stories: ["../src/**/*.stories.tsx"],
  // mockServiceWorker.js, written by `npx msw init .storybook/public`.
  staticDirs: ["./public"],
  core: { disableTelemetry: true, disableWhatsNewNotifications: true },
  typescript: { reactDocgen: false },
  viteFinal(config) {
    if (config.server) delete config.server.proxy
    config.build = { ...config.build, chunkSizeWarningLimit: 2000 }
    return config
  },
})
