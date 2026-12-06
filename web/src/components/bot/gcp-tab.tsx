import { CircleCheckIcon, CloudIcon, LoaderCircleIcon, RefreshCwIcon, TriangleAlertIcon } from "lucide-react"
import { useCallback, useEffect, useState } from "react"
import { Link } from "react-router"
import { toast } from "sonner"

import { AdminOnly, CopyButton, EmptyState, Field, Mono } from "@/components/app/common"
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert"
import { Badge } from "@/components/ui/badge"
import { Button } from "@/components/ui/button"
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card"
import { Input } from "@/components/ui/input"
import { Switch } from "@/components/ui/switch"
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table"
import { useI18n, type T } from "@/i18n"
import { formatDate, timeAgo } from "@/lib/sibot"
import { actions, perform } from "@/api/store"
import type { Bot, BotGCP, GCPField, GCPSettingsInput } from "@/api/types"

// The same shapes internal/client/gcp accepts.
const SERVICE_ACCOUNT = /^[a-z][a-z0-9-]{4,28}[a-z0-9]@[a-z0-9.-]+\.iam\.gserviceaccount\.com$/
const PROJECT_ID = /^[a-z][a-z0-9-]{4,28}[a-z0-9]$/

// How often the tab asks again while the bot service hasn't answered a check.
const POLL_MS = 3000

function useBotGCP(botId: string) {
  const [data, setData] = useState<BotGCP | null>(null)
  const [error, setError] = useState<string | null>(null)
  const load = useCallback(
    () =>
      actions.getGCP(botId).then(
        (g) => {
          setData(g)
          setError(null)
        },
        (e: unknown) => setError(e instanceof Error ? e.message : String(e)),
      ),
    [botId],
  )
  useEffect(() => {
    void load()
  }, [load])
  const pending = data?.check.pending ?? false
  useEffect(() => {
    if (!pending) return
    const timer = setInterval(() => void load(), POLL_MS)
    return () => clearInterval(timer)
  }, [pending, load])
  return { data, error, setData, reload: load }
}

function serviceLabel(key: string) {
  switch (key) {
    case "logging":
      return "Cloud Logging"
    case "bigquery":
      return "BigQuery"
  }
  return key
}

function fieldLabel(t: T, service: string, f: GCPField) {
  switch (`${service}.${f.key}`) {
    case "logging.projects":
      return t("Projects to read logs in")
    case "bigquery.job_project":
      return t("Job project, where queries run")
    case "bigquery.data_projects":
      return t("Data projects, whose tables it reads")
  }
  return f.key
}

// Form state: each field's values as typed, separated by commas or spaces.
interface Draft {
  serviceAccount: string
  services: Record<string, { enabled: boolean; fields: Record<string, string> }>
}

function draftOf(g: BotGCP): Draft {
  return {
    serviceAccount: g.serviceAccount,
    services: Object.fromEntries(
      g.services.map((s) => [
        s.key,
        { enabled: s.enabled, fields: Object.fromEntries(s.fields.map((f) => [f.key, f.values.join(", ")])) },
      ]),
    ),
  }
}

function split(v: string) {
  return v
    .split(/[\s,]+/)
    .map((x) => x.trim())
    .filter(Boolean)
}

function inputOf(d: Draft): GCPSettingsInput {
  return {
    serviceAccount: d.serviceAccount.trim(),
    services: Object.fromEntries(
      Object.entries(d.services).map(([k, s]) => [
        k,
        { enabled: s.enabled, settings: Object.fromEntries(Object.entries(s.fields).map(([fk, v]) => [fk, split(v)])) },
      ]),
    ),
  }
}

// What's wrong with the draft, by "serviceAccount" or "<service>.<field>".
function validate(t: T, g: BotGCP, d: Draft): Record<string, string> {
  const errs: Record<string, string> = {}
  const sa = d.serviceAccount.trim()
  const anyOn = Object.values(d.services).some((s) => s.enabled)
  if (sa && !SERVICE_ACCOUNT.test(sa)) errs.serviceAccount = t("Want name@project.iam.gserviceaccount.com.")
  else if (!sa && anyOn) errs.serviceAccount = t("Required to turn a service on.")
  for (const s of g.services) {
    const ds = d.services[s.key]
    for (const f of s.fields) {
      const vals = split(ds.fields[f.key] ?? "")
      const key = `${s.key}.${f.key}`
      const bad = vals.find((v) => !PROJECT_ID.test(v))
      if (bad) errs[key] = t("Not a project ID: {value}.", { value: bad })
      else if (!f.multiple && vals.length > 1) errs[key] = t("One project only.")
      else if (new Set(vals).size < vals.length) errs[key] = t("A project is listed twice.")
      else if (ds.enabled && vals.length === 0) errs[key] = t("Required while the service is on.")
    }
  }
  return errs
}

