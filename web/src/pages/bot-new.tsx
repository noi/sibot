import { mockResolver } from "@/lib/form"
import { CheckIcon, CircleCheckIcon } from "lucide-react"
import { useState, type ReactNode } from "react"
import { Controller, useForm } from "react-hook-form"
import { useNavigate } from "react-router"
import { toast } from "sonner"
import { z } from "zod"

import { ChannelsEditor } from "@/components/app/allow-lists"
import { DefinitionList, Field, Mono, PageHeader } from "@/components/app/common"
import { ManifestBox, TokenForm } from "@/components/app/slack"
import { agentFieldsSchema, type AgentFieldValues } from "@/components/bot/agent"
import { AgentFields } from "@/components/bot/agent-fields"
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert"
import { Button } from "@/components/ui/button"
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card"
import { Input } from "@/components/ui/input"
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import { Textarea } from "@/components/ui/textarea"
import { cn } from "@/lib/utils"
import { useI18n } from "@/i18n"
import { workspaces } from "@/mock/data"
import { actions, useDB } from "@/mock/store"
import type { AllowedChannel, SlackWorkspace } from "@/mock/types"

const STEPS = ["Name", "Slack app", "Agent", "Channels"] as const

const nameSchema = z.object({
  name: z
    .string()
    .min(1, "Enter a name.")
    .max(35, "Slack limits app names to 35 characters.")
    .regex(/^[a-z0-9][a-z0-9-]*$/, "Lowercase letters, digits and hyphens."),
  description: z.string().max(140),
})

function Stepper({ step }: { step: number }) {
  const { t } = useI18n()
  return (
    <ol className="mb-6 flex flex-wrap gap-2">
      {STEPS.map((s, i) => (
        <li
          key={s}
          className={cn(
            "flex items-center gap-2 rounded-full border px-3 py-1 text-sm",
            i === step && "border-primary bg-primary text-primary-foreground",
            i < step && "text-muted-foreground",
          )}
        >
          <span className="flex size-5 items-center justify-center rounded-full text-xs">
            {i < step ? <CheckIcon className="size-3.5" /> : i + 1}
          </span>
          {t(s)}
        </li>
      ))}
    </ol>
  )
}

export function BotNewPage() {
  const db = useDB()
  const navigate = useNavigate()
  const [step, setStep] = useState(0)
  const [meta, setMeta] = useState({ name: "", description: "" })
  const [workspace, setWorkspace] = useState<SlackWorkspace | null>(null)
  const [agent, setAgent] = useState<(AgentFieldValues & { template: string }) | null>(null)
  const [channels, setChannels] = useState<AllowedChannel[]>([])
  const nameForm = useForm<z.infer<typeof nameSchema>>({ resolver: mockResolver(nameSchema), defaultValues: meta })
  const { lang, t } = useI18n()

  const back = step > 0 && (
    <Button type="button" variant="ghost" onClick={() => setStep(step - 1)}>
      {t("Back")}
    </Button>
  )

  function create() {
    if (!agent || !workspace) return
    const id = actions.createBot({ ...meta, workspace, ...agent, channels })
    toast.success(t("{name} created", { name: meta.name }), {
      description: t("sibot created its agent, environment and memory store. The bot starts stopped."),
    })
    navigate(`/bots/${id}`)
  }

  return (
    <>
      <PageHeader
        back={{ to: "/bots", label: t("Bots") }}
        title={t("New bot")}
        description={t("One Slack app per bot.")}
      />
      <Stepper step={step} />

      {step === 0 && (
        <Card className="max-w-xl">
          <CardHeader>
            <CardTitle>{t("Name")}</CardTitle>
            <CardDescription>{t("Used as the Slack app name and the bot's display name.")}</CardDescription>
          </CardHeader>
          <CardContent>
            <form
              className="flex flex-col gap-4"
              onSubmit={nameForm.handleSubmit((v) => {
                setMeta(v)
                setStep(1)
              })}
            >
              <Field htmlFor="name" label={t("Name")} error={nameForm.formState.errors.name?.message}>
                <Input id="name" placeholder={t("e.g. support-bot")} {...nameForm.register("name")} />
              </Field>
              <Field htmlFor="desc" label={t("Description")} hint={t("Optional. Shown in Slack's app directory.")}>
                <Textarea id="desc" rows={2} {...nameForm.register("description")} />
              </Field>
              <div className="flex justify-end">
                <Button type="submit">{t("Next")}</Button>
              </div>
            </form>
          </CardContent>
        </Card>
      )}

      {step === 1 && (
        <Card>
          <CardHeader>
            <CardTitle>{t("Slack app")}</CardTitle>
            <CardDescription>
              {t(
                "Create the app from the manifest, then paste its two tokens. sibot runs auth.test with the bot token to find the workspace.",
              )}{" "}
              {lang === "ja" ? (
                <>
                  Socket Mode と <Mono>app_mention</Mono> イベントのみを使い、外部には何も公開しません。
                </>
              ) : (
                <>
                  Socket Mode and the <Mono>app_mention</Mono> event only; nothing is exposed publicly.
                </>
              )}
            </CardDescription>
          </CardHeader>
          <CardContent className="grid gap-6 lg:grid-cols-2">
            <div className="flex min-w-0 flex-col gap-2">
              <h3 className="text-sm font-medium">{t("1. Create the app")}</h3>
              <ManifestBox name={meta.name} description={meta.description} />
            </div>
            <div className="flex min-w-0 flex-col gap-2">
              <h3 className="text-sm font-medium">{t("2. Paste the tokens")}</h3>
              {workspace ? (
                <>
                  <Alert>
                    <CircleCheckIcon />
                    <AlertTitle>auth.test ok</AlertTitle>
                    <AlertDescription>
                      <DefinitionList
                        items={[
                          [t("Workspace"), <span key="v">{workspace.name} <Mono>{workspace.teamId}</Mono></span>],
                          [t("Bot user"), <span key="v">@{meta.name} <Mono>U09NEWBOT9</Mono></span>],
                        ]}
                      />
                    </AlertDescription>
                  </Alert>
                  <div>
                    <Button variant="ghost" size="sm" onClick={() => setWorkspace(null)}>
                      {t("Re-enter tokens")}
                    </Button>
                  </div>
                </>
              ) : (
                <TokenForm
                  credentials={null}
                  requireBoth
                  submitLabel={t("Verify tokens")}
                  onSave={() => setWorkspace(workspaces[0])}
                />
              )}
            </div>
            <div className="flex justify-end gap-2 lg:col-span-2">
              {back}
              <Button disabled={!workspace} onClick={() => setStep(2)}>
                {t("Next")}
              </Button>
            </div>
          </CardContent>
        </Card>
      )}

      {step === 2 && (
        <AgentStep
          initial={agent}
          defaultModel={db.settings.defaultModel}
          back={back}
          onNext={(v) => {
            setAgent(v)
            setStep(3)
          }}
        />
      )}

      {step === 3 && workspace && (
        <Card>
          <CardHeader>
            <CardTitle>{t("Allowed channels")}</CardTitle>
            <CardDescription>
              {t("Optional. You can leave this empty and add channels later; until then the bot answers no one.")}
            </CardDescription>
          </CardHeader>
          <CardContent className="flex flex-col gap-4">
            <ChannelsEditor teamId={workspace.teamId} value={channels} onChange={setChannels} />
            <div className="flex justify-end gap-2">
              {back}
              <Button onClick={create}>{t("Create bot")}</Button>
            </div>
          </CardContent>
        </Card>
      )}
    </>
  )
}

