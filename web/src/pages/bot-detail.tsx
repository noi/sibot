import { mockResolver } from "@/lib/form"
import { CircleAlertIcon, PlayIcon, SquareIcon, Trash2Icon } from "lucide-react"
import { useState, type ReactNode } from "react"
import { useForm, useWatch } from "react-hook-form"
import { Link, useNavigate, useParams, useSearchParams } from "react-router"
import { toast } from "sonner"
import { z } from "zod"

import { ChannelsEditor, UsersEditor } from "@/components/app/allow-lists"
import { DefinitionList, EmptyState, Field, IdText, Mono, PageHeader, StatusBadge } from "@/components/app/common"
import { AuthTestCard, ManifestBox, TokenForm } from "@/components/app/slack"
import { ThreadsTable } from "@/components/app/threads-table"
import { AgentTab } from "@/components/bot/agent-tab"
import { EnvironmentTab } from "@/components/bot/environment-tab"
import { MemoryTab } from "@/components/bot/memory-tab"
import { RepositoriesTab, RepositoryLabel } from "@/components/bot/repositories-tab"
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert"
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
  AlertDialogTrigger,
} from "@/components/ui/alert-dialog"
import { Badge } from "@/components/ui/badge"
import { Button } from "@/components/ui/button"
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card"
import { Checkbox } from "@/components/ui/checkbox"
import { Input } from "@/components/ui/input"
import { Switch } from "@/components/ui/switch"
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs"
import { useI18n } from "@/i18n"
import { consoleAgentUrl, formatDate, validateIdleArchive } from "@/lib/sibot"
import { actions, effectiveVersion, latestVersion, useDB } from "@/mock/store"
import type { AllowedChannel, AllowedUser, Bot } from "@/mock/types"

const TABS = ["overview", "agent", "environment", "memory", "repositories", "access", "slack", "settings"] as const

export function BotDetailPage() {
  const { id } = useParams()
  const db = useDB()
  const [params, setParams] = useSearchParams()
  const { lang, t } = useI18n()
  const bot = db.bots.find((b) => b.id === id)
  if (!bot) {
    return (
      <EmptyState title={t("Bot not found")} action={<Link to="/bots">{t("Back to bots")}</Link>}>
        {lang === "ja" ? (
          <>
            ID が <Mono>{id}</Mono> のボットはありません。
          </>
        ) : (
          <>
            No bot with ID <Mono>{id}</Mono>.
          </>
        )}
      </EmptyState>
    )
  }
  const tab = TABS.includes(params.get("tab") as (typeof TABS)[number]) ? params.get("tab")! : "overview"

  return (
    <>
      <PageHeader
        back={{ to: "/bots", label: t("Bots") }}
        title={
          <span className="flex items-center gap-3">
            {bot.name} <StatusBadge status={bot.status} />
          </span>
        }
        description={
          <span className="flex flex-wrap items-center gap-x-3">
            <span>{bot.workspace.name}</span>
            <IdText id={bot.id} />
          </span>
        }
        actions={<RunControls bot={bot} />}
      />
      <Tabs value={tab} onValueChange={(v) => setParams({ tab: v }, { replace: true })}>
        <TabsList className="mb-4 h-auto flex-wrap">
          <TabsTrigger value="overview">{t("Overview")}</TabsTrigger>
          <TabsTrigger value="agent">
            {t("Agent")}
            {bot.agent.changedOutside && <CircleAlertIcon className="text-amber-600" />}
          </TabsTrigger>
          <TabsTrigger value="environment">{t("Environment")}</TabsTrigger>
          <TabsTrigger value="memory">
            {t("Memory")} <Badge variant="secondary">{bot.memory.enabled ? t("on") : t("off")}</Badge>
          </TabsTrigger>
          <TabsTrigger value="repositories">
            {t("Repositories")} <Badge variant="secondary">{bot.repositories.length}</Badge>
          </TabsTrigger>
          <TabsTrigger value="access">
            {t("Access")}
            {bot.channels.length === 0 && <CircleAlertIcon className="text-muted-foreground" />}
          </TabsTrigger>
          <TabsTrigger value="slack">
            {t("Slack app")}
            {bot.credentials.authTest?.ok === false && <CircleAlertIcon className="text-destructive" />}
          </TabsTrigger>
          <TabsTrigger value="settings">{t("Settings")}</TabsTrigger>
        </TabsList>
        <TabsContent value="overview">
          <OverviewTab bot={bot} />
        </TabsContent>
        <TabsContent value="agent">
          <AgentTab key={bot.agent.versions[0].version} bot={bot} />
        </TabsContent>
        <TabsContent value="environment">
          <EnvironmentTab key={bot.environment.updatedAt} bot={bot} />
        </TabsContent>
        <TabsContent value="memory">
          <MemoryTab bot={bot} />
        </TabsContent>
        <TabsContent value="repositories">
          <RepositoriesTab bot={bot} />
        </TabsContent>
        <TabsContent value="access" className="flex flex-col gap-6">
          <ListCard<AllowedChannel>
            key={`c-${bot.id}`}
            title={t("Allowed channels")}
            description={t("The bot answers mentions only in these channels. A bot with no channels answers no one.")}
            initial={bot.channels}
            onSave={(channels) => actions.updateBot(bot.id, { channels })}
            render={(v, set) => <ChannelsEditor teamId={bot.workspace.teamId} value={v} onChange={set} />}
          />
          <ListCard<AllowedUser>
            key={`u-${bot.id}`}
            title={t("Allowed users")}
            description={t("Leave empty to let everyone in the allowed channels talk to the bot.")}
            initial={bot.users}
            onSave={(users) => actions.updateBot(bot.id, { users })}
            render={(v, set) => <UsersEditor teamId={bot.workspace.teamId} value={v} onChange={set} />}
          />
        </TabsContent>
        <TabsContent value="slack">
          <SlackTab bot={bot} />
        </TabsContent>
        <TabsContent value="settings">
          <SettingsTab bot={bot} globalIdle={db.settings.threadIdleArchive} />
        </TabsContent>
      </Tabs>
    </>
  )
}

