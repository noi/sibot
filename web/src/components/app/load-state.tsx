import { AlertCircleIcon, Loader2Icon, RotateCwIcon } from "lucide-react"
import { useState, type ReactNode } from "react"

import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert"
import { Button } from "@/components/ui/button"
import { useI18n } from "@/i18n"
import { reload, useDB } from "@/api/store"

// Shows the page only once sibot has answered: until the first load, an
// empty list would claim sibot has nothing. A later failure keeps the page
// and the data it has; the sidebar says sibot can't be reached.
export function FirstLoad({ children }: { children: ReactNode }) {
  const db = useDB()
  if (db.loaded) return children
  return db.error ? <LoadFailed error={db.error} /> : <Loading />
}

function Loading() {
  const { t } = useI18n()
  return (
    <div role="status" className="text-muted-foreground flex items-center justify-center gap-2 py-24 text-sm">
      <Loader2Icon className="size-4 animate-spin" />
      {t("Loading from sibot…")}
    </div>
  )
}

function LoadFailed({ error }: { error: string }) {
  const { t } = useI18n()
  const [retrying, setRetrying] = useState(false)
  const retry = () => {
    setRetrying(true)
    void reload().finally(() => setRetrying(false))
  }
  return (
    <Alert variant="destructive" className="mx-auto mt-12 max-w-xl px-4 py-3">
      <AlertCircleIcon />
      <AlertTitle>{t("Couldn't load from sibot")}</AlertTitle>
      <AlertDescription className="flex flex-col items-start gap-2">
        <div className="font-mono text-xs break-all">{error}</div>
        <div className="text-muted-foreground">{t("Check that sibot is running, then try again.")}</div>
        <Button variant="outline" size="sm" onClick={retry} disabled={retrying}>
          {retrying ? <Loader2Icon className="animate-spin" /> : <RotateCwIcon />}
          {t("Try again")}
        </Button>
      </AlertDescription>
    </Alert>
  )
}
