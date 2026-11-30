import { Controller, useController, useWatch, type Control, type FieldErrors } from "react-hook-form"

import { Field } from "@/components/app/common"
import { Checkbox } from "@/components/ui/checkbox"
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import { Textarea } from "@/components/ui/textarea"
import type { AgentFieldValues } from "@/components/bot/agent"
import { useI18n } from "@/i18n"
import { LANGUAGE_NAMES } from "@/lib/sibot"
import { MODELS, useDB } from "@/api/store"
import type { PromptLanguage } from "@/api/types"

// sibot's fixed part of every system prompt, read-only: it explains how Slack
// messages arrive and keeps the rules against prompt injection. It is shown
// in the language the bot's prompts are in.
export function FixedPrompt({ language }: { language: PromptLanguage }) {
  const db = useDB()
  const { t } = useI18n()
  if (!db.defaults) return null
  return (
    <details className="rounded-lg border">
      <summary className="cursor-pointer px-3 py-2 text-sm">
        {t("sibot's fixed part (v{version}, {language}, read-only)", {
          version: db.defaults.fixedVersion,
          language: LANGUAGE_NAMES[language],
        })}
      </summary>
      <pre
        lang={language}
        className="bg-muted max-h-96 overflow-auto rounded-b-lg p-4 font-mono text-xs whitespace-pre-wrap"
      >
        {db.defaults.fixedPrompts[language]}
      </pre>
    </details>
  )
}

export function AgentFields<T extends AgentFieldValues>({
  control,
  errors,
}: {
  control: Control<T>
  errors: FieldErrors<T>
}) {
  // react-hook-form can't narrow generic paths; these fields always exist on T.
  const c = control as unknown as Control<AgentFieldValues>
  const e = errors as FieldErrors<AgentFieldValues>
  const { t } = useI18n()
  const db = useDB()
  const tools = db.defaults?.knownTools ?? []
  const prompt = useController({ control: c, name: "systemPrompt" }).field
  const language = useWatch({ control: c, name: "language" })
  return (
    <div className="flex flex-col gap-4">
      <Field label={t("Model")}>
        <Controller
          control={c}
          name="model"
          render={({ field }) => (
            <Select value={field.value} onValueChange={field.onChange}>
              <SelectTrigger className="w-64 font-mono">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                {[...new Set([field.value, db.settings.defaultModel, ...MODELS].filter(Boolean))].map((m) => (
                  <SelectItem key={m} value={m} className="font-mono">
                    {m}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          )}
        />
      </Field>
      <Field
        label={t("Tools")}
        hint={t(
          "agent_toolset_20260401. Unchecked tools are disabled. sibot has no approval UI, so checked tools run without asking. web_fetch / web_search need allowed hosts on the Environment tab.",
        )}
      >
        <Controller
          control={c}
          name="tools"
          render={({ field }) => (
            <div className="grid grid-cols-2 gap-2 sm:grid-cols-4">
              {tools.map((tool) => (
                <label key={tool} className="flex items-center gap-2 font-mono text-sm">
                  <Checkbox
                    checked={field.value.includes(tool)}
                    onCheckedChange={(on) =>
                      field.onChange(on ? [...field.value, tool] : field.value.filter((x) => x !== tool))
                    }
                  />
                  {tool}
                </label>
              ))}
            </div>
          )}
        />
      </Field>
      <Field
        label={t("Prompt language")}
        hint={t(
          "The language of sibot's fixed part, and of the prompt a new bot starts with. It belongs to the bot: it doesn't follow the language of whoever edits it.",
        )}
      >
        <Controller
          control={c}
          name="language"
          render={({ field }) => (
            <Select
              value={field.value}
              onValueChange={(v) => {
                const to = v as PromptLanguage
                // An untouched starting prompt follows the language; an
                // edited one is the user's and stays.
                if (db.defaults && prompt.value.trim() === db.defaults.prompts[field.value].trim()) {
                  prompt.onChange(db.defaults.prompts[to])
                }
                field.onChange(to)
              }}
            >
              <SelectTrigger className="w-40">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                {(db.defaults?.languages ?? ["en", "ja"]).map((l) => (
                  <SelectItem key={l} value={l}>
                    {LANGUAGE_NAMES[l]}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          )}
        />
      </Field>
      <Field
        htmlFor="system-prompt"
        label={t("System prompt")}
        hint={t("This bot's part. sibot adds its fixed part after it; see below.")}
        error={e.systemPrompt?.message}
      >
        <Textarea id="system-prompt" rows={16} className="font-mono text-xs" {...prompt} />
      </Field>
      <FixedPrompt language={language} />
    </div>
  )
}
