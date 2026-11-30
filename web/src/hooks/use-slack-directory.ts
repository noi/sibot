import { useCallback, useEffect, useState } from "react"

import { actions } from "@/api/store"
import type { SlackChannels, SlackUser } from "@/api/types"

export interface Listing<T> {
  // The last listing that loaded; kept while a reload runs or fails.
  data: T | null
  error: string | null
  loading: boolean
  reload: () => void
}

function useListing<T>(botId: string, load: (id: string, reload: boolean) => Promise<T>): Listing<T> {
  const [state, setState] = useState<Omit<Listing<T>, "reload">>({ data: null, error: null, loading: true })
  const run = useCallback(
    (reload: boolean) => {
      let live = true
      setState((s) => ({ ...s, loading: true }))
      load(botId, reload).then(
        (data) => live && setState({ data, error: null, loading: false }),
        (e: unknown) =>
          live && setState((s) => ({ data: s.data, error: e instanceof Error ? e.message : String(e), loading: false })),
      )
      return () => {
        live = false
      }
    },
    [botId, load],
  )
  useEffect(() => run(false), [run])
  return { ...state, reload: () => void run(true) }
}

// The channels the bot's Slack app is a member of.
export function useSlackChannels(botId: string): Listing<SlackChannels> {
  return useListing(botId, actions.listSlackChannels)
}

// The workspace's people, without bots and deactivated accounts.
export function useSlackUsers(botId: string): Listing<SlackUser[]> {
  return useListing(botId, actions.listSlackUsers)
}
