package manage

import (
	_ "embed"
	"strings"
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

//go:embed prompts/fixed-v1.md
var fixedV1 string

//go:embed prompts/default.md
var defaultPrompt string

// fixedParts[i] is version i+1. Append only.
var fixedParts = []string{strings.TrimSpace(fixedV1)}

// FixedVersion is the fixed part new versions are made with.
var FixedVersion = len(fixedParts)

// FixedPart returns the fixed part of the given version, or "" if there is
// none.
func FixedPart(version int) string {
	if version < 1 || version > len(fixedParts) {
		return ""
	}
	return fixedParts[version-1]
}

// DefaultPrompt is the bot's part a new bot starts with.
func DefaultPrompt() string { return strings.TrimSpace(defaultPrompt) }

// DefaultTools are the tools a new bot starts with. web_fetch and web_search
// are left out: a new bot's environment allows no hosts, and they would
// return nothing.
var DefaultTools = []string{"bash", "read", "write", "edit", "glob", "grep"}

// KnownTools are the built-in tools a bot can enable.
var KnownTools = []string{"bash", "read", "write", "edit", "glob", "grep", "web_fetch", "web_search"}

const separator = "\n\n"

// composePrompt is the system prompt sent to the API.
func composePrompt(botPart string) string {
	botPart = strings.TrimSpace(botPart)
	if botPart == "" {
		return FixedPart(FixedVersion)
	}
	return botPart + separator + FixedPart(FixedVersion)
}

// splitPrompt finds which fixed part system ends with. ok is false when it
// ends with none, as after someone rewrote the prompt in the Console; then
// botPart is the whole prompt.
func splitPrompt(system string) (botPart string, fixedVersion int, ok bool) {
	system = strings.TrimSpace(system)
	for v := len(fixedParts); v >= 1; v-- {
		fixed := fixedParts[v-1]
		if system == fixed {
			return "", v, true
		}
		if rest, found := strings.CutSuffix(system, separator+fixed); found {
			return strings.TrimSpace(rest), v, true
		}
	}
	return system, 0, false
}
