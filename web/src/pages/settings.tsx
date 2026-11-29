import { mockResolver } from "@/lib/form"
import { DownloadIcon, UploadIcon } from "lucide-react"
import { Controller, useForm } from "react-hook-form"
import { toast } from "sonner"
import { z } from "zod"

import { Field, Mono, PageHeader } from "@/components/app/common"
import { GitHubAppsCard } from "@/components/app/github-apps-card"
import { Button } from "@/components/ui/button"
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card"
import { Input } from "@/components/ui/input"
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import { useI18n } from "@/i18n"
import { validateIdleArchive } from "@/lib/sibot"
import { MODELS } from "@/mock/data"
import { actions, useDB } from "@/mock/store"

const schema = z.object({
  threadIdleArchive: z.string().superRefine((s, ctx) => {
    const err = validateIdleArchive(s)
    if (err) ctx.addIssue({ code: "custom", message: err })
  }),
  defaultModel: z.string(),
})

export function SettingsPage() {
  const db = useDB()
  const { lang, t } = useI18n()
  const form = useForm<z.infer<typeof schema>>({
    resolver: mockResolver(schema),
    defaultValues: { threadIdleArchive: db.settings.threadIdleArchive, defaultModel: db.settings.defaultModel },
  })
  const overriding = db.bots.filter((b) => b.threadIdleArchive !== null)

  return (
    <>
      <PageHeader title={t("Settings")} description={t("Global defaults. Each bot can override them on its Settings tab.")} />
      <div className="flex max-w-3xl flex-col gap-6">
        <Card>
          <CardHeader>
            <CardTitle>{t("Defaults")}</CardTitle>
          </CardHeader>
          <CardContent>
            <form
              className="flex flex-col gap-4"
              onSubmit={form.handleSubmit((v) => {
                actions.updateSettings(v)
                form.reset(v)
                toast.success(t("Defaults saved"))
              })}
            >
              <Field
                htmlFor="idle"
                label="thread_idle_archive"
                error={form.formState.errors.threadIdleArchive?.message}
                hint={
                  overriding.length
                    ? t("Overridden by {bots}. Minimum 1m.", {
                        bots: overriding.map((b) => `${b.name} (${b.threadIdleArchive})`).join(", "),
                      })
                    : t("Minimum 1m.")
                }
              >
                <Input id="idle" className="w-40 font-mono" {...form.register("threadIdleArchive")} />
              </Field>
              <Field label={t("Default model for new bots")}>
                <Controller
                  control={form.control}
                  name="defaultModel"
                  render={({ field }) => (
                    <Select value={field.value} onValueChange={field.onChange}>
                      <SelectTrigger className="w-64 font-mono">
                        <SelectValue />
                      </SelectTrigger>
                      <SelectContent>
                        {MODELS.map((m) => (
                          <SelectItem key={m} value={m} className="font-mono">
                            {m}
                          </SelectItem>
                        ))}
                      </SelectContent>
                    </Select>
                  )}
                />
              </Field>
              <p className="text-muted-foreground text-xs">
                {lang === "ja" ? (
                  <>
                    新しい環境は常に <Mono>networking: limited</Mono>{" "}
                    でホストなしから始まり、新しいボットはチャンネルなしから始まります。
                  </>
                ) : (
                  <>
                    New environments always start with <Mono>networking: limited</Mono> and no hosts; new bots start
                    with no channels.
                  </>
                )}
              </p>
              <div>
                <Button type="submit" disabled={!form.formState.isDirty}>
                  {t("Save defaults")}
                </Button>
              </div>
            </form>
          </CardContent>
        </Card>
        <GitHubAppsCard />
        <Card>
          <CardHeader>
            <CardTitle>{t("Templates")}</CardTitle>
            <CardDescription>
              {lang === "ja" ? (
                <>
                  新しいボットはテンプレート（<Mono>agents/*.md</Mono>{" "}
                  ファイル。モデル、ツール、システムプロンプトを含む）から作成します。ファイルをインポートしてテンプレートを追加したり、各ボットのエージェントと環境を{" "}
                  <Mono>agents/*.md</Mono> と <Mono>environments/*.yaml</Mono>{" "}
                  としてエクスポートしてバックアップやレビューに使えます。
                </>
              ) : (
                <>
                  New bots start from a template: an <Mono>agents/*.md</Mono> file (model, tools and system prompt).
                  Import files to add templates, or export each bot's agent and environment as{" "}
                  <Mono>agents/*.md</Mono> and <Mono>environments/*.yaml</Mono> for backup or review.
                </>
              )}
            </CardDescription>
          </CardHeader>
          <CardContent className="flex flex-col gap-4">
            <ul className="flex flex-col gap-1 text-sm">
              {db.templates.map((tpl) => (
                <li key={tpl.name} className="flex flex-wrap items-center gap-2">
                  <span className="font-medium">{tpl.name}</span>
                  <Mono>{tpl.model}</Mono>
                  <span className="text-muted-foreground text-xs">{tpl.description}</span>
                </li>
              ))}
            </ul>
            <div className="flex flex-wrap gap-2">
            <Button variant="outline" onClick={() => toast.info(t("Import is not wired up in the mock"))}>
              <UploadIcon /> {t("Import agents/*.md…")}
            </Button>
            <Button variant="outline" onClick={() => toast.info(t("Export is not wired up in the mock"))}>
              <DownloadIcon /> {t("Export all bots (.zip)")}
            </Button>
            </div>
          </CardContent>
        </Card>
      </div>
    </>
  )
}