function RunControls({ bot }: { bot: Bot }) {
  const { t } = useI18n()
  const stopped = bot.status === "stopped"
  return (
    <Button
      variant="outline"
      onClick={() => {
        actions.updateBot(bot.id, { status: stopped ? "running" : "stopped", statusMessage: undefined })
        toast.success(t(stopped ? "{name} started" : "{name} stopped", { name: bot.name }))
      }}
    >
      {stopped ? <PlayIcon /> : <SquareIcon />} {stopped ? t("Start") : t("Stop")}
    </Button>
  )
}

function TabLink({ tab, children }: { tab: string; children: ReactNode }) {
  return (
    <Link to={`?tab=${tab}`} className="underline">
      {children}
    </Link>
  )
}

function OverviewTab({ bot }: { bot: Bot }) {
  const db = useDB()
  const { lang, t } = useI18n()
  const threads = db.threads
    .filter((t) => t.botId === bot.id)
    .sort((a, b) => b.lastActivityAt.localeCompare(a.lastActivityAt))
  const active = threads.filter((t) => t.status === "active").length
  const used = effectiveVersion(bot)
  const latest = latestVersion(bot)
  const net = bot.environment.networking
  const app = db.settings.githubApps.find((a) => a.appId === bot.githubAppId)

  return (
    <div className="flex flex-col gap-6">
      {bot.status === "error" && (
        <Alert variant="destructive">
          <CircleAlertIcon />
          <AlertTitle>{t("The bot is not connected")}</AlertTitle>
          <AlertDescription>
            {bot.statusMessage}
            <Link to="?tab=slack" className="mt-1 block underline">
              {t("Replace the Slack tokens")}
            </Link>
          </AlertDescription>
        </Alert>
      )}
      {bot.channels.length === 0 && (
        <Alert>
          <CircleAlertIcon />
          <AlertTitle>{t("No allowed channels")}</AlertTitle>
          <AlertDescription>
            {lang === "ja" ? (
              <span>
                <TabLink tab="access">チャンネルを追加</TabLink>するまで、ボットは誰にも応答しません。
              </span>
            ) : (
              <span>
                The bot answers no one until you <TabLink tab="access">add a channel</TabLink>.
              </span>
            )}
          </AlertDescription>
        </Alert>
      )}
      <div className="grid gap-4 sm:grid-cols-3">
        <Card>
          <CardHeader>
            <CardDescription>{t("Active threads")}</CardDescription>
            <CardTitle className="text-3xl tabular-nums">{active}</CardTitle>
          </CardHeader>
        </Card>
        <Card>
          <CardHeader>
            <CardDescription>{t("Threads (all time)")}</CardDescription>
            <CardTitle className="text-3xl tabular-nums">{threads.length}</CardTitle>
          </CardHeader>
        </Card>
        <Card>
          <CardHeader>
            <CardDescription>{t("Allowed channels")}</CardDescription>
            <CardTitle className="text-3xl tabular-nums">{bot.channels.length}</CardTitle>
          </CardHeader>
        </Card>
      </div>
      <Card>
        <CardHeader>
          <CardTitle>{t("Summary")}</CardTitle>
        </CardHeader>
        <CardContent>
          <DefinitionList
            items={[
              [
                t("Agent"),
                <span key="v" className="flex flex-wrap items-center gap-1.5">
                  <TabLink tab="agent">
                    <Mono className="text-foreground">{used.model}</Mono>
                  </TabLink>
                  <Badge variant="outline">
                    v{used.version}
                    {bot.agent.pinnedVersion === null
                      ? ` ${t("(latest)")}`
                      : ` ${t("pinned, latest v{version}", { version: latest.version })}`}
                  </Badge>
                  <span className="text-muted-foreground text-xs">
                    {t(used.tools.length === 1 ? "{n} tool" : "{n} tools", { n: used.tools.length })}
                  </span>
                </span>,
              ],
              [
                t("Environment"),
                <TabLink key="v" tab="environment">
                  {net.type === "unrestricted"
                    ? t("unrestricted networking")
                    : t(net.allowedHosts.length === 1 ? "limited, {n} host" : "limited, {n} hosts", {
                        n: net.allowedHosts.length,
                      })}
                </TabLink>,
              ],
              [
                t("Memory"),
                <TabLink key="v" tab="memory">
                  {bot.memory.enabled
                    ? t(bot.memory.memories.length === 1 ? "on ({access}), {n} memory" : "on ({access}), {n} memories", {
                        access: bot.memory.access,
                        n: bot.memory.memories.length,
                      })
                    : t("off")}
                </TabLink>,
              ],
              [
                t("Repositories"),
                bot.repositories.length === 0
                  ? "—"
                  : bot.repositories.map((r) => (
                      <div key={r.id}>
                        <RepositoryLabel
                          fullName={r.fullName}
                          permission={r.permission}
                          via={app?.slug}
                          checkout={r.checkout === null ? null : r.checkout.type === "branch" ? r.checkout.name : r.checkout.sha}
                        />
                      </div>
                    )),
              ],
              [t("Channels"), bot.channels.map((c) => `#${c.name}`).join(", ") || t("none (answers no one)")],
              [t("Users"), bot.users.map((u) => `@${u.name}`).join(", ") || t("everyone in allowed channels")],
              [t("Created"), formatDate(bot.createdAt)],
            ]}
          />
        </CardContent>
      </Card>
      <Card>
        <CardHeader>
          <CardTitle>{t("Claude resources")}</CardTitle>
          <CardDescription>
            {t("Created and managed by sibot for this bot. Change them here, not in the Console.")}
          </CardDescription>
        </CardHeader>
        <CardContent>
          <DefinitionList
            items={[
              [
                t("Agent"),
                <span key="v" className="flex min-w-0 flex-col">
                  <Mono className="text-foreground break-all">{bot.agent.name}</Mono>
                  <span className="flex flex-wrap items-center gap-2">
                    <IdText id={bot.agent.id} />
                    <a href={consoleAgentUrl(bot.agent.id)} target="_blank" rel="noreferrer" className="text-xs underline">
                      Console
                    </a>
                  </span>
                </span>,
              ],
              [
                t("Environment"),
                <span key="v" className="flex min-w-0 flex-col">
                  <Mono className="text-foreground break-all">{bot.environment.name}</Mono>
                  <IdText id={bot.environment.id} />
                </span>,
              ],
              [
                t("Memory store"),
                <span key="v" className="flex min-w-0 flex-col">
                  <Mono className="text-foreground break-all">{bot.memory.name}</Mono>
                  <IdText id={bot.memory.id} />
                </span>,
              ],
            ]}
          />
        </CardContent>
      </Card>
      <div className="flex flex-col gap-3">
        <div className="flex items-center justify-between">
          <h2 className="font-semibold">{t("Recent threads")}</h2>
          <Link to={`/threads?bot=${bot.id}`} className="text-muted-foreground text-sm hover:underline">
            {t("View all")}
          </Link>
        </div>
        <ThreadsTable threads={threads.slice(0, 5)} showBot={false} />
      </div>
    </div>
  )
}

