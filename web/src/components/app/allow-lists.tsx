import { HashIcon, PlusIcon, ShieldOffIcon, UsersIcon, XIcon } from "lucide-react"
import { useState } from "react"

import { EmptyState, Mono } from "@/components/app/common"
import { Badge } from "@/components/ui/badge"
import { Button } from "@/components/ui/button"
import { Input } from "@/components/ui/input"
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table"
import { useI18n } from "@/i18n"
import type { AllowedChannel, AllowedUser } from "@/api/types"

// Slack IDs: a channel is C… (G… for older private channels), a user U… or
// W…, then uppercase letters and digits.
const ID_RE = { channel: /^[CG][A-Z0-9]{2,31}$/, user: /^[UW][A-Z0-9]{2,31}$/ }

// Entry takes an ID from Slack (a channel's or user's "Copy ID"), and a name
// to show for it.
function Entry({
  kind,
  taken,
  onAdd,
}: {
  kind: "channel" | "user"
  taken: string[]
  onAdd: (o: { id: string; name: string }) => void
}) {
  const [id, setId] = useState("")
  const [name, setName] = useState("")
  const [error, setError] = useState<string | null>(null)
  const { t } = useI18n()
  function add() {
    const v = id.trim()
    const err = !ID_RE[kind].test(v)
      ? kind === "channel"
        ? t("A channel ID starts with C (or G) and has only uppercase letters and digits.")
        : t("A user ID starts with U (or W) and has only uppercase letters and digits.")
      : taken.includes(v)
        ? t("Already in the list.")
        : null
    setError(err)
    if (err) return
    onAdd({ id: v, name: name.trim().replace(/^[#@]/, "") || v })
    setId("")
    setName("")
  }
  return (
    <div className="flex flex-col gap-1">
      <div className="flex flex-wrap gap-2">
        <Input
          value={id}
          onChange={(e) => {
            setId(e.target.value)
            setError(null)
          }}
          placeholder={kind === "channel" ? "C0123456789" : "U0123456789"}
          className="w-44 font-mono"
          aria-label={kind === "channel" ? t("Channel ID") : t("User ID")}
          aria-invalid={!!error}
        />
        <Input
          value={name}
          onChange={(e) => setName(e.target.value)}
          placeholder={kind === "channel" ? t("name (optional)") : t("name (optional)")}
          className="w-44"
          aria-label={t("Name")}
          onKeyDown={(e) => {
            if (e.key === "Enter") {
              e.preventDefault()
              add()
            }
          }}
        />
        <Button type="button" variant="outline" disabled={!id.trim()} onClick={add}>
          <PlusIcon /> {t("Add")}
        </Button>
      </div>
      {error && <p className="text-destructive text-xs">{error}</p>}
    </div>
  )
}

export function ChannelsEditor({ value, onChange }: { value: AllowedChannel[]; onChange: (v: AllowedChannel[]) => void }) {
  const { lang, t } = useI18n()
  return (
    <div className="flex flex-col gap-4">
      <Entry kind="channel" taken={value.map((v) => v.id)} onAdd={(c) => onChange([...value, { ...c, mode: "thread" }])} />
      <p className="text-muted-foreground text-xs">
        {lang === "ja" ? (
          <>
            チャンネル ID は Slack のチャンネル詳細の一番下にあります。Slack 側でもボットをチャンネルに招待してください（
            <Mono>/invite @bot</Mono>）。
          </>
        ) : (
          <>
            The channel ID is at the bottom of the channel's details in Slack. The bot must also be invited to the
            channel there (<Mono>/invite @bot</Mono>).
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

export function UsersEditor({ value, onChange }: { value: AllowedUser[]; onChange: (v: AllowedUser[]) => void }) {
  const { t } = useI18n()
  return (
    <div className="flex flex-col gap-4">
      <Entry kind="user" taken={value.map((v) => v.id)} onAdd={(u) => onChange([...value, u])} />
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
