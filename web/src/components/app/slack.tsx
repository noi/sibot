import { schemaResolver } from "@/lib/form"
import { CircleCheckIcon, CircleXIcon, ExternalLinkIcon, KeyRoundIcon, TriangleAlertIcon } from "lucide-react"
import { useForm } from "react-hook-form"
import { z } from "zod"

import { CopyButton, DefinitionList, Field, Mono } from "@/components/app/common"
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert"
import { Badge } from "@/components/ui/badge"
import { Button } from "@/components/ui/button"
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card"
import { Input } from "@/components/ui/input"
import { useI18n } from "@/i18n"
import { useSlackSetup } from "@/hooks/use-slack-setup"
import { formatDate, slackCreateAppURL, slackManifest } from "@/lib/sibot"
import type { SlackCredentials } from "@/api/types"

// tokensPlace says where step 4 sends the tokens: the form next to it when
// creating a bot, the Tokens card when recreating an existing bot's app.
export function ManifestBox({
  name,
  description,
  tokensPlace = "here",
}: {
  name: string
  description: string
  tokensPlace?: "here" | "tokens card"
}) {
  const setup = useSlackSetup()
  const http = setup.transport === "http"
  const json = JSON.stringify(slackManifest(name, description, setup), null, 2)
  const { lang, t } = useI18n()
  return (
    <div className="flex flex-col gap-3">
      {http && !setup.eventsUrl && (
        <Alert variant="destructive">
          <TriangleAlertIcon />
          <AlertTitle>{t("The manifest has no request URL")}</AlertTitle>
          <AlertDescription>
            {lang === "ja" ? (
              <>
                sibot は Slack のイベントを HTTP で受け取りますが、<Mono>SIBOT_PUBLIC_URL</Mono>{" "}
                が設定されていないため、送り先の URL がわかりません。ボットサービスの URL を設定して sibot
                を再起動するか、作成後に Event Subscriptions で Request URL を設定してください。
              </>
            ) : (
              <>
                sibot takes Slack&apos;s events over HTTP, but <Mono>SIBOT_PUBLIC_URL</Mono> isn&apos;t set, so it
                doesn&apos;t know where Slack should send them. Set it to the bot service&apos;s URL and restart sibot, or
                set the Request URL under Event Subscriptions after creating the app.
              </>
            )}
          </AlertDescription>
        </Alert>
      )}
      <div>
        <Button asChild>
          <a href={slackCreateAppURL(name, description, setup)} target="_blank" rel="noreferrer">
            {t("Create the Slack app")} <ExternalLinkIcon />
          </a>
        </Button>
      </div>
      <ol className="text-muted-foreground list-decimal space-y-1 pl-5 text-xs">
        {lang === "ja" ? (
          http ? (
            <>
              <li>
                ボタンを押し、ワークスペースを選んで Create を押します。Slack が Request URL（<Mono>{setup.eventsUrl || "…/slack/events"}</Mono>）を確認します。
              </li>
              <li>Basic Information → App Credentials で Signing Secret を表示してコピーします。</li>
              <li>Install App でワークスペースにインストールし、Bot User OAuth Token（xoxb-）をコピーします。</li>
              <li>
                {tokensPlace === "here"
                  ? "Bot トークンと Signing Secret をここに貼り付けます。"
                  : "Bot トークンと Signing Secret を「トークン」に貼り付けて保存します。"}
              </li>
            </>
          ) : (
            <>
              <li>ボタンを押し、ワークスペースを選んで Create を押します。</li>
              <li>
                Basic Information → App-Level Tokens で <Mono>connections:write</Mono> を持つトークン（xapp-）を作成します。
              </li>
              <li>Install App でワークスペースにインストールし、Bot User OAuth Token（xoxb-）をコピーします。</li>
              <li>{tokensPlace === "here" ? "2 つのトークンをここに貼り付けます。" : "2 つのトークンを「トークン」に貼り付けて保存します。"}</li>
            </>
          )
        ) : http ? (
          <>
            <li>
              Press the button, pick the workspace, and click Create. Slack checks the request URL (
              <Mono>{setup.eventsUrl || "…/slack/events"}</Mono>).
            </li>
            <li>Under Basic Information → App Credentials, show and copy the Signing Secret.</li>
            <li>Under Install App, install the app to the workspace and copy the Bot User OAuth Token (xoxb-).</li>
            <li>
              {tokensPlace === "here"
                ? "Paste the bot token and the signing secret here."
                : "Paste the bot token and the signing secret under Tokens and save."}
            </li>
          </>
        ) : (
          <>
            <li>Press the button, pick the workspace, and click Create.</li>
            <li>
              Under Basic Information → App-Level Tokens, create a token with <Mono>connections:write</Mono> (xapp-).
            </li>
            <li>Under Install App, install the app to the workspace and copy the Bot User OAuth Token (xoxb-).</li>
            <li>{tokensPlace === "here" ? "Paste both tokens here." : "Paste both tokens under Tokens and save."}</li>
          </>
        )}
      </ol>
      <details className="text-xs">
        <summary className="text-muted-foreground hover:text-foreground cursor-pointer select-none">
          {t("Show the manifest")}
        </summary>
        <p className="text-muted-foreground mt-2">
          {t("To paste it yourself: api.slack.com/apps → Create New App → From a manifest.")}
        </p>
        <div className="relative mt-2">
          <pre className="bg-muted max-h-80 overflow-auto rounded-lg p-4 font-mono text-xs leading-relaxed">{json}</pre>
          <div className="absolute top-2 right-2">
            <CopyButton value={json} label={t("Copy manifest")} />
          </div>
        </div>
      </details>
    </div>
  )
}