function ListCard<T>({
  title,
  description,
  initial,
  onSave,
  render,
}: {
  title: string
  description: string
  initial: T[]
  onSave: (v: T[]) => void
  render: (v: T[], set: (v: T[]) => void) => ReactNode
}) {
  const { t } = useI18n()
  const [value, setValue] = useState(initial)
  const dirty = JSON.stringify(value) !== JSON.stringify(initial)
  return (
    <Card>
      <CardHeader>
        <CardTitle>{title}</CardTitle>
        <CardDescription>{description}</CardDescription>
      </CardHeader>
      <CardContent className="flex flex-col gap-4">
        {render(value, setValue)}
        <div className="flex justify-end gap-2">
          <Button variant="ghost" disabled={!dirty} onClick={() => setValue(initial)}>
            {t("Discard")}
          </Button>
          <Button
            disabled={!dirty}
            onClick={() => {
              onSave(value)
              toast.success(t("{title} saved", { title }))
            }}
          >
            {t("Save")}
          </Button>
        </div>
      </CardContent>
    </Card>
  )
}

function SlackTab({ bot }: { bot: Bot }) {
  const { t } = useI18n()
  const c = bot.credentials
  return (
    <div className="grid gap-6 lg:grid-cols-2">
      <div className="flex min-w-0 flex-col gap-6">
        <Card>
          <CardHeader>
            <CardTitle>{t("Tokens")}</CardTitle>
            <CardDescription>{t("Write-only. Saving replaces the stored token and reconnects the bot.")}</CardDescription>
          </CardHeader>
          <CardContent>
            <TokenForm
              credentials={c}
              onSave={(v) => {
                actions.updateBot(bot.id, {
                  status: bot.status === "error" ? "running" : bot.status,
                  statusMessage: undefined,
                  credentials: {
                    botTokenSet: c.botTokenSet || !!v.botToken,
                    appTokenSet: c.appTokenSet || !!v.appToken,
                    updatedAt: new Date().toISOString(),
                    authTest: c.authTest ? { ...c.authTest, ok: true, error: undefined } : null,
                  },
                })
                toast.success(t("Tokens saved"), { description: t("auth.test ok (mock)") })
              }}
            />
          </CardContent>
        </Card>
        <AuthTestCard
          credentials={c}
          onRetest={() => toast.info(c.authTest?.ok ? "auth.test: ok" : `auth.test: ${c.authTest?.error}`)}
        />
      </div>
      <Card className="min-w-0">
        <CardHeader>
          <CardTitle>{t("Slack app manifest")}</CardTitle>
          <CardDescription>{t("Use this to create or recreate the Slack app for this bot.")}</CardDescription>
        </CardHeader>
        <CardContent>
          <ManifestBox name={bot.name} description={bot.description} />
        </CardContent>
      </Card>
    </div>
  )
}

