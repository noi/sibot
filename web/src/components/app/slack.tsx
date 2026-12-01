import { schemaResolver } from "@/lib/form"
import { CircleCheckIcon, CircleXIcon, ExternalLinkIcon, KeyRoundIcon } from "lucide-react"
import { useForm } from "react-hook-form"
import { z } from "zod"

import { CopyButton, DefinitionList, Field, Mono } from "@/components/app/common"
import { Badge } from "@/components/ui/badge"
import { Button } from "@/components/ui/button"
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card"
import { Input } from "@/components/ui/input"
import { useI18n } from "@/i18n"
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
  const json = JSON.stringify(slackManifest(name, description), null, 2)
  const { lang, t } = useI18n()
  return (
    <div className="flex flex-col gap-3">
      <div>
        <Button asChild>
          <a href={slackCreateAppURL(name, description)} target="_blank" rel="noreferrer">
            {t("Create the Slack app")} <ExternalLinkIcon />
          </a>
        </Button>
      </div>
      <ol className="text-muted-foreground list-decimal space-y-1 pl-5 text-xs">
        {lang === "ja" ? (
          <>
            <li>ボタンを押し、ワークスペースを選んで Create を押します。</li>
            <li>
              Basic Information → App-Level Tokens で <Mono>connections:write</Mono> を持つトークン（xapp-）を作成します。
            </li>
            <li>Install App でワークスペースにインストールし、Bot User OAuth Token（xoxb-）をコピーします。</li>
            <li>{tokensPlace === "here" ? "2 つのトークンをここに貼り付けます。" : "2 つのトークンを「トークン」に貼り付けて保存します。"}</li>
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
})

type TokenValues = z.infer<typeof tokenSchema>

export function TokenForm({
  credentials,
  onSave,
  submitLabel,
  requireBoth = false,
}: {
  credentials: SlackCredentials | null
  onSave: (v: TokenValues) => void
  submitLabel?: string
  requireBoth?: boolean
}) {
  const schema = requireBoth
    ? tokenSchema.refine((v) => v.botToken && v.appToken, { path: ["appToken"], message: "Both tokens are required." })
    : tokenSchema.refine((v) => v.botToken || v.appToken, { path: ["appToken"], message: "Enter at least one token." })
  const { t } = useI18n()
  const form = useForm<TokenValues>({ resolver: schemaResolver(schema), defaultValues: { botToken: "", appToken: "" } })
  const e = form.formState.errors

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
        hint={t("Bot User OAuth Token (xoxb-…). Leave empty to keep the current one.")}
        error={e.botToken?.message}
      >
        <Input
          id="botToken"
          type="password"
          autoComplete="off"
          placeholder={credentials?.botTokenSet ? t("•••••••• (stored, never shown again)") : "xoxb-…"}
          {...form.register("botToken")}
        />
      </Field>
      <Field
        htmlFor="appToken"
        label={<span className="flex items-center gap-2">{t("App-level token")} {credentials && status(credentials.appTokenSet)}</span>}
        hint={t("Socket Mode token with connections:write (xapp-…). Leave empty to keep the current one.")}
        error={e.appToken?.message}
      >
        <Input
          id="appToken"
          type="password"
          autoComplete="off"
          placeholder={credentials?.appTokenSet ? t("•••••••• (stored, never shown again)") : "xapp-…"}
          {...form.register("appToken")}
        />
      </Field>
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
