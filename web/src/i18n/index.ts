import { createContext, useContext } from "react"

import type { Lang } from "./lang"

export type { Lang }

type Vars = Record<string, string | number>

export type T = (en: string, vars?: Vars) => string

export interface I18n {
  lang: Lang
  setLang: (l: Lang) => void
  t: T
}

export const Ctx = createContext<I18n | null>(null)

// Strings are keyed by their English text: t("Saved as v{version}", { version }).
export function useI18n(): I18n {
  const v = useContext(Ctx)
  if (!v) throw new Error("useI18n outside I18nProvider")
  return v
}