const settingsSchema = z
  .object({ inherit: z.boolean(), threadIdleArchive: z.string() })
  .superRefine((v, ctx) => {
    if (v.inherit) return
    const err = validateIdleArchive(v.threadIdleArchive)
    if (err) ctx.addIssue({ code: "custom", path: ["threadIdleArchive"], message: err })
  })

function SettingsTab({ bot, globalIdle }: { bot: Bot; globalIdle: string }) {
  const navigate = useNavigate()
  const { lang, t } = useI18n()
  const form = useForm<z.infer<typeof settingsSchema>>({
    resolver: mockResolver(settingsSchema),
    defaultValues: { inherit: bot.threadIdleArchive === null, threadIdleArchive: bot.threadIdleArchive ?? globalIdle },
  })
  const inherit = useWatch({ control: form.control, name: "inherit" })
  const [confirm, setConfirm] = useState("")
  const [deleteMemory, setDeleteMemory] = useState(false)
  return (
    <div className="flex flex-col gap-6">
      <Card>
        <CardHeader>
          <CardTitle>{t("Thread settings")}</CardTitle>
          <CardDescription>{t("Overrides of the global defaults for this bot.")}</CardDescription>
        </CardHeader>
        <CardContent>
          <form
            className="flex flex-col gap-4"
            onSubmit={form.handleSubmit((v) => {
              actions.updateBot(bot.id, { threadIdleArchive: v.inherit ? null : v.threadIdleArchive })
              toast.success(t("Settings saved"))
            })}
          >
            <label className="flex items-center gap-3 text-sm">
              <Switch checked={inherit} onCheckedChange={(c) => form.setValue("inherit", c)} />
              {t("Use the global default ({value})", { value: globalIdle })}
            </label>
            <Field
              htmlFor="idle"
              label="thread_idle_archive"
              hint={t(
                "Archive a thread's session after it has been quiet this long. Minimum 1m. Examples: 30m, 72h, 7d.",
              )}
              error={form.formState.errors.threadIdleArchive?.message}
            >
              <Input id="idle" className="w-40 font-mono" disabled={inherit} {...form.register("threadIdleArchive")} />
            </Field>
            <div>
              <Button type="submit">{t("Save settings")}</Button>
            </div>
          </form>
        </CardContent>
      </Card>
      <Card className="border-destructive/40">
        <CardHeader>
          <CardTitle className="text-destructive">{t("Delete bot")}</CardTitle>
          <CardDescription>
            {t(
              "Removes the bot and its Slack tokens from sibot, and archives its agent and environment. The memory store is archived too unless you choose to delete it. The Slack app itself must be deleted in Slack.",
            )}
          </CardDescription>
        </CardHeader>
        <CardContent>
          <AlertDialog
            onOpenChange={() => {
              setConfirm("")
              setDeleteMemory(false)
            }}
          >
            <AlertDialogTrigger asChild>
              <Button variant="destructive">
                <Trash2Icon /> {t("Delete bot")}
              </Button>
            </AlertDialogTrigger>
            <AlertDialogContent>
              <AlertDialogHeader>
                <AlertDialogTitle>{t("Delete {name}?", { name: bot.name })}</AlertDialogTitle>
                <AlertDialogDescription asChild>
                  <div className="flex flex-col gap-2">
                    {lang === "ja" ? (
                      <>
                        <span>
                          <Mono className="break-all">{bot.agent.name}</Mono> と{" "}
                          <Mono className="break-all">{bot.environment.name}</Mono> をアーカイブします。
                        </span>
                        <span>
                          確認のため <strong>{bot.name}</strong> と入力してください。
                        </span>
                      </>
                    ) : (
                      <>
                        <span>
                          Archives <Mono className="break-all">{bot.agent.name}</Mono> and{" "}
                          <Mono className="break-all">{bot.environment.name}</Mono>.
                        </span>
                        <span>
                          Type <strong>{bot.name}</strong> to confirm.
                        </span>
                      </>
                    )}
                  </div>
                </AlertDialogDescription>
              </AlertDialogHeader>
              <label className="flex items-start gap-2 text-sm">
                <Checkbox checked={deleteMemory} onCheckedChange={(c) => setDeleteMemory(c === true)} className="mt-0.5" />
                <span>
                  {t(
                    bot.memory.memories.length === 1
                      ? "Also delete the memory store and its {n} memory permanently. Otherwise it is archived and kept."
                      : "Also delete the memory store and its {n} memories permanently. Otherwise it is archived and kept.",
                    { n: bot.memory.memories.length },
                  )}
                </span>
              </label>
              <Input id="confirm-delete" value={confirm} onChange={(e) => setConfirm(e.target.value)} placeholder={bot.name} />
              <AlertDialogFooter>
                <AlertDialogCancel>{t("Cancel")}</AlertDialogCancel>
                <AlertDialogAction
                  variant="destructive"
                  disabled={confirm !== bot.name}
                  onClick={() => {
                    actions.deleteBot(bot.id)
                    toast.success(t("{name} deleted", { name: bot.name }), {
                      description: deleteMemory ? t("Memory store deleted.") : t("Memory store archived."),
                    })
                    navigate("/bots")
                  }}
                >
                  {t("Delete")}
                </AlertDialogAction>
              </AlertDialogFooter>
            </AlertDialogContent>
          </AlertDialog>
        </CardContent>
      </Card>
    </div>
  )
}
