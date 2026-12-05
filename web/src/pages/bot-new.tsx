import { schemaResolver } from "@/lib/form"
import { CheckIcon, CircleCheckIcon } from "lucide-react"
import { useState, type ReactNode } from "react"
import { useForm } from "react-hook-form"
import { useNavigate } from "react-router"
import { toast } from "sonner"
import { z } from "zod"

import { ScopeChoice } from "@/components/app/allow-lists"
import { DefinitionList, Field, Mono, PageHeader } from "@/components/app/common"
import { ManifestBox, TokenForm } from "@/components/app/slack"
import { useSlackSetup } from "@/hooks/use-slack-setup"
import { agentFieldsSchema, type AgentFieldValues } from "@/components/bot/agent"
import { AgentFields } from "@/components/bot/agent-fields"
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert"
import { Button } from "@/components/ui/button"
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card"
import { Input } from "@/components/ui/input"
import { Textarea } from "@/components/ui/textarea"
import { cn } from "@/lib/utils"
import { ctx, useI18n } from "@/i18n"
import { actions, perform, useDB, type Tokens } from "@/api/store"
import type { AuthTest, Scope } from "@/api/types"

const STEPS = ["Name", "Slack app", "Agent", ctx("bot tab", "Access")] as const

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
  const navigate = useNavigate()
  const [step, setStep] = useState(0)
  const http = useSlackSetup().transport === "http"
  const [meta, setMeta] = useState({ name: "", description: "" })
  // The tokens stay in this page until the bot is created; the server checks
  // them again then.
  const [slack, setSlack] = useState<{ tokens: Tokens; auth: AuthTest } | null>(null)
  const [agent, setAgent] = useState<AgentFieldValues | null>(null)
  // Channels start closed, users open: a new bot answers no one until it
  // is given channels, and then everyone in them.
  const [channelScope, setChannelScope] = useState<Scope>("listed")
  const [userScope, setUserScope] = useState<Scope>("all")
  const nameForm = useForm<z.infer<typeof nameSchema>>({ resolver: schemaResolver(nameSchema), defaultValues: meta })
  const { lang, t } = useI18n()

  const back = step > 0 && (
    <Button type="button" variant="ghost" onClick={() => setStep(step - 1)}>
      {t("Back")}
    </Button>
  )

  const [creating, setCreating] = useState(false)
  async function create() {
    if (!agent || !slack) return
    setCreating(true)
    const bot = await perform(() =>
      actions.createBot({
        ...meta,
        model: agent.model,
        tools: agent.tools,
        prompt: agent.systemPrompt,
        language: agent.language,
        channelScope,
        userScope,
        slack: slack.tokens,
      }),
    )
    setCreating(false)
    if (!bot) return
    toast.success(t("{name} created", { name: meta.name }), {
      description: t("sibot created its agent, environment and memory store. The bot starts stopped."),
    })
    navigate(`/bots/${bot.id}`)
  }

  async function verify(tokens: Tokens) {
    const auth = await perform(() => actions.verifySlack(tokens))
    if (!auth) return
    if (!auth.ok) {
      toast.error(auth.error ?? t("Slack rejected the tokens"))
      return
    }
    setSlack({ tokens, auth })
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
              {http
                ? t(
                    "Create the app with the button, then paste its bot token and signing secret. sibot runs auth.test with the bot token to find the workspace.",
                  )
                : t(
                    "Create the app with the button, then paste its two tokens. sibot runs auth.test with the bot token to find the workspace.",
                  )}{" "}
              {lang === "ja" ? (
                http ? (
                  <>
                    <Mono>app_mention</Mono> イベントのみを使い、Slack がボットサービスの URL に送ります。
                  </>
                ) : (
                  <>
                    Socket Mode と <Mono>app_mention</Mono> イベントのみを使い、外部には何も公開しません。
                  </>
                )
              ) : http ? (
                <>
                  The <Mono>app_mention</Mono> event only, which Slack sends to the bot service&apos;s URL.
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
              {slack ? (
                <>
                  <Alert>
                    <CircleCheckIcon />
                    <AlertTitle>{t("Tokens ok")}</AlertTitle>
                    <AlertDescription>
                      <DefinitionList
                        items={[
                          [t("Workspace"), <span key="v">{slack.auth.team.name} <Mono>{slack.auth.team.teamId}</Mono></span>],
                          [t("Bot user"), <span key="v">@{slack.auth.botUserName} <Mono>{slack.auth.botUserId}</Mono></span>],
                          [t("App"), <Mono key="v">{slack.auth.appId}</Mono>],
                        ]}
                      />
                    </AlertDescription>
                  </Alert>
                  <div>
                    <Button variant="ghost" size="sm" onClick={() => setSlack(null)}>
                      {t("Re-enter tokens")}
                    </Button>
                  </div>
                </>
              ) : (
                <TokenForm credentials={null} submitLabel={t("Verify tokens")} onSave={verify} />
              )}
            </div>
            <div className="flex justify-end gap-2 lg:col-span-2">
              {back}
              <Button disabled={!slack} onClick={() => setStep(2)}>
                {t("Next")}
              </Button>
            </div>
          </CardContent>
        </Card>
      )}

      {step === 2 && (
        <AgentStep
          initial={agent}
          back={back}
          onNext={(v) => {
            setAgent(v)
            setStep(3)
          }}
        />
      )}

      {step === 3 && slack && (
        <Card>
          <CardHeader>
            <CardTitle>{t(ctx("bot tab", "Access"))}</CardTitle>
            <CardDescription>
              {t("Pick the channels and users themselves on the bot's Access tab once it exists: the lists come from Slack.")}
            </CardDescription>
          </CardHeader>
          <CardContent className="flex flex-col gap-6">
            <section className="flex flex-col gap-3">
              <h3 className="text-sm font-medium">{t("Channels")}</h3>
              <ScopeChoice
                value={channelScope}
                onChange={setChannelScope}
                listed={{
                  title: t("Only these channels"),
                  hint: t("Starts with none: the bot answers no one until you pick channels."),
                }}
                all={{ title: t("All channels the bot is in"), hint: t("Invite the bot to a channel in Slack to open it there.") }}
              />
            </section>
            <section className="flex flex-col gap-3">
              <h3 className="text-sm font-medium">{t("Users")}</h3>
              <ScopeChoice
                value={userScope}
                onChange={setUserScope}
                listed={{
                  title: t("Only these users"),
                  hint: t("Starts with none: the bot answers no one until you pick users."),
                }}
                all={{ title: t("All users"), hint: t("Anyone who can post in the bot's channels.") }}
              />
            </section>
            <div className="flex justify-end gap-2">
              {back}
              <Button onClick={create} disabled={creating}>
                {t("Create bot")}
              </Button>
            </div>
          </CardContent>
        </Card>
      )}
    </>
  )
}

function AgentStep({
  initial,
  back,
  onNext,
}: {
  initial: AgentFieldValues | null
  back: ReactNode
  onNext: (v: AgentFieldValues) => void
}) {
  const db = useDB()
  const { lang, t } = useI18n()
  const d = db.defaults
  const form = useForm<AgentFieldValues>({
    resolver: schemaResolver(agentFieldsSchema),
    // The prompts start in the UI's language; the bot keeps the choice.
    defaultValues: initial ?? {
      model: d?.model ?? db.settings.defaultModel,
      tools: d?.tools ?? [],
      systemPrompt: d?.prompts[lang] ?? "",
      language: lang,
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
          <AgentFields control={form.control} errors={form.formState.errors} />
          <div className="flex justify-end gap-2">
            {back}
            <Button type="submit">{t("Next")}</Button>
          </div>
        </form>
      </CardContent>
    </Card>
  )
}
