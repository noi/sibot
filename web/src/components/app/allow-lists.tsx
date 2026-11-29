import { HashIcon, PlusIcon, ShieldOffIcon, UsersIcon, XIcon } from "lucide-react"
import { useState } from "react"

import { EmptyState, Mono } from "@/components/app/common"
import { Badge } from "@/components/ui/badge"
import { Button } from "@/components/ui/button"
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table"
import { useI18n } from "@/i18n"
import { slackChannels, slackUsers } from "@/mock/data"
import type { AllowedChannel, AllowedUser } from "@/mock/types"

function Picker({
  options,
  placeholder,
  onAdd,
  prefix,
}: {
  options: { id: string; name: string }[]
  placeholder: string
  onAdd: (o: { id: string; name: string }) => void
  prefix: string
}) {
  const [sel, setSel] = useState("")
  const { t } = useI18n()
  return (
    <div className="flex gap-2">
      <Select value={sel} onValueChange={setSel}>
        <SelectTrigger className="w-64">
          <SelectValue placeholder={options.length ? placeholder : t("Nothing left to add")} />
        </SelectTrigger>
        <SelectContent>
          {options.map((o) => (
            <SelectItem key={o.id} value={o.id}>
              {prefix}
              {o.name} <span className="text-muted-foreground font-mono text-xs">{o.id}</span>
            </SelectItem>
          ))}
        </SelectContent>
      </Select>
      <Button
        type="button"
        variant="outline"
        disabled={!sel}
        onClick={() => {
          const o = options.find((x) => x.id === sel)
          if (o) onAdd(o)
          setSel("")
        }}
      >
        <PlusIcon /> {t("Add")}
      </Button>
    </div>
  )
}

export function ChannelsEditor({
  teamId,
  value,
  onChange,
}: {
  teamId: string
  value: AllowedChannel[]
  onChange: (v: AllowedChannel[]) => void
}) {
  const options = (slackChannels[teamId] ?? []).filter((c) => !value.some((v) => v.id === c.id))
  const { lang, t } = useI18n()
  return (
    <div className="flex flex-col gap-4">
      <Picker
        options={options}
        placeholder={t("Choose a channel")}
        prefix="#"
        onAdd={(c) => onChange([...value, { ...c, mode: "thread" }])}
      />
      <p className="text-muted-foreground text-xs">
        {lang === "ja" ? (
          <>
            Slack 側でもボットをチャンネルに招待してください（<Mono>/invite @bot</Mono>）。
          </>
        ) : (
          <>
            The bot must also be invited to the channel in Slack (<Mono>/invite @bot</Mono>).
          </>
        )}
      </p>
      {value.length === 0 ? (
        <EmptyState icon={<ShieldOffIcon />} title={t("This bot answers no one")}>
          {t("No channel is allowed yet, so mentions are ignored everywhere. Add a channel to open the bot to it.")}
        </EmptyState>
      ) : (
        <div className="overflow-hidden rounded-lg border">
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>{t("Channel")}</TableHead>
                <TableHead>ID</TableHead>
                <TableHead>{t("Mode")}</TableHead>
                <TableHead className="w-12" />
              </TableRow>
            </TableHeader>
            <TableBody>
              {value.map((c) => (
                <TableRow key={c.id}>
                  <TableCell>
                    <span className="inline-flex items-center gap-1">
                      <HashIcon className="text-muted-foreground size-3.5" />
                      {c.name}
                    </span>
                  </TableCell>
                  <TableCell>
                    <Mono>{c.id}</Mono>
                  </TableCell>
                  <TableCell>
                    <Select value={c.mode} disabled>
                      <SelectTrigger className="w-44" title={t("Only thread mode exists for now")}>
                        <SelectValue />
                      </SelectTrigger>
                      <SelectContent>
                        <SelectItem value="thread">{t("thread (1 thread = 1 session)")}</SelectItem>
                      </SelectContent>
                    </Select>
                  </TableCell>
                  <TableCell>
                    <Button
                      type="button"
                      variant="ghost"
                      size="icon-sm"
                      aria-label={t("Remove #{name}", { name: c.name })}
                      onClick={() => onChange(value.filter((v) => v.id !== c.id))}
                    >
                      <XIcon />
                    </Button>
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        </div>
      )}
    </div>
  )
}

export function UsersEditor({
  teamId,
  value,
  onChange,
}: {
  teamId: string
  value: AllowedUser[]
  onChange: (v: AllowedUser[]) => void
}) {
  const options = (slackUsers[teamId] ?? []).filter((u) => !value.some((v) => v.id === u.id))
  const { t } = useI18n()
  return (
    <div className="flex flex-col gap-4">
      <Picker options={options} placeholder={t("Choose a user")} prefix="@" onAdd={(u) => onChange([...value, u])} />
      {value.length === 0 ? (
        <EmptyState icon={<UsersIcon />} title={t("Everyone in the allowed channels")}>
          {t(
            "With no users listed, anyone who can post in an allowed channel can talk to the bot. Add users to limit it to them.",
          )}
        </EmptyState>
      ) : (
        <div className="flex flex-wrap gap-2">
          {value.map((u) => (
            <Badge key={u.id} variant="secondary" className="gap-1.5 py-1 pr-1 pl-2.5 text-sm">
              @{u.name}
              <Mono>{u.id}</Mono>
              <Button
                type="button"
                variant="ghost"
                size="icon-xs"
                aria-label={t("Remove @{name}", { name: u.name })}
                onClick={() => onChange(value.filter((v) => v.id !== u.id))}
              >
                <XIcon />
              </Button>
            </Badge>
          ))}
        </div>
      )}
    </div>
  )
}