export function GCPTab({ bot }: { bot: Bot }) {
  const { t } = useI18n()
  const { data, error, setData, reload } = useBotGCP(bot.id)
  if (!data) {
    return error ? (
      <EmptyState
        icon={<TriangleAlertIcon />}
        title={t("Couldn't load the Google Cloud settings")}
        action={
          <Button variant="outline" onClick={() => void reload()}>
            {t("Retry")}
          </Button>
        }
      >
        {error}
      </EmptyState>
    ) : (
      <EmptyState icon={<LoaderCircleIcon className="animate-spin" />} title={t("Loading…")} />
    )
  }
  return (
    <div className="flex flex-col gap-6">
      <SettingsCard key={JSON.stringify(draftOf(data))} bot={bot} gcp={data} onSaved={setData} />
      {data.serviceAccount && <CheckCard bot={bot} gcp={data} onChecked={setData} />}
      {data.serviceAccount && <CommandsCard gcp={data} />}
    </div>
  )
}

function SettingsCard({ bot, gcp, onSaved }: { bot: Bot; gcp: BotGCP; onSaved: (g: BotGCP) => void }) {
  const { lang, t } = useI18n()
  const initial = draftOf(gcp)
  const [draft, setDraft] = useState(initial)
  const [saving, setSaving] = useState(false)
  const errs = validate(t, gcp, draft)
  const dirty = JSON.stringify(draft) !== JSON.stringify(initial)
  const setService = (key: string, fn: (s: Draft["services"][string]) => Draft["services"][string]) =>
    setDraft((d) => ({ ...d, services: { ...d.services, [key]: fn(d.services[key]) } }))

  async function save() {
    setSaving(true)
    const g = await perform(
      () => actions.setGCP(bot.id, inputOf(draft)),
      (g) =>
        g.interrupted
          ? t("Saved. Stopped {n} running turns, which said so in their threads.", { n: g.interrupted })
          : t("Saved"),
    )
    setSaving(false)
    if (g) onSaved(g)
  }

  return (
    <Card>
      <CardHeader>
        <CardTitle className="flex items-center gap-2">
          {t("Google Cloud")} <AdminOnly />
        </CardTitle>
        <CardDescription>
          {lang === "ja" ? (
            <>
              ボット専用のサービスアカウントとして、エージェントに Google Cloud のデータを読ませます。sibot
              がそのアカウントのトークンをターンごとに発行し、オンにしたサービスのホストへのリクエストにだけ付けます。トークンがサンドボックスに入ることはありません。
            </>
          ) : (
            <>
              Lets the agent read data in Google Cloud as a service account of the bot's own. sibot mints its token
              before each turn and puts it only on requests to the enabled services' hosts; the token never enters
              the sandbox.
            </>
          )}
        </CardDescription>
      </CardHeader>
      <CardContent>
        <form
          className="flex flex-col gap-6"
          onSubmit={(e) => {
            e.preventDefault()
            void save()
          }}
        >
          <Field
            htmlFor="gcp-sa"
            label={t("Service account")}
            error={errs.serviceAccount}
            hint={t("sibot impersonates it. Grant it read roles only, with the commands below.")}
          >
            <Input
              id="gcp-sa"
              className="font-mono"
              placeholder="sibot-investigate@my-project.iam.gserviceaccount.com"
              value={draft.serviceAccount}
              aria-invalid={!!errs.serviceAccount}
              onChange={(e) => setDraft((d) => ({ ...d, serviceAccount: e.target.value }))}
            />
          </Field>
          {gcp.sharedWith.length > 0 && (
            <Alert className="border-amber-500/50 text-amber-800 dark:text-amber-300 [&>svg]:text-amber-600">
              <TriangleAlertIcon />
              <AlertTitle>{t("Other bots use this service account")}</AlertTitle>
              <AlertDescription className="text-amber-800/90 dark:text-amber-300/90">
                <span>
                  {t("They see the same data as this bot:")}{" "}
                  {gcp.sharedWith.map((b, i) => (
                    <span key={b.id}>
                      {i > 0 && ", "}
                      <Link className="underline" to={`/bots/${b.id}?tab=gcp`}>
                        {b.name}
                      </Link>
                    </span>
                  ))}
                </span>
              </AlertDescription>
            </Alert>
          )}

          {gcp.services.map((s) => {
            const ds = draft.services[s.key]
            return (
              <div key={s.key} className="flex flex-col gap-3 rounded-lg border p-4">
                <div className="flex flex-wrap items-center gap-3">
                  <Switch
                    id={`gcp-${s.key}`}
                    checked={ds.enabled}
                    onCheckedChange={(on) => setService(s.key, (x) => ({ ...x, enabled: on }))}
                  />
                  <label htmlFor={`gcp-${s.key}`} className="text-sm font-medium">
                    {serviceLabel(s.key)}
                  </label>
                  <Mono>{s.host}</Mono>
                </div>
                <p className="text-muted-foreground text-xs">
                  {ds.enabled === s.enabled
                    ? s.enabled
                      ? t("On. Turning it off takes effect from each thread's next turn, and stops the turns running now.")
                      : t("Off. Turning it on applies to new threads only.")
                    : ds.enabled
                      ? t("Applies to new threads only: threads already going keep what they started with.")
                      : t("Takes effect from each thread's next turn. Turns running now are stopped, and say so in their thread.")}
                </p>
                <div className="grid gap-3 sm:grid-cols-2">
                  {s.fields.map((f) => {
                    const key = `${s.key}.${f.key}`
                    return (
                      <Field
                        key={f.key}
                        htmlFor={`gcp-${key}`}
                        label={fieldLabel(t, s.key, f)}
                        error={errs[key]}
                        hint={
                          <>
                            {f.multiple ? t("Project IDs, separated by commas.") : t("A project ID.")}
                            {lang === "ja" ? "" : " "}
                            {t("Needs {role}.", { role: f.role })}
                          </>
                        }
                      >
                        <Input
                          id={`gcp-${key}`}
                          className="font-mono"
                          value={ds.fields[f.key] ?? ""}
                          aria-invalid={!!errs[key]}
                          onChange={(e) =>
                            setService(s.key, (x) => ({ ...x, fields: { ...x.fields, [f.key]: e.target.value } }))
                          }
                        />
                      </Field>
                    )
                  })}
                </div>
                {s.key === "bigquery" && (
                  <p className="text-muted-foreground text-xs">
                    {t(
                      "The agent is told to set maximumBytesBilled (10 GB) on every query. The real cap is a per-user daily query quota on the job project; see the README.",
                    )}
                  </p>
                )}
              </div>
            )
          })}

          <div className="flex justify-end gap-2">
            <Button type="button" variant="ghost" disabled={!dirty || saving} onClick={() => setDraft(initial)}>
              {t("Discard")}
            </Button>
            <Button type="submit" disabled={!dirty || saving || Object.keys(errs).length > 0}>
              {t("Save")}
            </Button>
          </div>
        </form>
      </CardContent>
    </Card>
  )
}

