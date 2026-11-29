import { PlusIcon, TriangleAlertIcon, XIcon } from "lucide-react"
import { useState } from "react"
import { Controller, useForm, useWatch } from "react-hook-form"
import { toast } from "sonner"

import { AdminOnly, Field, Mono } from "@/components/app/common"
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert"
import { Button } from "@/components/ui/button"
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card"
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog"
import { Input } from "@/components/ui/input"
import { RadioGroup, RadioGroupItem } from "@/components/ui/radio-group"
import { Switch } from "@/components/ui/switch"
import { useI18n } from "@/i18n"
import { VALIDATE } from "@/lib/form"
import { validateHost } from "@/lib/sibot"
import { actions } from "@/mock/store"
import type { Bot, Networking } from "@/mock/types"

function configJson(name: string, n: Networking) {
  return JSON.stringify(
    {
      name,
      config: {
        type: "cloud",
        networking: {
          type: n.type,
          ...(n.type === "limited" && { allowed_hosts: n.allowedHosts }),
          allow_package_managers: n.allowPackageManagers,
          allow_mcp_servers: n.allowMcpServers,
        },
      },
    },
    null,
    2,
  ).split("\n")
}

// Line diff via LCS; inputs are small JSON documents.
function lineDiff(a: string[], b: string[]) {
  const dp = Array.from({ length: a.length + 1 }, () => new Array<number>(b.length + 1).fill(0))
  for (let i = a.length - 1; i >= 0; i--)
    for (let j = b.length - 1; j >= 0; j--)
      dp[i][j] = a[i] === b[j] ? dp[i + 1][j + 1] + 1 : Math.max(dp[i + 1][j], dp[i][j + 1])
  const out: { op: " " | "-" | "+"; line: string }[] = []
  let i = 0
  let j = 0
  while (i < a.length && j < b.length) {
    if (a[i] === b[j]) {
      out.push({ op: " ", line: a[i] })
      i++
      j++
    } else if (dp[i + 1][j] >= dp[i][j + 1]) out.push({ op: "-", line: a[i++] })
    else out.push({ op: "+", line: b[j++] })
  }
  while (i < a.length) out.push({ op: "-", line: a[i++] })
  while (j < b.length) out.push({ op: "+", line: b[j++] })
  return out
}

function HostsEditor({ value, onChange }: { value: string[]; onChange: (v: string[]) => void }) {
  const [draft, setDraft] = useState("")
  const [error, setError] = useState<string | null>(null)
  const { t } = useI18n()
  function add() {
    const host = draft.trim()
    const err = (VALIDATE ? validateHost(host) : null) ?? (value.includes(host) ? "Already in the list." : null)
    setError(err)
    if (err) return
    onChange([...value, host])
    setDraft("")
  }
  return (
    <div className="flex flex-col gap-3">
      <div className="flex gap-2">
        <Input
          id="host-draft"
          value={draft}
          placeholder={t("api.example.com or *.example.com")}
          className="font-mono"
          aria-invalid={!!error}
          onChange={(e) => {
            setDraft(e.target.value)
            setError(null)
          }}
          onKeyDown={(e) => {
            if (e.key === "Enter") {
              e.preventDefault()
              add()
            }
          }}
        />
        <Button type="button" variant="outline" onClick={add}>
          <PlusIcon /> {t("Add")}
        </Button>
      </div>
      {error && <p className="text-destructive text-xs">{t(error)}</p>}
      {value.length === 0 ? (
        <p className="text-muted-foreground text-sm">
          {t("No hosts: the sandbox can't reach the internet, and web_fetch / web_search return nothing.")}
        </p>
      ) : (
        <ul className="divide-y rounded-lg border">
          {value.map((host) => (
            <li key={host} className="flex items-center justify-between px-3 py-1.5">
              <Mono className="text-foreground text-sm">{host}</Mono>
              <Button
                type="button"
                variant="ghost"
                size="icon-xs"
                aria-label={t("Remove {host}", { host })}
                onClick={() => onChange(value.filter((x) => x !== host))}
              >
                <XIcon />
              </Button>
            </li>
          ))}
        </ul>
      )}
    </div>
  )
}

