import { schemaResolver } from "@/lib/form"
import { Controller, useForm } from "react-hook-form"
import { z } from "zod"

import { Field, Mono, PageHeader } from "@/components/app/common"
import { GitHubAppsCard } from "@/components/app/github-apps-card"
import { Button } from "@/components/ui/button"
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card"
import { Input } from "@/components/ui/input"
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import { useI18n } from "@/i18n"
import { validateIdleArchive } from "@/lib/sibot"
import { actions, GITHUB, MODELS, perform, useDB } from "@/api/store"
import type { GlobalSettings } from "@/api/types"

const schema = z.object({
  threadIdleArchive: z.string().superRefine((s, ctx) => {
    const err = validateIdleArchive(s)
    if (err) ctx.addIssue({ code: "custom", message: err })
  }),
  defaultModel: z.string(),
})

export function SettingsPage() {
  const db = useDB()
  const { t } = useI18n()
  return (
    <>
      <PageHeader title={t("Settings")} description={t("Global defaults. Each bot can override them on its Settings tab.")} />
      <div className="flex max-w-3xl flex-col gap-6">
        {db.loaded && <DefaultsCard key={JSON.stringify(db.settings)} settings={db.settings} />}
        {GITHUB && <GitHubAppsCard />}
      </div>
    </>
  )
}

function DefaultsCard({ settings }: { settings: GlobalSettings }) {
  const db = useDB()
  const { lang, t } = useI18n()
  const form = useForm<z.infer<typeof schema>>({ resolver: schemaResolver(schema), defaultValues: settings })
  const overriding = db.bots.filter((b) => b.threadIdleArchive !== null)
  return (
        <Card>
          <CardHeader>
            <CardTitle>{t("Defaults")}</CardTitle>
          </CardHeader>
          <CardContent>
            <form
              className="flex flex-col gap-4"
              onSubmit={form.handleSubmit((v) => perform(() => actions.updateSettings(v), t("Defaults saved")))}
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
                        {[...new Set([field.value, ...MODELS])].map((m) => (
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
  )
}
