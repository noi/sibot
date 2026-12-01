import { useCallback, useMemo, useState, type ReactNode } from "react"

import { Ctx, englishOf, type T } from "./index"
import { ja } from "./ja"
import { currentLang, storeLang, type Lang } from "./lang"

type Vars = Record<string, string | number>

function interpolate(s: string, vars?: Vars) {
  return vars ? s.replace(/\{(\w+)\}/g, (m, k: string) => (k in vars ? String(vars[k]) : m)) : s
}

export function I18nProvider({ children }: { children: ReactNode }) {
  const [lang, setLangState] = useState<Lang>(() => {
    const l = currentLang()
    storeLang(l)
    return l
  })
  const setLang = useCallback((l: Lang) => {
    storeLang(l)
    setLangState(l)
  }, [])
  const t = useCallback<T>((en, vars) => interpolate((lang === "ja" ? ja[en] : undefined) ?? englishOf(en), vars), [lang])
  const value = useMemo(() => ({ lang, setLang, t }), [lang, setLang, t])
  return <Ctx.Provider value={value}>{children}</Ctx.Provider>
}