const tokenSchema = z.object({
  botToken: z
    .string()
    .refine((s) => s === "" || s.startsWith("xoxb-"), "Bot tokens start with xoxb- (not xapp-)."),
  appToken: z
    .string()
    .refine((s) => s === "" || s.startsWith("xapp-"), "App-level tokens start with xapp- (not xoxb-)."),
  signingSecret: z
    .string()
    .trim()
    .refine((s) => s === "" || /^[0-9A-Za-z]{16,128}$/.test(s), "A signing secret is letters and digits (not a token)."),
})

type TokenValues = z.infer<typeof tokenSchema>

// TokenForm asks for the bot token and, as the server takes Slack's events,
// the app-level token (Socket Mode) or the signing secret (HTTP). Without
// credentials (a new bot) both are required; otherwise the bot token is, and
// the other only while none is saved: an empty one keeps the saved one.
export function TokenForm({
  credentials,
  onSave,
  submitLabel,
}: {
  credentials: SlackCredentials | null
  onSave: (v: TokenValues) => void
  submitLabel?: string
}) {
  const http = useSlackSetup().transport === "http"
  const second = http ? "signingSecret" : "appToken"
  const secondSet = http ? credentials?.signingSecretSet : credentials?.appTokenSet
  const schema = tokenSchema
    .refine((v) => v.botToken, { path: ["botToken"], message: "The bot token is required." })
    .refine((v) => secondSet || v[second], {
      path: [second],
      message: http ? "The signing secret is required." : "The app-level token is required.",
    })
  const { t } = useI18n()
  const form = useForm<TokenValues>({
    resolver: schemaResolver(schema),
    defaultValues: { botToken: "", appToken: "", signingSecret: "" },
  })
  const e = form.formState.errors
  const keep = credentials ? " " + t("Leave empty to keep the current one.") : ""

  const status = (set: boolean | undefined) =>
    set ? (
      <Badge variant="secondary" className="font-normal">
        <KeyRoundIcon /> {t("Set")}{credentials?.updatedAt ? ` · ${formatDate(credentials.updatedAt)}` : ""}
      </Badge>
    ) : (
      <Badge variant="outline" className="text-destructive font-normal">
        {t("Not set")}
      </Badge>
    )

  return (
    <form
      className="flex flex-col gap-4"
      onSubmit={form.handleSubmit((v) => {
        onSave(v)
        form.reset()
      })}
    >
      <Field
        htmlFor="botToken"
        label={<span className="flex items-center gap-2">{t("Bot token")} {credentials && status(credentials.botTokenSet)}</span>}
        hint={t("Bot User OAuth Token (xoxb-…).")}
        error={e.botToken?.message && t(e.botToken.message)}
      >
        <Input
          id="botToken"
          type="password"
          autoComplete="off"
          placeholder={credentials?.botTokenSet ? t("•••••••• (stored, never shown again)") : "xoxb-…"}
          {...form.register("botToken")}
        />
      </Field>
      {http ? (
        <Field
          htmlFor="signingSecret"
          label={<span className="flex items-center gap-2">{t("Signing secret")} {credentials && status(credentials.signingSecretSet)}</span>}
          hint={t("Basic Information → App Credentials → Signing Secret. It verifies Slack's requests.") + keep}
          error={e.signingSecret?.message && t(e.signingSecret.message)}
        >
          <Input
            id="signingSecret"
            type="password"
            autoComplete="off"
            placeholder={credentials?.signingSecretSet ? t("•••••••• (stored, never shown again)") : ""}
            {...form.register("signingSecret")}
          />
        </Field>
      ) : (
        <Field
          htmlFor="appToken"
          label={<span className="flex items-center gap-2">{t("App-level token")} {credentials && status(credentials.appTokenSet)}</span>}
          hint={t("Socket Mode token with connections:write (xapp-…).") + keep}
          error={e.appToken?.message && t(e.appToken.message)}
        >
          <Input
            id="appToken"
            type="password"
            autoComplete="off"
            placeholder={credentials?.appTokenSet ? t("•••••••• (stored, never shown again)") : "xapp-…"}
            {...form.register("appToken")}
          />
        </Field>
      )}
      <p className="text-muted-foreground text-xs">
        {t("Tokens are encrypted in sibot's database and can only be replaced, not read back.")}
      </p>
      <div>
        <Button type="submit">{submitLabel ?? t("Save tokens")}</Button>
      </div>
    </form>
  )
}

