package slack

import (
	"strings"
	"testing"

	"github.com/slack-go/slack"
)

func TestToMrkdwn(t *testing.T) {
	tests := []struct{ name, in, want string }{
		{"bold", "a **b** c __d__", "a *b* c *d*"},
		{"italic", "a *b* c _d_", "a _b_ c _d_"},
		{"bold italic", "***both***", "*_both_*"},
		{"bold with italic inside", "**a *b* c**", "*a _b_ c*"},
		{"strikethrough", "~~gone~~", "~gone~"},
		{"snake_case is not emphasis", "call get_user_name or __init__", "call get_user_name or *init*"},
		{"spaced asterisks are not emphasis", "2 * 3 * 4", "2 * 3 * 4"},
		{"unclosed", "**open and *half", "**open and *half"},
		{"inline code is left alone", "use `**x** <y>` here", "use `**x** &lt;y&gt;` here"},
		{"double backtick code", "``a ` b``", "`a ` b`"},
		{"link", "see [the docs](https://example.com/a?b=1&c=2)", "see <https://example.com/a?b=1&amp;c=2|the docs>"},
		{"link with title", `[x](https://example.com "t")`, "<https://example.com|x>"},
		{"link text keeps no bold", "[**x** y](https://e.com)", "<https://e.com|x y>"},
		{"link with parens in url", "[w](https://en.wikipedia.org/wiki/Go_(language))", "<https://en.wikipedia.org/wiki/Go_(language)|w>"},
		{"image", "![a cat](https://e.com/cat.png)", "<https://e.com/cat.png|a cat>"},
		{"autolink", "<https://e.com>", "<https://e.com>"},
		{"bare url", "https://e.com/x_y_z", "https://e.com/x_y_z"},
		{"not a link", "[just brackets] and (parens)", "[just brackets] and (parens)"},
		{"escapes", "a < b && c > d", "a &lt; b &amp;&amp; c &gt; d"},
		{"backslash escape", `\*not italic\*`, "*not italic*"},
		{"user mention kept", "ask <@U0ALICE>", "ask <@U0ALICE>"},
		{"broadcast escaped", "<!channel> look", "&lt;!channel&gt; look"},
		{"heading", "# Title", "*Title*"},
		{"heading with bold", "## The **real** plan ##", "*The real plan*"},
		{"bullets", "- one\n* two\n+ three", "• one\n• two\n• three"},
		{"nested bullets", "- a\n  - b", "• a\n  ◦ b"},
		{"tasks", "- [ ] todo\n- [x] done", "• ☐ todo\n• ☑ done"},
		{"ordered", "1. a\n2) **b**", "1. a\n2. *b*"},
		{"quote", "> quoted **text**", "> quoted *text*"},
		{"rule", "a\n\n---\n\nb", "a\n\n──────────\n\nb"},
		{"fence drops language", "```go\nif a < b && c {\n\t**x**\n}\n```", "```\nif a &lt; b &amp;&amp; c {\n\t**x**\n}\n```"},
		{"tilde fence", "~~~\ncode\n~~~", "```\ncode\n```"},
		{"indented fence", "- item\n  ```\n  code\n  ```", "• item\n```\ncode\n```"},
		{"unclosed fence", "```\ncode", "```\ncode\n```"},
		{"one-line backticks are inline code", "```x```", "`x`"},
		{
			"table goes into a code block",
			"| Name | Qty |\n| --- | ---: |\n| **a** | 1 < 2 |\ndone",
			"```\n| Name | Qty |\n| --- | ---: |\n| **a** | 1 &lt; 2 |\n```\ndone",
		},
		{"crlf", "**a**\r\nb", "*a*\nb"},
		{"japanese", "**重要**：_注意_ してください", "*重要*：_注意_ してください"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := toMrkdwn(tt.in); got != tt.want {
				t.Errorf("toMrkdwn(%q)\n got %q\nwant %q", tt.in, got, tt.want)
			}
		})
	}
}

func TestSplitSections(t *testing.T) {
	t.Run("short text is one section", func(t *testing.T) {
		got := splitSections("a\nb", 100)
		if len(got) != 1 || got[0] != "a\nb" {
			t.Errorf("got %q", got)
		}
	})

	t.Run("cuts at line breaks", func(t *testing.T) {
		in := strings.Repeat("0123456789\n", 10) // 10 lines of 10
		got := splitSections(strings.TrimSuffix(in, "\n"), 32)
		for _, s := range got {
			if units(s) > 32 {
				t.Errorf("section too long (%d): %q", units(s), s)
			}
		}
		if strings.Join(got, "\n") != strings.TrimSuffix(in, "\n") {
			t.Errorf("content changed: %q", got)
		}
	})

	t.Run("code block straddling a cut is reopened", func(t *testing.T) {
		in := "intro\n```\n" + strings.Repeat("line\n", 20) + "```\nafter"
		got := splitSections(in, 40)
		if len(got) < 2 {
			t.Fatalf("want several sections, got %q", got)
		}
		for _, s := range got {
			if units(s) > 40 {
				t.Errorf("section too long (%d): %q", units(s), s)
			}
			if n := strings.Count(s, "```"); n%2 != 0 {
				t.Errorf("unbalanced fences in %q", s)
			}
		}
	})

	t.Run("counts UTF-16 units", func(t *testing.T) {
		in := strings.Repeat("😀", 30) // 60 units
		got := splitSections(in, 30)
		for _, s := range got {
			if units(s) > 30 {
				t.Errorf("section too long (%d units)", units(s))
			}
		}
		if strings.Join(got, "") != in {
			t.Error("content changed")
		}
	})
}

func TestBuildBlocks(t *testing.T) {
	t.Run("body and footer", func(t *testing.T) {
		blocks, fallback := buildBlocks("*hi*", "_thinking…_")
		if len(blocks) != 2 {
			t.Fatalf("got %d blocks", len(blocks))
		}
		sec, ok := blocks[0].(*slack.SectionBlock)
		if !ok || sec.Text.Type != slack.MarkdownType || sec.Text.Text != "*hi*" {
			t.Errorf("first block = %#v", blocks[0])
		}
		ctx, ok := blocks[1].(*slack.ContextBlock)
		if !ok || len(ctx.ContextElements.Elements) != 1 {
			t.Fatalf("second block = %#v", blocks[1])
		}
		if el := ctx.ContextElements.Elements[0].(*slack.TextBlockObject); el.Text != "_thinking…_" {
			t.Errorf("footer = %q", el.Text)
		}
		if fallback != "*hi*" {
			t.Errorf("fallback = %q", fallback)
		}
	})

	t.Run("footer only", func(t *testing.T) {
		blocks, fallback := buildBlocks("", "thinking…")
		if len(blocks) != 1 || fallback != "thinking…" {
			t.Errorf("got %d blocks, fallback %q", len(blocks), fallback)
		}
	})

	t.Run("too long for one message", func(t *testing.T) {
		body := strings.Repeat(strings.Repeat("x", 99)+"\n", 2000) // ~200k chars
		blocks, fallback := buildBlocks(body, "f")
		if len(blocks) != maxBlocks {
			t.Fatalf("got %d blocks, want %d", len(blocks), maxBlocks)
		}
		last := blocks[maxBlocks-2].(*slack.SectionBlock).Text.Text
		if !strings.HasSuffix(last, truncationNote) {
			t.Errorf("last section doesn't end with the note: %q", last[len(last)-40:])
		}
		if units(last) > 3000 {
			t.Errorf("last section is %d units", units(last))
		}
		if !strings.HasSuffix(fallback, "…") {
			t.Errorf("fallback = %q…", fallback[:40])
		}
	})
}
