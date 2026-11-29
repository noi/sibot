import { useSearchParams } from "react-router"

import { PageHeader } from "@/components/app/common"
import { ThreadsTable } from "@/components/app/threads-table"
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import { Tabs, TabsList, TabsTrigger } from "@/components/ui/tabs"
import { useI18n } from "@/i18n"
import { useDB } from "@/mock/store"

export function ThreadsPage() {
  const db = useDB()
  const { t } = useI18n()
  const [params, setParams] = useSearchParams()
  const bot = params.get("bot") ?? "all"
  const status = params.get("status") ?? "all"

  const set = (k: string, v: string) => {
    const next = new URLSearchParams(params)
    if (v === "all") next.delete(k)
    else next.set(k, v)
    setParams(next, { replace: true })
  }

  const rows = db.threads
    .filter((th) => bot === "all" || th.botId === bot)
    .filter((th) => status === "all" || th.status === status)
    .sort((a, b) => b.lastActivityAt.localeCompare(a.lastActivityAt))

  return (
    <>
      <PageHeader
        title={t("Threads")}
        description={t(
          "One Slack thread is one Managed Agents session. Archiving a session makes the next mention in that thread start a new one.",
        )}
      />
      <div className="mb-4 flex flex-wrap items-center gap-3">
        <Select value={bot} onValueChange={(v) => set("bot", v)}>
          <SelectTrigger className="w-52">
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            <SelectItem value="all">{t("All bots")}</SelectItem>
            {db.bots.map((b) => (
              <SelectItem key={b.id} value={b.id}>
                {b.name}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
        <Tabs value={status} onValueChange={(v) => set("status", v)}>
          <TabsList>
            <TabsTrigger value="all">{t("All")}</TabsTrigger>
            <TabsTrigger value="active">{t("Active")}</TabsTrigger>
            <TabsTrigger value="archived">{t("Archived")}</TabsTrigger>
          </TabsList>
        </Tabs>
        <span className="text-muted-foreground ml-auto text-sm">{t(rows.length === 1 ? "{n} thread" : "{n} threads", { n: rows.length })}</span>
      </div>
      <ThreadsTable threads={rows} />
    </>
  )
}
