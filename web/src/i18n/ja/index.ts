import { bot } from "./bot"
import { layout } from "./layout"
import { pages } from "./pages"
import { shared } from "./shared"

// Japanese UI strings keyed by the English source text. A string missing here
// falls back to English, so untranslated text stays readable.
export const ja: Record<string, string> = { ...layout, ...shared, ...bot, ...pages }
