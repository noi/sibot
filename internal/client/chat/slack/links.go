package slack

import (
	"net/url"
	"regexp"
	"strings"

	"github.com/noi/sibot/internal/client/chat"
)

// Slack sends every URL in a message's text as <url> or <url|label>, with
// &, < and > in it escaped as &amp;, &lt; and &gt;.
var (
	linkInText  = regexp.MustCompile(`<(https?://[^|>\s]+)(?:\|[^>]*)?>`)
	archivePath = regexp.MustCompile(`^/archives/([A-Z0-9]+)(?:/p([0-9]{7,}))?/?$`)
	slackTS     = regexp.MustCompile(`^[0-9]+\.[0-9]+$`)
	textEscapes = strings.NewReplacer("&amp;", "&", "&lt;", "<", "&gt;", ">")
)

// parseLinks returns the links to messages, channels and other things in
// a workspace (https://<workspace>.slack.com/archives/…) found in text.
// host is the bot's own workspace, e.g. "sandbox.slack.com". Other URLs,
// slack.com's own pages among them, are left out.
func parseLinks(text, host string) []chat.Link {
	var out []chat.Link
	for _, m := range linkInText.FindAllStringSubmatch(text, -1) {
		raw := textEscapes.Replace(m[1])
		u, err := url.Parse(raw)
		if err != nil {
			continue
		}
		h := strings.ToLower(u.Hostname())
		if !strings.HasSuffix(h, ".slack.com") || !strings.HasPrefix(u.Path, "/archives/") {
			continue
		}
		out = append(out, toLink(raw, u, h == strings.ToLower(host)))
	}
	return out
}

func toLink(raw string, u *url.URL, ownWorkspace bool) chat.Link {
	l := chat.Link{URL: raw}
	if !ownWorkspace {
		l.Problem = chat.LinkOtherWorkspace
		return l
	}
	m := archivePath.FindStringSubmatch(u.Path)
	if m == nil || m[2] == "" {
		l.Problem = chat.LinkNotMessage
		return l
	}
	// p1700000000000100 is ts 1700000000.000100.
	digits := m[2]
	l.ChannelID, l.TS = m[1], digits[:len(digits)-6]+"."+digits[len(digits)-6:]
	if t := u.Query().Get("thread_ts"); slackTS.MatchString(t) {
		l.ThreadTS = t
	}
	if strings.HasPrefix(l.ChannelID, "D") {
		l.Problem = chat.LinkDM
	}
	return l
}