export function AuthTestCard({ credentials, onRetest }: { credentials: SlackCredentials; onRetest: () => void }) {
  const r = credentials.authTest
  const { t } = useI18n()
  return (
    <Card>
      <CardHeader>
        <CardTitle className="flex items-center gap-2">
          auth.test
          {r &&
            (r.ok ? (
              <Badge variant="secondary" className="bg-emerald-500/15 text-emerald-700 dark:text-emerald-400">
                <CircleCheckIcon /> ok
              </Badge>
            ) : (
              <Badge variant="secondary" className="bg-destructive/15 text-destructive">
                <CircleXIcon /> {r.error}
              </Badge>
            ))}
        </CardTitle>
        <CardDescription>{t("What Slack reports for the stored bot token.")}</CardDescription>
      </CardHeader>
      <CardContent className="flex flex-col gap-4">
        {r ? (
          <DefinitionList
            items={[
              [t("Workspace"), <>{r.team.name} <Mono>{r.team.teamId}</Mono></>],
              ["URL", <Mono key="v">https://{r.team.domain}.slack.com</Mono>],
              [t("Bot user"), <>@{r.botUserName} <Mono>{r.botUserId}</Mono></>],
            ]}
          />
        ) : (
          <p className="text-muted-foreground text-sm">{t("No token stored yet.")}</p>
        )}
        <div>
          <Button variant="outline" size="sm" onClick={onRetest}>
            {t("Run auth.test again")}
          </Button>
        </div>
      </CardContent>
    </Card>
  )
}