const agentStepSchema = agentFieldsSchema.extend({ template: z.string() })

function AgentStep({
  initial,
  defaultModel,
  back,
  onNext,
}: {
  initial: z.infer<typeof agentStepSchema> | null
  defaultModel: string
  back: ReactNode
  onNext: (v: z.infer<typeof agentStepSchema>) => void
}) {
  const db = useDB()
  const { lang, t } = useI18n()
  const first = db.templates[0]
  const form = useForm<z.infer<typeof agentStepSchema>>({
    resolver: mockResolver(agentStepSchema),
    defaultValues: initial ?? {
      template: first.name,
      model: first.model || defaultModel,
      tools: first.tools,
      systemPrompt: first.systemPrompt,
    },
  })
  return (
    <Card>
      <CardHeader>
        <CardTitle>{t("Agent")}</CardTitle>
        <CardDescription>
          {lang === "ja" ? (
            <>
              sibot はこのボット用にエージェント、環境、メモリストアを作成します。名前は{" "}
              <Mono>sibot-agent-&lt;bot id&gt;</Mono> などになります。
            </>
          ) : (
            <>
              sibot creates an agent, an environment and a memory store for this bot, named{" "}
              <Mono>sibot-agent-&lt;bot id&gt;</Mono> and so on.
            </>
          )}{" "}
          {t(
            "The environment starts with limited networking and no hosts; the memory store starts off. Change both on the bot's page later.",
          )}
        </CardDescription>
      </CardHeader>
      <CardContent>
        <form className="flex flex-col gap-4" onSubmit={form.handleSubmit(onNext)}>
          <Field label={t("Start from")} hint={t("Templates come from agents/*.md imported in Settings.")}>
            <Controller
              control={form.control}
              name="template"
              render={({ field }) => (
                <Select
                  value={field.value}
                  onValueChange={(name) => {
                    const tpl = db.templates.find((x) => x.name === name)
                    field.onChange(name)
                    if (tpl) {
                      form.setValue("model", tpl.model || defaultModel)
                      form.setValue("tools", tpl.tools)
                      form.setValue("systemPrompt", tpl.systemPrompt)
                    }
                  }}
                >
                  <SelectTrigger className="w-72">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    {db.templates.map((tpl) => (
                      <SelectItem key={tpl.name} value={tpl.name}>
                        {tpl.name} <span className="text-muted-foreground">· {tpl.description}</span>
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              )}
            />
          </Field>
          <AgentFields control={form.control} register={form.register} errors={form.formState.errors} />
          <div className="flex justify-end gap-2">
            {back}
            <Button type="submit">{t("Next")}</Button>
          </div>
        </form>
      </CardContent>
    </Card>
  )
}
