import { schemaResolver } from "@/lib/form"
import { FileTextIcon, TriangleAlertIcon } from "lucide-react"
import { Controller, useForm, useWatch } from "react-hook-form"
import { z } from "zod"

import { EmptyState, Field, Mono } from "@/components/app/common"
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert"
import { Button } from "@/components/ui/button"
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card"
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import { Switch } from "@/components/ui/switch"
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table"
import { Textarea } from "@/components/ui/textarea"
import { ctx, useI18n } from "@/i18n"
import { formatDate, timeAgo } from "@/lib/sibot"
import { actions, perform } from "@/api/store"
import type { Bot, BotMemory } from "@/api/types"

const MAX_INSTRUCTIONS = 4096

const schema = z.object({
  enabled: z.boolean(),
  access: z.enum(["read_write", "read_only"]),
  instructions: z.string().max(MAX_INSTRUCTIONS, `At most ${MAX_INSTRUCTIONS} characters.`),
})

type Values = z.infer<typeof schema>

export function SharedMemoryWarning() {
  const { t } = useI18n()
  return (
    <Alert className="border-amber-500/50 text-amber-800 dark:text-amber-300 [&>svg]:text-amber-600">
      <TriangleAlertIcon />
      <AlertTitle>{t("Memory is shared by everyone who talks to this bot")}</AlertTitle>
      <AlertDescription className="text-amber-800/90 dark:text-amber-300/90">
        {t(
          "The store belongs to the bot, not to a channel or a person. Anything the agent writes in one channel can be read back in every other allowed channel, by every allowed user.",
        )}
      </AlertDescription>
    </Alert>
  )
}

export function MemoryTab({ bot, memory: m }: { bot: Bot; memory: BotMemory }) {
  const current: Values = { enabled: m.enabled, access: m.access, instructions: m.instructions }
  const form = useForm<Values>({ resolver: schemaResolver(schema), defaultValues: current })
  const enabled = useWatch({ control: form.control, name: "enabled" })
  const instructions = useWatch({ control: form.control, name: "instructions" })
  const { lang, t } = useI18n()

  return (
    <div className="flex flex-col gap-6">
      <Card>
        <CardHeader>
          <CardTitle>{t("Memory")}</CardTitle>
          <CardDescription>
            {lang === "ja" ? (
              <>
                メモリストア <Mono>{m.name}</Mono>{" "}
                は常に存在します。オンにすると新しいセッションに接続されます。
              </>
            ) : (
              <>
                Store <Mono>{m.name}</Mono>. It always exists; turn it on to attach it to new sessions.
              </>
            )}
          </CardDescription>
        </CardHeader>
        <CardContent>
          <form
            className="flex flex-col gap-4"
            onSubmit={form.handleSubmit((v) =>
              perform(
                () => actions.updateMemory(bot.id, v),
                v.enabled ? t("Memory on for new sessions") : t("Memory off for new sessions"),
              ),
            )}
          >
            <label className="flex items-center gap-3 text-sm">
              <Controller
                control={form.control}
                name="enabled"
                render={({ field }) => <Switch checked={field.value} onCheckedChange={field.onChange} />}
              />
              {t("Attach the memory store to new sessions")}
            </label>
            {enabled && (
              <>
                <SharedMemoryWarning />
                <Field label={t(ctx("memory access", "Access"))}>
                  <Controller
                    control={form.control}
                    name="access"
                    render={({ field }) => (
                      <Select value={field.value} onValueChange={field.onChange}>
                        <SelectTrigger className="w-48">
                          <SelectValue />
                        </SelectTrigger>
                        <SelectContent>
                          <SelectItem value="read_write">read_write</SelectItem>
                          <SelectItem value="read_only">read_only</SelectItem>
                        </SelectContent>
                      </Select>
                    )}
                  />
                </Field>
                <Field
                  htmlFor="memory-instructions"
                  label={t("Instructions")}
                  error={form.formState.errors.instructions?.message}
                  hint={`${t("Tells the agent what to keep in memory and how to use it.")} ${instructions.length} / ${MAX_INSTRUCTIONS}`}
                >
                  <Textarea id="memory-instructions" rows={4} {...form.register("instructions")} />
                </Field>
              </>
            )}
            <div className="flex justify-end gap-2">
              <Button type="button" variant="ghost" disabled={!form.formState.isDirty} onClick={() => form.reset(current)}>
                {t("Discard")}
              </Button>
              <Button type="submit" disabled={!form.formState.isDirty}>
                {t("Save")}
              </Button>
            </div>
          </form>
        </CardContent>
      </Card>

      <Card className="min-w-0">
        <CardHeader>
          <CardTitle>{t("Memories")}</CardTitle>
          <CardDescription>{t("Written by the agent during sessions. Read-only here; open the store in the Console to read them.")}</CardDescription>
        </CardHeader>
        <CardContent>
          {m.memories.length === 0 ? (
            <EmptyState icon={<FileTextIcon />} title={t("No memories yet")} />
          ) : (
            <div className="overflow-hidden rounded-lg border">
              <Table>
                <TableHeader>
                  <TableRow>
                    <TableHead>{t("Path")}</TableHead>
                    <TableHead>{t("Size")}</TableHead>
                    <TableHead>{t("Updated")}</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {m.memories.map((x) => (
                    <TableRow key={x.path}>
                      <TableCell>
                        <Mono className="text-foreground">{x.path}</Mono>
                      </TableCell>
                      <TableCell className="text-muted-foreground text-xs tabular-nums">
                        {t("{n} bytes", { n: x.size })}
                      </TableCell>
                      <TableCell className="text-xs" title={formatDate(x.updatedAt)}>
                        {timeAgo(x.updatedAt)}
                      </TableCell>
                    </TableRow>
                  ))}
                </TableBody>
              </Table>
            </div>
          )}
        </CardContent>
      </Card>
    </div>
  )
}
