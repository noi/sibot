import { ArchiveIcon, ExternalLinkIcon, MoreHorizontalIcon } from "lucide-react"
import { useMemo, useState } from "react"
import { Link } from "react-router"

import { Mono } from "@/components/app/common"
import { DataTable } from "@/components/app/data-table"
import { columnHelper, type Columns } from "@/components/app/table-features"
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "@/components/ui/alert-dialog"
import { Badge } from "@/components/ui/badge"
import { Button } from "@/components/ui/button"
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu"
import { useI18n, type T } from "@/i18n"
import { consoleSessionUrl, formatDate, slackPermalink, timeAgo } from "@/lib/sibot"
import { actions, perform, useDB, type DB } from "@/api/store"
import type { Thread } from "@/api/types"

const h = columnHelper<Thread>()

function ThreadActions({ thread, domain }: { thread: Thread; domain: string }) {
  const [confirm, setConfirm] = useState(false)
  const { lang, t } = useI18n()
  return (
    <div onClick={(e) => e.stopPropagation()}>
      <DropdownMenu>
        <DropdownMenuTrigger asChild>
          <Button variant="ghost" size="icon-sm" aria-label={t("Thread actions")}>
            <MoreHorizontalIcon />
          </Button>
        </DropdownMenuTrigger>
        <DropdownMenuContent align="end">
          <DropdownMenuItem asChild>
            <a href={slackPermalink(domain, thread)} target="_blank" rel="noreferrer">
              <ExternalLinkIcon /> {t("Open in Slack")}
            </a>
          </DropdownMenuItem>
          <DropdownMenuItem asChild>
            <a href={consoleSessionUrl(thread.sessionId)} target="_blank" rel="noreferrer">
              <ExternalLinkIcon /> {t("Open session in Console")}
            </a>
          </DropdownMenuItem>
          {thread.status === "active" && (
            <>
              <DropdownMenuSeparator />
              <DropdownMenuItem onSelect={() => setConfirm(true)}>
                <ArchiveIcon /> {t("Archive session")}
              </DropdownMenuItem>
            </>
          )}
        </DropdownMenuContent>
      </DropdownMenu>
      <AlertDialog open={confirm} onOpenChange={setConfirm}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>{t("Archive this session?")}</AlertDialogTitle>
            <AlertDialogDescription>
              {lang === "ja"
                ? `#${thread.channelName} のスレッド（${formatDate(threadTime(thread))} 開始）。Slack スレッドで次にメンションすると、前のセッションの作業を引き継がない新しいセッションが始まります。`
                : `The thread in #${thread.channelName} started ${formatDate(threadTime(thread))}. The next mention in the Slack thread starts a new session without the earlier session's work.`}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>{t("Cancel")}</AlertDialogCancel>
            <AlertDialogAction
              onClick={() => void perform(() => actions.archiveThread(thread.sessionId), t("Session archived"))}
            >
              {t("Archive")}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </div>
  )
}

// A Slack ts is the message's Unix time in seconds.
function threadTime(th: Thread) {
  return new Date(Number(th.threadTs) * 1000).toISOString()
}

function columns(db: DB, showBot: boolean, t: T): Columns<Thread> {
  const bot = (id: string) => db.bots.find((b) => b.id === id)
  return [
    h.accessor("threadTs", {
      header: t("Thread"),
      cell: (c) => {
        const th = c.row.original
        return (
          <div className="flex min-w-0 flex-col gap-0.5">
            <span className="font-medium">
              #{th.channelName} · {formatDate(threadTime(th))}
            </span>
            <span className="text-muted-foreground text-xs">
              {showBot && (
                <>
                  <Link
                    to={`/bots/${th.botId}`}
                    className="text-foreground hover:underline"
                    onClick={(e) => e.stopPropagation()}
                  >
                    {bot(th.botId)?.name ?? th.botId}
                  </Link>{" "}
                  ·{" "}
                </>
              )}
              @{th.startedBy.name} · {t(th.turns === 1 ? "{n} turn" : "{n} turns", { n: th.turns })}
            </span>
            <Mono className="text-[11px]">{th.sessionId}</Mono>
          </div>
        )
      },
    }),
    h.accessor("status", {
      header: t("Status"),
      cell: (c) =>
        c.getValue() === "active" ? (
          <Badge variant="secondary" className="bg-emerald-500/15 text-emerald-700 dark:text-emerald-400">
            {t("active")}
          </Badge>
        ) : (
          <Badge variant="outline">{t("archived")}</Badge>
        ),
    }),
    h.accessor("lastActivityAt", {
      header: t("Last activity"),
      cell: (c) => <span className="whitespace-nowrap">{timeAgo(c.getValue())}</span>,
    }),
    h.display({
      id: "actions",
      header: "",
      cell: (c) => (
        <ThreadActions thread={c.row.original} domain={bot(c.row.original.botId)?.workspace?.domain ?? "app"} />
      ),
    }),
  ]
}

export function ThreadsTable({ threads, showBot = true }: { threads: Thread[]; showBot?: boolean }) {
  const db = useDB()
  const { t } = useI18n()
  const cols = useMemo(() => columns(db, showBot, t), [db, showBot, t])
  return <DataTable columns={cols} data={threads} empty={t("No threads match.")} />
}