function CheckCard({ bot, gcp, onChecked }: { bot: Bot; gcp: BotGCP; onChecked: (g: BotGCP) => void }) {
  const { t } = useI18n()
  const c = gcp.check
  const byService = new Map(gcp.services.map((s) => [s.key, s]))
  return (
    <Card>
      <CardHeader>
        <CardTitle>{t("Permission check")}</CardTitle>
        <CardDescription>
          {t(
            "The bot service checks the service account when the settings change, when it starts, and when you ask: what the enabled services need, and what the disabled ones would no longer need.",
          )}
        </CardDescription>
      </CardHeader>
      <CardContent className="flex flex-col gap-4">
        <div className="flex flex-wrap items-center gap-3 text-sm">
          {c.pending ? (
            <span className="text-muted-foreground flex items-center gap-2">
              <LoaderCircleIcon className="size-4 animate-spin" />
              {t("Waiting for the bot service to check…")}
            </span>
          ) : c.checkedAt ? (
            <span className="text-muted-foreground" title={formatDate(c.checkedAt)}>
              {t("Checked {ago}", { ago: timeAgo(c.checkedAt) })}
            </span>
          ) : (
            <span className="text-muted-foreground">{t("Not checked yet")}</span>
          )}
          <Button
            type="button"
            variant="outline"
            size="sm"
            disabled={c.pending}
            onClick={() => void perform(() => actions.checkGCP(bot.id)).then((g) => g && onChecked(g))}
          >
            <RefreshCwIcon /> {t("Check again")}
          </Button>
        </div>

        {c.turnError && (
          <Alert variant="destructive">
            <TriangleAlertIcon />
            <AlertTitle>
              {t("The last turn ran without a token")}
              {c.turnErrorAt && <span className="font-normal"> · {timeAgo(c.turnErrorAt)}</span>}
            </AlertTitle>
            <AlertDescription className="break-all">{c.turnError}</AlertDescription>
          </Alert>
        )}
        {c.error && !c.pending && (
          <Alert variant="destructive">
            <TriangleAlertIcon />
            <AlertTitle>{t("Couldn't check the service account")}</AlertTitle>
            <AlertDescription className="break-all">{c.error}</AlertDescription>
          </Alert>
        )}
        {!c.pending && c.checkedAt && !c.error && c.findings.length === 0 && (
          <p className="flex items-center gap-2 text-sm">
            <CircleCheckIcon className="size-4 text-emerald-600" />
            {t("The service account holds what the enabled services need, and nothing the disabled ones would.")}
          </p>
        )}
        {c.findings.length > 0 && (
          <div className="overflow-x-auto rounded-lg border">
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>{t("Service")}</TableHead>
                  <TableHead>{t("Project")}</TableHead>
                  <TableHead>{t("Found")}</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {c.findings.map((f) => (
                  <TableRow key={`${f.service}.${f.field}.${f.resource}`}>
                    <TableCell className="align-top">
                      {serviceLabel(f.service)}{" "}
                      <Badge variant="secondary">{byService.get(f.service)?.enabled ? t("on") : t("off")}</Badge>
                    </TableCell>
                    <TableCell className="align-top">
                      <Mono className="text-foreground">{f.resource}</Mono>
                    </TableCell>
                    <TableCell className="flex flex-col gap-1 text-xs whitespace-normal">
                      {f.missing.length > 0 && (
                        <span className="text-destructive">
                          {t("Missing:")} <Mono className="text-destructive">{f.missing.join(", ")}</Mono>
                        </span>
                      )}
                      {f.unneeded.length > 0 && (
                        <span className="text-amber-700 dark:text-amber-400">
                          {t("Still held while the service is off:")}{" "}
                          <Mono className="text-amber-700 dark:text-amber-400">{f.unneeded.join(", ")}</Mono>
                        </span>
                      )}
                      {f.error && <span className="text-muted-foreground break-all">{f.error}</span>}
                    </TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          </div>
        )}
      </CardContent>
    </Card>
  )
}

function Commands({ lines }: { lines: string[] }) {
  const { t } = useI18n()
  return (
    <div className="flex flex-col gap-2">
      {lines.map((l) => (
        <div key={l} className="bg-muted flex items-start gap-2 rounded-md p-2">
          <code className="min-w-0 flex-1 font-mono text-xs break-all whitespace-pre-wrap">{l}</code>
          <CopyButton value={l} />
        </div>
      ))}
      {lines.length > 1 && (
        <div>
          <CopyAll lines={lines} label={t("Copy all")} />
        </div>
      )}
    </div>
  )
}

function CopyAll({ lines, label }: { lines: string[]; label: string }) {
  const { t } = useI18n()
  return (
    <Button
      type="button"
      variant="outline"
      size="sm"
      onClick={() => {
        void navigator.clipboard?.writeText(lines.join("\n") + "\n").catch(() => {})
        toast.success(t("Copied to clipboard"))
      }}
    >
      {label}
    </Button>
  )
}

function CommandsCard({ gcp }: { gcp: BotGCP }) {
  const { t } = useI18n()
  return (
    <Card>
      <CardHeader>
        <CardTitle className="flex items-center gap-2">
          <CloudIcon className="size-4" /> {t("IAM setup")}
        </CardTitle>
        <CardDescription>
          {t(
            "sibot never changes IAM. Run these yourself, as someone who can create service accounts and grant roles: create the account, grant it read roles on the enabled services' projects, and let the bot service mint its tokens (on this account only, not the whole project).",
          )}
        </CardDescription>
      </CardHeader>
      <CardContent className="flex flex-col gap-4">
        {!gcp.botPrincipalKnown && (
          <p className="text-muted-foreground text-xs">
            {t(
              "Running locally: replace YOUR_EMAIL with the account of the Application Default Credentials that run sibot. On Cloud Run the command names the bot service's account.",
            )}
          </p>
        )}
        <Commands lines={gcp.commands.setup} />
        {gcp.commands.cleanup.length > 0 && (
          <>
            <p className="text-sm font-medium">{t("Revoke what the disabled services no longer need")}</p>
            <Commands lines={gcp.commands.cleanup} />
          </>
        )}
      </CardContent>
    </Card>
  )
}
