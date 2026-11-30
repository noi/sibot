import { PlusIcon } from "lucide-react"
import { useMemo } from "react"
import { Link, useNavigate } from "react-router"

import { PageHeader, StatusBadge } from "@/components/app/common"
import { DataTable } from "@/components/app/data-table"
import { columnHelper, type Columns } from "@/components/app/table-features"
import { Badge } from "@/components/ui/badge"
import { Button } from "@/components/ui/button"
import { useI18n, type T } from "@/i18n"
import { effectiveVersion, useDB } from "@/api/store"
import type { Bot } from "@/api/types"

const h = columnHelper<Bot>()

function columns(t: T): Columns<Bot> {
  return [
    h.accessor("name", {
      header: t("Bot"),
      cell: (c) => (
        <div className="flex flex-col">
          <span className="font-medium">{c.getValue()}</span>
          <span className="text-muted-foreground text-xs">{c.row.original.workspace?.name ?? "—"}</span>
        </div>
      ),
    }),
    h.accessor((b) => effectiveVersion(b)?.model ?? "", {
      id: "agent",
      header: t("Agent"),
      cell: (c) => {
        const b = c.row.original
        const v = effectiveVersion(b)
        const net = b.environment?.networking
        if (!v || !net || !b.agent || !b.memory) {
          return <span className="text-destructive text-xs">{b.complete ? t("Couldn't read from the API") : t("Setup unfinished")}</span>
        }
        const hosts = net.allowedHosts.length
        const repos = b.repositories.length
        return (
          <div className="flex flex-col gap-0.5">
            <span className="flex flex-wrap items-center gap-1.5">
              <span className="font-mono text-xs">{v.model}</span>
              <Badge variant="outline" className="font-normal">
                v{v.version}
                {b.agent.pinnedVersion === null ? "" : ` ${t("pinned")}`}
              </Badge>
            </span>
            <span className="text-muted-foreground text-xs">
              {net.type === "unrestricted"
                ? t("open network")
                : t(hosts === 1 ? "{n} host" : "{n} hosts", { n: hosts })}
              {" · "}
              {b.memory.enabled ? t("memory on") : t("memory off")}
              {repos > 0 && ` · ${t(repos === 1 ? "{n} repo" : "{n} repos", { n: repos })}`}
            </span>
          </div>
        )
      },
    }),
    // "all" sorts after any count.
    h.accessor((b) => (b.channelScope === "all" ? Infinity : b.channels.length), {
      id: "channels",
      header: t("Channels"),
      cell: (c) =>
        c.getValue() === Infinity ? (
          t("All")
        ) : c.getValue() === 0 ? (
          <span className="text-muted-foreground" title={t("Answers no one")}>
            0
          </span>
        ) : (
          c.getValue()
        ),
    }),
    h.accessor("status", {
      header: t("Status"),
      cell: (c) => <StatusBadge status={c.getValue()} />,
    }),
  ]
}

export function BotsListPage() {
  const db = useDB()
  const navigate = useNavigate()
  const { t } = useI18n()
  const cols = useMemo(() => columns(t), [t])
  return (
    <>
      <PageHeader
        title={t("Bots")}
        description={t(
          "Each bot is one Slack app with its own agent, environment and memory store, which sibot creates and manages.",
        )}
        actions={
          <Button asChild>
            <Link to="/bots/new">
              <PlusIcon /> {t("New bot")}
            </Link>
          </Button>
        }
      />
      <DataTable columns={cols} data={db.bots} onRowClick={(b) => navigate(`/bots/${b.id}`)} />
    </>
  )
}
