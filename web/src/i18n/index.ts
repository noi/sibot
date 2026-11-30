import { createContext, useContext } from "react"

import type { Lang } from "./lang"

export type { Lang }

type Vars = Record<string, string | number>

export type T = (en: string, vars?: Vars) => string

// Strings are keyed by their English text, so one English string gets one
// translation. Where the same English needs different translations in
// different places, key it with ctx(place, en); t() shows only the English
// part when no translation applies. U+0004 never occurs in UI text.
const CTX_SEP = "\u0004"

export function ctx(place: string, en: string): string {
  return `${place}${CTX_SEP}${en}`
}

export function englishOf(key: string): string {
  const i = key.indexOf(CTX_SEP)
  return i < 0 ? key : key.slice(i + CTX_SEP.length)
}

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
