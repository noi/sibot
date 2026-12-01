import { schemaResolver } from "@/lib/form"
import { ExternalLinkIcon, PinIcon, TriangleAlertIcon } from "lucide-react"
import { useState } from "react"
import { useForm } from "react-hook-form"
import { toast } from "sonner"
import { z } from "zod"

import { Field, Mono } from "@/components/app/common"
import { agentFieldsSchema } from "@/components/bot/agent"
import { AgentFields } from "@/components/bot/agent-fields"
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert"
import { Badge } from "@/components/ui/badge"
import { Button } from "@/components/ui/button"
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card"
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog"
import { Input } from "@/components/ui/input"
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table"
import { useI18n } from "@/i18n"
import { consoleAgentUrl, formatDate, LANGUAGE_NAMES } from "@/lib/sibot"
import { actions, perform } from "@/api/store"
import type { AgentVersion, Bot, BotAgent, PromptLanguage } from "@/api/types"

const schema = agentFieldsSchema.extend({
  summary: z.string().trim().min(1, "Say what changed; it shows in the version history.").max(200),
})

type Values = z.infer<typeof schema>

function fromVersion(v: AgentVersion, language: PromptLanguage): Values {
  return { model: v.model, tools: v.tools, systemPrompt: v.prompt, language, summary: "" }
}

