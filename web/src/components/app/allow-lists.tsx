import { CircleAlertIcon, HashIcon, LockIcon, RefreshCwIcon, SearchIcon, ShieldOffIcon, XIcon } from "lucide-react"
import { useId, useState, type ReactNode } from "react"

import { EmptyState, Mono } from "@/components/app/common"
import { Badge } from "@/components/ui/badge"
import { Button } from "@/components/ui/button"
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card"
import { Input } from "@/components/ui/input"
import { RadioGroup, RadioGroupItem } from "@/components/ui/radio-group"
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table"
import { useSlackChannels, useSlackUsers, type Listing } from "@/hooks/use-slack-directory"
import { useI18n } from "@/i18n"
import { cn } from "@/lib/utils"
import { actions, perform } from "@/api/store"
import type { AllowedChannel, AllowedUser, Bot, Scope } from "@/api/types"

export function ScopeChoice({
  value,
  onChange,
  all,
  listed,
}: {
  value: Scope
  onChange: (s: Scope) => void
  all: { title: string; hint: string }
  listed: { title: string; hint: string }
}) {
  return (
    <RadioGroup value={value} onValueChange={(v) => onChange(v as Scope)} className="gap-3">
      {(["listed", "all"] as const).map((s) => {
        const o = s === "all" ? all : listed
        return (
          <label key={s} className="flex cursor-pointer items-start gap-3 text-sm">
            <RadioGroupItem value={s} className="mt-0.5" />
            <span className="flex flex-col gap-0.5">
              <span className="font-medium">{o.title}</span>
              <span className="text-muted-foreground text-xs">{o.hint}</span>
            </span>
          </label>
        )
      })}
    </RadioGroup>
  )
}

interface Option {
  id: string
  label: string
  hint?: string
  icon?: ReactNode
}

const MAX_MATCHES = 50

