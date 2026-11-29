import { Controller, type Control, type FieldErrors, type UseFormRegister } from "react-hook-form"

import { Field } from "@/components/app/common"
import { Checkbox } from "@/components/ui/checkbox"
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import { Textarea } from "@/components/ui/textarea"
import type { AgentFieldValues } from "@/components/bot/agent"
import { useI18n } from "@/i18n"
import { MODELS, TOOLS } from "@/mock/data"

export function AgentFields<T extends AgentFieldValues>({
  control,
  register,
  errors,
}: {
  control: Control<T>
  register: UseFormRegister<T>
  errors: FieldErrors<T>
}) {
  // react-hook-form can't narrow generic paths; these fields always exist on T.
  const c = control as unknown as Control<AgentFieldValues>
  const r = register as unknown as UseFormRegister<AgentFieldValues>
  const e = errors as FieldErrors<AgentFieldValues>
  const { t } = useI18n()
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
              {TOOLS.map((tool) => (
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
      <Field htmlFor="system-prompt" label={t("System prompt")} error={e.systemPrompt?.message}>
        <Textarea id="system-prompt" rows={16} className="font-mono text-xs" {...r("systemPrompt")} />
      </Field>
    </div>
  )
}