export function AgentTab({ bot, agent }: { bot: Bot; agent: BotAgent }) {
  const latest = agent.versions[0]
  const form = useForm<Values>({ resolver: schemaResolver(schema), defaultValues: fromVersion(latest, agent.language) })
  const [viewing, setViewing] = useState<AgentVersion | null>(null)
  const pinned = agent.pinnedVersion
  const { lang, t } = useI18n()

  return (
    <div className="flex flex-col gap-6">
      {agent.fixedOutdated && !agent.changedOutside && (
        <Alert>
          <TriangleAlertIcon />
          <AlertTitle>
            {latest.fixedLanguage && latest.fixedLanguage !== agent.language
              ? t("v{version} has sibot's fixed part in {language}, not in the bot's language", {
                  version: latest.version,
                  language: LANGUAGE_NAMES[latest.fixedLanguage],
                })
              : t("sibot's fixed part is newer than v{version}'s", { version: latest.version })}
          </AlertTitle>
          <AlertDescription>
            {t("Saving makes a new version with the current fixed part. Until then, new sessions keep the old one.")}
          </AlertDescription>
        </Alert>
      )}
      {agent.changedOutside && (
        <Alert className="border-amber-500/50 text-amber-800 dark:text-amber-300 [&>svg]:text-amber-600">
          <TriangleAlertIcon />
          <AlertTitle>{t("v{version} was made outside sibot", { version: latest.version })}</AlertTitle>
          <AlertDescription className="text-amber-800/90 dark:text-amber-300/90">
            {lang === "ja" ? (
              <>
                Console で <Mono className="text-inherit">{agent.name}</Mono>{" "}
                が変更されました。フォームにはそのバージョンが表示されています。ここで保存すると、表示中の内容から v
                {latest.version + 1} が作成されます。
              </>
            ) : (
              <>
                Someone changed <Mono className="text-inherit">{agent.name}</Mono> in the Console. The form shows
                that version; saving here makes v{latest.version + 1} from what you see.
              </>
            )}
          </AlertDescription>
        </Alert>
      )}
      <Card>
        <CardHeader>
          <CardTitle className="flex flex-wrap items-center gap-2">
            {t("Agent")} <Badge variant="outline">v{latest.version}</Badge>
          </CardTitle>
          <CardDescription className="flex flex-wrap items-center gap-x-2">
            <Mono>{agent.name}</Mono>
            <a
              href={consoleAgentUrl(agent.id)}
              target="_blank"
              rel="noreferrer"
              className="inline-flex items-center gap-1 text-xs underline"
            >
              Console <ExternalLinkIcon className="size-3" />
            </a>
          </CardDescription>
        </CardHeader>
        <CardContent>
          <form
            className="flex flex-col gap-4"
            onSubmit={form.handleSubmit(async (v) => {
              const version = await perform(() =>
                actions.saveAgentVersion(
                  bot.id,
                  { model: v.model, tools: v.tools, prompt: v.systemPrompt, summary: v.summary, language: v.language },
                  latest.version,
                ),
              )
              if (version === undefined) return
              toast.success(t("Saved as v{version}", { version }), {
                description:
                  pinned === null
                    ? t("New sessions use it.")
                    : t("New sessions stay on v{pinned} until you unpin.", { pinned }),
              })
            })}
          >
            <AgentFields control={form.control} errors={form.formState.errors} />
            <Field
              htmlFor="agent-summary"
              label={t("Change summary")}
              error={form.formState.errors.summary?.message}
              hint={t("Saving creates v{version}. Running sessions keep the version they started on.", {
                version: latest.version + 1,
              })}
            >
              <Input id="agent-summary" placeholder={t("e.g. Answer in shorter paragraphs")} {...form.register("summary")} />
            </Field>
            <div className="flex justify-end gap-2">
              <Button
                type="button"
                variant="ghost"
                disabled={!form.formState.isDirty}
                onClick={() => form.reset(fromVersion(latest, agent.language))}
              >
                {t("Discard")}
              </Button>
              <Button type="submit" disabled={!form.formState.isDirty}>
                {t("Save as v{version}", { version: latest.version + 1 })}
              </Button>
            </div>
          </form>
        </CardContent>
      </Card>

      <Card>
        <CardHeader>
          <CardTitle>{t("Versions")}</CardTitle>
          <CardDescription>
            {pinned === null
              ? t("New sessions use the latest version.")
              : t("New sessions use v{pinned}, pinned. Unpin to follow the latest (v{latest}).", {
                  pinned,
                  latest: latest.version,
                })}
          </CardDescription>
        </CardHeader>
        <CardContent className="flex flex-col gap-3">
          {pinned !== null && (
            <div>
              <Button
                variant="outline"
                size="sm"
                onClick={() => void perform(() => actions.setPinnedVersion(bot.id, null), t("Following the latest version"))}
              >
                {t("Use latest (v{version})", { version: latest.version })}
              </Button>
            </div>
          )}
          <div className="overflow-hidden rounded-lg border">
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>{t("Version")}</TableHead>
                  <TableHead>{t("Change")}</TableHead>
                  <TableHead>{t("Model")}</TableHead>
                  <TableHead />
                </TableRow>
              </TableHeader>
              <TableBody>
                {agent.versions.map((v) => {
                  const inUse = pinned === null ? v.version === latest.version : v.version === pinned
                  return (
                    <TableRow key={v.version}>
                      <TableCell className="align-top">
                        <span className="inline-flex flex-wrap items-center gap-1">
                          v{v.version}
                          {inUse && <Badge variant="secondary">{t("in use")}</Badge>}
                          {pinned === v.version && <PinIcon className="size-3" aria-label={t("pinned")} />}
                        </span>
                      </TableCell>
                      <TableCell className="align-top whitespace-normal">
                        <div>{v.summary || (v.bySibot ? "" : t("Made outside sibot"))}</div>
                        <div className="text-muted-foreground text-xs">{formatDate(v.createdAt)}</div>
                      </TableCell>
                      <TableCell className="align-top">
                        <Mono>{v.model}</Mono>
                      </TableCell>
                      <TableCell className="text-right align-top">
                        <div className="flex justify-end gap-1">
                          <Button variant="ghost" size="xs" onClick={() => setViewing(v)}>
                            {t("View")}
                          </Button>
                          {pinned !== v.version && (
                            <Button
                              variant="ghost"
                              size="xs"
                              onClick={() =>
                                void perform(
                                  () => actions.setPinnedVersion(bot.id, v.version),
                                  t("Pinned to v{version}", { version: v.version }),
                                )
                              }
                            >
                              {t("Pin")}
                            </Button>
                          )}
                        </div>
                      </TableCell>
                    </TableRow>
                  )
                })}
              </TableBody>
            </Table>
          </div>
        </CardContent>
      </Card>

      <Dialog open={!!viewing} onOpenChange={(o) => !o && setViewing(null)}>
        <DialogContent className="sm:max-w-2xl">
          <DialogHeader>
            <DialogTitle>v{viewing?.version}</DialogTitle>
            <DialogDescription>
              {viewing && `${viewing.summary} · ${formatDate(viewing.createdAt)}`}
            </DialogDescription>
          </DialogHeader>
          {viewing && (
            <div className="flex flex-col gap-3 text-sm">
              <div className="flex flex-wrap items-center gap-2">
                <Mono className="text-foreground">{viewing.model}</Mono>
                {viewing.fixedLanguage && <Badge variant="outline">{LANGUAGE_NAMES[viewing.fixedLanguage]}</Badge>}
                {viewing.tools.map((tool) => (
                  <Badge key={tool} variant="secondary" className="font-mono">
                    {tool}
                  </Badge>
                ))}
              </div>
              <pre className="bg-muted max-h-96 overflow-auto rounded-lg p-4 font-mono text-xs whitespace-pre-wrap">
                {viewing.systemPrompt}
              </pre>
            </div>
          )}
        </DialogContent>
      </Dialog>
    </div>
  )
}