// Picker searches what Slack lists and adds the chosen entry. It is a
// combobox: arrow keys move through the matches, Enter adds one.
function Picker({
  options,
  placeholder,
  listing,
  onPick,
}: {
  options: Option[]
  placeholder: string
  listing: Pick<Listing<unknown>, "loading" | "error" | "reload">
  onPick: (id: string) => void
}) {
  const { t } = useI18n()
  const listId = useId()
  const [query, setQuery] = useState("")
  const [open, setOpen] = useState(false)
  const [active, setActive] = useState(0)
  const q = query.trim().toLowerCase().replace(/^[#@]/, "")
  const matches = options
    .filter((o) => !q || [o.label, o.hint ?? "", o.id].some((s) => s.toLowerCase().includes(q)))
    .slice(0, MAX_MATCHES)
  const current = Math.min(active, matches.length - 1)

  function pick(o: Option) {
    onPick(o.id)
    setQuery("")
    setActive(0)
  }

  return (
    <div className="flex flex-col gap-1.5">
      <div className="flex gap-2">
        <div className="relative w-full max-w-sm">
          <SearchIcon className="text-muted-foreground pointer-events-none absolute top-1/2 left-2.5 size-4 -translate-y-1/2" />
          <Input
            role="combobox"
            aria-expanded={open}
            aria-controls={listId}
            aria-autocomplete="list"
            aria-activedescendant={open && current >= 0 ? `${listId}-${current}` : undefined}
            aria-label={placeholder}
            placeholder={placeholder}
            className="pl-8"
            value={query}
            onChange={(e) => {
              setQuery(e.target.value)
              setActive(0)
              setOpen(true)
            }}
            onFocus={() => setOpen(true)}
            onBlur={() => setOpen(false)}
            onKeyDown={(e) => {
              if (e.key === "ArrowDown" || e.key === "ArrowUp") {
                e.preventDefault()
                setOpen(true)
                const n = matches.length
                if (n) setActive((current + (e.key === "ArrowDown" ? 1 : n - 1)) % n)
              } else if (e.key === "Enter") {
                e.preventDefault()
                if (open && matches[current]) pick(matches[current])
              } else if (e.key === "Escape") {
                setOpen(false)
              }
            }}
          />
          {open && (
            <ul
              id={listId}
              role="listbox"
              className="bg-popover text-popover-foreground absolute z-50 mt-1 max-h-64 w-full overflow-auto rounded-md border p-1 shadow-md"
            >
              {matches.map((o, i) => (
                <li
                  key={o.id}
                  id={`${listId}-${i}`}
                  role="option"
                  aria-selected={i === current}
                  className="flex cursor-pointer items-center gap-2 rounded-sm px-2 py-1.5 text-sm aria-selected:bg-accent aria-selected:text-accent-foreground"
                  // mousedown, not click: the input's blur would close the list first.
                  onMouseDown={(e) => {
                    e.preventDefault()
                    pick(o)
                  }}
                  onMouseMove={() => setActive(i)}
                >
                  {o.icon}
                  <span className="truncate">{o.label}</span>
                  {o.hint && <span className="text-muted-foreground truncate text-xs">{o.hint}</span>}
                </li>
              ))}
              {matches.length === 0 && (
                <li className="text-muted-foreground px-2 py-1.5 text-sm">
                  {listing.loading ? t("Loading…") : listing.error ? t("Couldn't list from Slack") : t("No matches")}
                </li>
              )}
            </ul>
          )}
        </div>
        <Button
          type="button"
          variant="outline"
          size="icon"
          aria-label={t("Reload from Slack")}
          title={t("Reload from Slack")}
          disabled={listing.loading}
          onClick={listing.reload}
        >
          <RefreshCwIcon className={cn(listing.loading && "animate-spin")} />
        </Button>
      </div>
      {listing.error && (
        <p className="text-destructive text-xs">{t("Couldn't list from Slack: {error}", { error: listing.error })}</p>
      )}
    </div>
  )
}

function SaveBar({ dirty, onDiscard, onSave }: { dirty: boolean; onDiscard: () => void; onSave: () => void }) {
  const { t } = useI18n()
  return (
    <div className="flex justify-end gap-2">
      <Button variant="ghost" disabled={!dirty} onClick={onDiscard}>
        {t("Discard")}
      </Button>
      <Button disabled={!dirty} onClick={onSave}>
        {t("Save")}
      </Button>
    </div>
  )
}

const sameIds = (a: { id: string }[], b: { id: string }[]) => a.map((x) => x.id).join() === b.map((x) => x.id).join()

export function ChannelsCard({ bot }: { bot: Bot }) {
  const { lang, t } = useI18n()
  const listing = useSlackChannels(bot.id)
  const [scope, setScope] = useState<Scope>(bot.channelScope)
  const [value, setValue] = useState<AllowedChannel[]>(bot.channels)
  const dirty = scope !== bot.channelScope || !sameIds(value, bot.channels)
  const known = new Map((listing.data?.channels ?? []).map((c) => [c.id, c]))
  // Slack's names are current; the stored ones stand in when Slack can't
  // be reached or doesn't list the channel.
  const nameOf = (c: AllowedChannel) => known.get(c.id)?.name ?? c.name
  const title = t("Channels")
  const invite = <Mono>/invite @{bot.credentials.authTest?.botUserName ?? "bot"}</Mono>

  return (
    <Card>
      <CardHeader>
        <CardTitle>{title}</CardTitle>
        <CardDescription>{t("Where the bot answers mentions.")}</CardDescription>
      </CardHeader>
      <CardContent className="flex flex-col gap-5">
        <ScopeChoice
          value={scope}
          onChange={setScope}
          listed={{ title: t("Only these channels"), hint: t("With none listed, the bot answers no one.") }}
          all={{ title: t("All channels the bot is in"), hint: t("Invite the bot to a channel in Slack to open it there.") }}
        />
        {scope === "all" ? (
          <p className="text-muted-foreground text-sm">
            {listing.data
              ? listing.data.channels.length === 0
                ? t("The bot isn't in any channel yet.")
                : t("Now: {names}.", { names: listing.data.channels.map((c) => `#${c.name}`).join(", ") })
              : null}{" "}
            {lang === "ja" ? <>Slack で {invite} を実行するとチャンネルが増えます。</> : <>Run {invite} in Slack to add one.</>}
          </p>
        ) : (
          <>
            <Picker
              placeholder={t("Search the bot's channels")}
              listing={listing}
              options={(listing.data?.channels ?? [])
                .filter((c) => !value.some((v) => v.id === c.id))
                .map((c) => ({
                  id: c.id,
                  label: c.name,
                  icon: c.isPrivate ? <LockIcon className="size-3.5" /> : <HashIcon className="size-3.5" />,
                }))}
              onPick={(id) => setValue([...value, { id, name: known.get(id)?.name ?? id }])}
            />
            <p className="text-muted-foreground text-xs">
              {lang === "ja" ? (
                <>ボットが参加しているチャンネルだけが候補に出ます。先に Slack で {invite} を実行してください。</>
              ) : (
                <>Only channels the bot is in are offered. Run {invite} in Slack first.</>
              )}
              {listing.data && !listing.data.includesPrivate && (
                <> {t("Private channels aren't offered: the Slack app lacks the groups:read scope.")}</>
              )}
            </p>
            {value.length === 0 ? (
              <EmptyState icon={<ShieldOffIcon />} title={t("This bot answers no one")}>
                {t("No channel is listed, so mentions are ignored everywhere. Pick a channel to open the bot to it.")}
              </EmptyState>
            ) : (
              <div className="overflow-hidden rounded-lg border">
                <Table>
                  <TableHeader>
                    <TableRow>
                      <TableHead>{t("Channel")}</TableHead>
                      <TableHead>ID</TableHead>
                      <TableHead className="w-12" />
                    </TableRow>
                  </TableHeader>
                  <TableBody>
                    {value.map((c) => {
                      const k = known.get(c.id)
                      // Only a complete listing can tell that the bot left.
                      const gone = !k && listing.data?.includesPrivate === true
                      return (
                        <TableRow key={c.id}>
                          <TableCell>
                            <span className="inline-flex flex-wrap items-center gap-1.5">
                              {k?.isPrivate ? (
                                <LockIcon className="text-muted-foreground size-3.5" />
                              ) : (
                                <HashIcon className="text-muted-foreground size-3.5" />
                              )}
                              {nameOf(c)}
                              {gone && (
                                <Badge
                                  variant="outline"
                                  className="text-amber-700 dark:text-amber-400"
                                  title={t("Slack sends the bot nothing from a channel it isn't in.")}
                                >
                                  <CircleAlertIcon /> {t("bot not in channel")}
                                </Badge>
                              )}
                            </span>
                          </TableCell>
                          <TableCell>
                            <Mono>{c.id}</Mono>
                          </TableCell>
                          <TableCell>
                            <Button
                              type="button"
                              variant="ghost"
                              size="icon-sm"
                              aria-label={t("Remove #{name}", { name: nameOf(c) })}
                              onClick={() => setValue(value.filter((v) => v.id !== c.id))}
                            >
                              <XIcon />
                            </Button>
                          </TableCell>
                        </TableRow>
                      )
                    })}
                  </TableBody>
                </Table>
              </div>
            )}
          </>
        )}
        <SaveBar
          dirty={dirty}
          onDiscard={() => {
            setScope(bot.channelScope)
            setValue(bot.channels)
          }}
          onSave={() =>
            void perform(
              () => actions.setChannels(bot.id, scope, value.map((c) => ({ id: c.id, name: nameOf(c) }))),
              t("{title} saved", { title }),
            )
          }
        />
      </CardContent>
    </Card>
  )
}

export function UsersCard({ bot }: { bot: Bot }) {
  const { t } = useI18n()
  const listing = useSlackUsers(bot.id)
  const [scope, setScope] = useState<Scope>(bot.userScope)
  const [value, setValue] = useState<AllowedUser[]>(bot.users)
  const dirty = scope !== bot.userScope || !sameIds(value, bot.users)
  const known = new Map((listing.data ?? []).map((u) => [u.id, u]))
  const nameOf = (u: AllowedUser) => known.get(u.id)?.name ?? u.name
  const title = t("Users")

  return (
    <Card>
      <CardHeader>
        <CardTitle>{title}</CardTitle>
        <CardDescription>{t("Whom the bot answers, in the channels above.")}</CardDescription>
      </CardHeader>
      <CardContent className="flex flex-col gap-5">
        <ScopeChoice
          value={scope}
          onChange={setScope}
          listed={{ title: t("Only these users"), hint: t("With none listed, the bot answers no one.") }}
          all={{ title: t("All users"), hint: t("Anyone who can post in the bot's channels.") }}
        />
        {scope === "listed" && (
          <>
            <Picker
              placeholder={t("Search the workspace's people")}
              listing={listing}
              options={(listing.data ?? [])
                .filter((u) => !value.some((v) => v.id === u.id))
                .map((u) => ({ id: u.id, label: u.displayName || u.name, hint: `@${u.name}` }))}
              onPick={(id) => setValue([...value, { id, name: known.get(id)?.name ?? id }])}
            />
            {value.length === 0 ? (
              <EmptyState icon={<ShieldOffIcon />} title={t("This bot answers no one")}>
                {t("No user is listed, so every mention is ignored. Pick users to let them talk to the bot.")}
              </EmptyState>
            ) : (
              <div className="flex flex-wrap gap-2">
                {value.map((u) => {
                  const k = known.get(u.id)
                  const gone = !k && listing.data !== null
                  return (
                    <Badge
                      key={u.id}
                      variant="secondary"
                      className={cn("gap-1.5 py-1 pr-1 pl-2.5 text-sm", gone && "text-muted-foreground")}
                      title={gone ? t("Not among the workspace's active people") : u.id}
                    >
                      {k?.displayName && <span>{k.displayName}</span>}
                      <span className={cn(k?.displayName && "text-muted-foreground")}>@{nameOf(u)}</span>
                      <Button
                        type="button"
                        variant="ghost"
                        size="icon-xs"
                        aria-label={t("Remove @{name}", { name: nameOf(u) })}
                        onClick={() => setValue(value.filter((v) => v.id !== u.id))}
                      >
                        <XIcon />
                      </Button>
                    </Badge>
                  )
                })}
              </div>
            )}
          </>
        )}
        <SaveBar
          dirty={dirty}
          onDiscard={() => {
            setScope(bot.userScope)
            setValue(bot.users)
          }}
          onSave={() =>
            void perform(
              () => actions.setUsers(bot.id, scope, value.map((u) => ({ id: u.id, name: nameOf(u) }))),
              t("{title} saved", { title }),
            )
          }
        />
      </CardContent>
    </Card>
  )
}
