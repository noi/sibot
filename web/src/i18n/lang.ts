export type Lang = "en" | "ja"

const STORAGE_KEY = "sibot.lang"

// Module-level copy of the active language for helpers outside React
// (date formatting). The provider keeps it in sync and re-renders the tree.
let current: Lang = initialLang()

function initialLang(): Lang {
  try {
    const saved = localStorage.getItem(STORAGE_KEY)
    if (saved === "en" || saved === "ja") return saved
  } catch {
    // Storage can be unavailable (private mode); fall back to the browser.
  }
  return navigator.language.toLowerCase().startsWith("ja") ? "ja" : "en"
}

export function currentLang(): Lang {
  return current
}

export function storeLang(lang: Lang) {
  current = lang
  document.documentElement.lang = lang
  try {
    localStorage.setItem(STORAGE_KEY, lang)
  } catch {
    // Not persisted; the choice still applies until reload.
  }
}
