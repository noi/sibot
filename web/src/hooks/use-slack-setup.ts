import { useDB } from "@/api/store"
import type { SlackSetup } from "@/api/types"
import { SOCKET_MODE } from "@/lib/sibot"

// How the server gets Slack's events; Socket Mode until the defaults are
// loaded.
export function useSlackSetup(): SlackSetup {
  return useDB().defaults?.slack ?? SOCKET_MODE
}