export function EnvironmentTab({ bot }: { bot: Bot }) {
  const current = bot.environment.networking
  const form = useForm<Networking>({ defaultValues: current })
  const values = useWatch({ control: form.control }) as Networking
  const [pending, setPending] = useState<Networking | null>(null)
  const normalize = (n: Networking): Networking => ({ ...n, allowedHosts: n.type === "limited" ? n.allowedHosts : [] })
  const diff = pending ? lineDiff(configJson(bot.environment.name, current), configJson(bot.environment.name, normalize(pending))) : []
  const { lang, t } = useI18n()
  const hostsChanged = pending && JSON.stringify(normalize(pending).allowedHosts) !== JSON.stringify(current.allowedHosts)

  return (
    <>
      <form className="flex flex-col gap-6" onSubmit={form.handleSubmit(setPending)}>
        <Card>
          <CardHeader>
            <CardTitle>{t("Networking")}</CardTitle>
            <CardDescription>
              {lang === "ja" ? (
                <>
                  <Mono>{bot.environment.name}</Mono>{" "}
                  のサンドボックスからの外向きアクセスです。ホストは web_fetch と web_search の接続先も制限します。変更は新しいセッションから適用されます。
                </>
              ) : (
                <>
                  Outbound access from the sandbox of <Mono>{bot.environment.name}</Mono>. Hosts also bound web_fetch
                  and web_search. Changes apply to new sessions.
                </>
              )}
            </CardDescription>
          </CardHeader>
          <CardContent className="flex flex-col gap-6">
            <Controller
              control={form.control}
              name="type"
              render={({ field }) => (
                <RadioGroup value={field.value} onValueChange={field.onChange} className="grid gap-3 md:grid-cols-2">
                  <label className="has-[[data-state=checked]]:border-primary flex gap-3 rounded-lg border p-3">
                    <RadioGroupItem value="limited" className="mt-0.5" />
                    <div>
                      <div className="text-sm font-medium">limited</div>
                      <div className="text-muted-foreground text-xs">{t("Only the hosts listed below. Recommended.")}</div>
                    </div>
                  </label>
                  <label className="has-[[data-state=checked]]:border-primary flex gap-3 rounded-lg border p-3">
                    <RadioGroupItem value="unrestricted" className="mt-0.5" />
                    <div>
                      <div className="text-sm font-medium">unrestricted</div>
                      <div className="text-muted-foreground text-xs">{t("Any host on the internet.")}</div>
                    </div>
                  </label>
                </RadioGroup>
              )}
            />
            {values.type === "unrestricted" && (
              <Alert className="border-amber-500/50 text-amber-800 dark:text-amber-300 [&>svg]:text-amber-600">
                <TriangleAlertIcon />
                <AlertTitle>{t("The agent can reach any host")}</AlertTitle>
                <AlertDescription className="text-amber-800/90 dark:text-amber-300/90">
                  {t(
                    "Slack messages are untrusted input. With open networking, a crafted message could make the agent send thread contents anywhere.",
                  )}
                </AlertDescription>
              </Alert>
            )}
            {values.type === "limited" && (
              <Field
                label={
                  <span className="flex items-center gap-2">
                    allowed_hosts <AdminOnly />
                  </span>
                }
                hint={t(
                  "Bare hostnames only: no scheme, port or path. example.com matches exactly; *.example.com covers subdomains.",
                )}
              >
                <Controller
                  control={form.control}
                  name="allowedHosts"
                  render={({ field }) => <HostsEditor value={field.value} onChange={field.onChange} />}
                />
              </Field>
            )}
            <div className="flex flex-col gap-4">
              <label className="flex items-start gap-3">
                <Controller
                  control={form.control}
                  name="allowPackageManagers"
                  render={({ field }) => <Switch checked={field.value} onCheckedChange={field.onChange} />}
                />
                <div>
                  <div className="font-mono text-sm">allow_package_managers</div>
                  <div className="text-muted-foreground text-xs">
                    {t(
                      "Adds a fixed list of registries (PyPI, npm, GitHub, apt, …) for the sandbox only, not for the web tools.",
                    )}
                  </div>
                </div>
              </label>
              <label className="flex items-start gap-3">
                <Controller
                  control={form.control}
                  name="allowMcpServers"
                  render={({ field }) => <Switch checked={field.value} onCheckedChange={field.onChange} />}
                />
                <div>
                  <div className="font-mono text-sm">allow_mcp_servers</div>
                  <div className="text-muted-foreground text-xs">
                    {t("Lets the sandbox reach MCP servers configured on the agent.")}
                  </div>
                </div>
              </label>
            </div>
          </CardContent>
        </Card>
        <div className="flex justify-end gap-2">
          <Button type="button" variant="ghost" disabled={!form.formState.isDirty} onClick={() => form.reset(current)}>
            {t("Discard")}
          </Button>
          <Button type="submit" disabled={!form.formState.isDirty}>
            {t("Review changes")}
          </Button>
        </div>
      </form>

      <Dialog open={!!pending} onOpenChange={(o) => !o && setPending(null)}>
        <DialogContent className="sm:max-w-2xl">
          <DialogHeader>
            <DialogTitle>{t("Apply these networking changes?")}</DialogTitle>
            <DialogDescription>
              {lang === "ja" ? (
                <>
                  Managed Agents API に <Mono>{bot.environment.name}</Mono> として送信されます。{bot.name}{" "}
                  の新しいセッションから使われ、実行中のセッションは今のサンドボックスのまま続きます。
                </>
              ) : (
                <>
                  Sent to the Managed Agents API for <Mono>{bot.environment.name}</Mono>. New sessions of {bot.name}{" "}
                  use it; running sessions keep their sandbox.
                </>
              )}
            </DialogDescription>
          </DialogHeader>
          {hostsChanged && (
            <p className="flex items-center gap-2 text-sm">
              <AdminOnly /> {t("Changing allowed_hosts will require the admin role.")}
            </p>
          )}
          <div className="bg-muted max-h-96 overflow-auto rounded-lg py-3 font-mono text-xs leading-relaxed">
            {diff.map((d, i) => (
              <div
                key={i}
                className={
                  d.op === "+"
                    ? "bg-emerald-500/15 px-3 whitespace-pre text-emerald-800 dark:text-emerald-300"
                    : d.op === "-"
                      ? "bg-destructive/15 text-destructive px-3 whitespace-pre"
                      : "px-3 whitespace-pre"
                }
              >
                {d.op} {d.line}
              </div>
            ))}
          </div>
          <DialogFooter>
            <Button variant="ghost" onClick={() => setPending(null)}>
              {t("Cancel")}
            </Button>
            <Button
              onClick={() => {
                if (!pending) return
                actions.updateNetworking(bot.id, normalize(pending))
                toast.success(t("Environment updated"))
                form.reset(normalize(pending))
                setPending(null)
              }}
            >
              {t("Apply")}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </>
  )
}
