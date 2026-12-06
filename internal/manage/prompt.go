package manage

import (
	_ "embed"
	"slices"
	"strings"

	"github.com/noi/sibot/internal/store"
)

// A bot's system prompt on the API is its own part followed by sibot's fixed
// part, which explains how sibot delivers Slack messages (the tags, what is
// context, what is data) and keeps the defenses against prompt injection in
// place whatever the bot's part says. People edit only the bot's part.
//
// The fixed part changes with sibot. Every version ever shipped stays here,
// so a prompt made with an older one is still recognized, and the bot is
// offered the newest one on its next save rather than changed behind its
// back.
//
// The fixed part comes in each of Languages, and a bot picks one: it is the
// bot's setting, not the language of whoever edits it, so another admin's
// save never changes the language of the rules the model gets. Each version
// ships in every language, with the same rules: tag and attribute names stay
// in English, since they are what sibot sends.

//go:embed prompts/fixed-v1.md
var fixedV1 string

//go:embed prompts/fixed-v1.ja.md
var fixedV1Ja string

//go:embed prompts/default.md
var defaultPrompt string

//go:embed prompts/default.ja.md
var defaultPromptJa string

// Languages are the languages the prompts come in.
var Languages = []string{"en", "ja"}

// DefaultLanguage is the language of bots made before there was a choice.
const DefaultLanguage = "en"

// fixedParts[lang][i] is version i+1 in lang. Append only, to every
// language at once.
var fixedParts = map[string][]string{
	"en": {strings.TrimSpace(fixedV1)},
	"ja": {strings.TrimSpace(fixedV1Ja)},
}

var defaultPrompts = map[string]string{
	"en": strings.TrimSpace(defaultPrompt),
	"ja": strings.TrimSpace(defaultPromptJa),
}

// FixedVersion is the fixed part new versions are made with.
var FixedVersion = len(fixedParts[DefaultLanguage])

func validLanguage(lang string) bool { return slices.Contains(Languages, lang) }

// FixedPart returns the fixed part of the given version and language, or ""
// if there is none.
func FixedPart(version int, lang string) string {
	parts := fixedParts[lang]
	if version < 1 || version > len(parts) {
		return ""
	}
	return parts[version-1]
}

// DefaultPrompt is the bot's part a new bot starts with.
func DefaultPrompt(lang string) string { return defaultPrompts[lang] }

// DefaultTools are the tools a new bot starts with. web_fetch and web_search
// are left out: a new bot's environment allows no hosts, and they would
// return nothing.
var DefaultTools = []string{"bash", "read", "write", "edit", "glob", "grep"}

// KnownTools are the built-in tools a bot can enable.
var KnownTools = []string{"bash", "read", "write", "edit", "glob", "grep", "web_fetch", "web_search"}

const separator = "\n\n"

// composePrompt is the system prompt sent to the API.
func composePrompt(botPart, lang string, _ store.GCPSettings) string {
	fixed := FixedPart(FixedVersion, lang)
	botPart = strings.TrimSpace(botPart)
	if botPart == "" {
		return fixed
	}
	return botPart + separator + fixed
}

// splitPrompt finds which fixed part system ends with, in any language. ok
// is false when it ends with none, as after someone rewrote the prompt in
// the Console; then botPart is the whole prompt.
func splitPrompt(system string) (botPart string, fixedVersion int, lang string, ok bool) {
	system = strings.TrimSpace(system)
	for v := FixedVersion; v >= 1; v-- {
		for _, l := range Languages {
			fixed := FixedPart(v, l)
			if system == fixed {
				return "", v, l, true
			}
			if rest, found := strings.CutSuffix(system, separator+fixed); found {
				return strings.TrimSpace(rest), v, l, true
			}
		}
	}
	return system, 0, "", false
}
