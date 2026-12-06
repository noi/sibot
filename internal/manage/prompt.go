package manage

import (
	"embed"
	"regexp"
	"slices"
	"strings"

	"github.com/noi/sibot/internal/gcpaccess"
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
// From version 2 the fixed part also has conditional sections: a Google
// Cloud section and one per enabled GCP service, after the core, in catalog
// order. They are templates: {{field}} is the field's values from the
// bot's settings, joined with ", ". A version whose sections are all off
// reads the same as its core, so version 2 without GCP is version 1.
//
// The fixed part comes in each of Languages, and a bot picks one: it is the
// bot's setting, not the language of whoever edits it, so another admin's
// save never changes the language of the rules the model gets. Each version
// ships in every language, with the same rules: tag and attribute names stay
// in English, since they are what sibot sends.

//go:embed prompts
var promptFiles embed.FS

func prompt(name string) string {
	b, err := promptFiles.ReadFile("prompts/" + name)
	if err != nil {
		panic(err)
	}
	return strings.TrimSpace(string(b))
}

// Languages are the languages the prompts come in.
var Languages = []string{"en", "ja"}

// DefaultLanguage is the language of bots made before there was a choice.
const DefaultLanguage = "en"

type fixedPart struct {
	core string
	// gcp precedes the services' sections when any is on; services are
	// by catalog key. Both empty before version 2.
	gcp      string
	services map[string]string
}

// suffix is the file name suffix of lang's prompts.
func suffix(lang string) string {
	if lang == "en" {
		return ".md"
	}
	return "." + lang + ".md"
}

// fixedParts[lang][i] is version i+1 in lang. Append only, to every
// language at once.
var fixedParts = func() map[string][]fixedPart {
	out := map[string][]fixedPart{}
	for _, l := range Languages {
		s := suffix(l)
		out[l] = []fixedPart{
			{core: prompt("fixed-v1" + s)},
			{core: prompt("fixed-v1" + s), gcp: prompt("fixed-v2-gcp" + s), services: map[string]string{
				"logging":  prompt("fixed-v2-logging" + s),
				"bigquery": prompt("fixed-v2-bigquery" + s),
			}},
		}
	}
	return out
}()

var defaultPrompts = func() map[string]string {
	out := map[string]string{}
	for _, l := range Languages {
		out[l] = prompt("default" + suffix(l))
	}
	return out
}()

// FixedVersion is the fixed part new versions are made with.
var FixedVersion = len(fixedParts[DefaultLanguage])

func validLanguage(lang string) bool { return slices.Contains(Languages, lang) }

func part(version int, lang string) (fixedPart, bool) {
	parts := fixedParts[lang]
	if version < 1 || version > len(parts) {
		return fixedPart{}, false
	}
	return parts[version-1], true
}

// FixedPart returns the fixed part of the given version and language with
// no GCP service on, or "" if there is none.
func FixedPart(version int, lang string) string {
	p, _ := part(version, lang)
	return p.core
}

// fixedText is the fixed part of the given version and language for a bot
// with the GCP settings set.
func fixedText(version int, lang string, set store.GCPSettings) string {
	p, ok := part(version, lang)
	if !ok {
		return ""
	}
	parts := []string{p.core}
	if on := gcpaccess.Enabled(set); len(on) > 0 && p.gcp != "" {
		parts = append(parts, p.gcp)
		for _, s := range on {
			parts = append(parts, render(p.services[s.Key], set.Services[s.Key].Settings))
		}
	}
	return strings.Join(parts, separator)
}

var placeholder = regexp.MustCompile(`\{\{([a-z_]+)\}\}`)

func render(tmpl string, settings map[string][]string) string {
	return placeholder.ReplaceAllStringFunc(tmpl, func(m string) string {
		return strings.Join(settings[m[2:len(m)-2]], ", ")
	})
}

// sectionRE matches tmpl rendered with any valid settings.
func sectionRE(tmpl string) string {
	var b strings.Builder
	last := 0
	for _, loc := range placeholder.FindAllStringIndex(tmpl, -1) {
		b.WriteString(regexp.QuoteMeta(tmpl[last:loc[0]]))
		b.WriteString(`[a-z0-9-]+(?:, [a-z0-9-]+)*`)
		last = loc[1]
	}
	b.WriteString(regexp.QuoteMeta(tmpl[last:]))
	return b.String()
}

// tailRE matches what may follow a version's core: nothing, or its GCP
// section and the sections of one or more services in catalog order.
func (p fixedPart) tailRE() *regexp.Regexp {
	if p.gcp == "" {
		return regexp.MustCompile(`^$`)
	}
	var svcs strings.Builder
	for _, s := range gcpaccess.Catalog {
		svcs.WriteString(`(?:` + regexp.QuoteMeta(separator) + sectionRE(p.services[s.Key]) + `)?`)
	}
	return regexp.MustCompile(`^(?:` + regexp.QuoteMeta(separator) + regexp.QuoteMeta(p.gcp) + svcs.String() + `)?$`)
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
func composePrompt(botPart, lang string, set store.GCPSettings) string {
	fixed := fixedText(FixedVersion, lang, set)
	botPart = strings.TrimSpace(botPart)
	if botPart == "" {
		return fixed
	}
	return botPart + separator + fixed
}

// splitPrompt finds which fixed part system ends with, in any language and
// with any GCP sections. ok is false when it ends with none, as after
// someone rewrote the prompt in the Console; then botPart is the whole
// prompt.
func splitPrompt(system string) (botPart string, fixedVersion int, lang string, ok bool) {
	system = strings.TrimSpace(system)
	for v := FixedVersion; v >= 1; v-- {
		for _, l := range Languages {
			p, _ := part(v, l)
			tail := p.tailRE()
			for i := strings.LastIndex(system, p.core); i >= 0; i = strings.LastIndex(system[:i], p.core) {
				if !tail.MatchString(system[i+len(p.core):]) {
					continue
				}
				if i == 0 {
					return "", v, l, true
				}
				if rest, found := strings.CutSuffix(system[:i], separator); found {
					return strings.TrimSpace(rest), v, l, true
				}
			}
		}
	}
	return system, 0, "", false
}
