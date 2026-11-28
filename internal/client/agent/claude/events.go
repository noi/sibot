package claude

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/noi/sibot/internal/client/agent"
)

// Events are decoded from their raw JSON with local structs rather than the
// SDK's union types: the union covers dozens of beta event types and a shape
// change in any of them would surface here as a decode error, while these
// structs read only the fields sibot uses.

// decoded carries, besides the app-level event, what a turn needs for
// bookkeeping.
type decoded struct {
	event agent.Event
	typ   string
	id    string
	usage agent.Usage // set on span.model_request_end
}

type textBlock struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

// joinText drops non-text blocks (e.g. "redacted"). Blocks are joined without
// a separator so that streamed fragments stay a prefix of the final text.
func joinText(blocks []textBlock) string {
	var b strings.Builder
	for _, blk := range blocks {
		if blk.Type == "text" {
			b.WriteString(blk.Text)
		}
	}
	return b.String()
}

func decodeEvent(raw []byte) (decoded, error) {
	var head struct {
		Type string `json:"type"`
		ID   string `json:"id"`
	}
	if err := json.Unmarshal(raw, &head); err != nil {
		return decoded{}, fmt.Errorf("decode event: %w", err)
	}
	d := decoded{typ: head.Type, id: head.ID}
	ev, usage, ok := convert(head.Type, head.ID, raw)
	if !ok {
		ev = agent.Unknown{Type: head.Type, Raw: append(json.RawMessage(nil), raw...)}
	}
	d.event, d.usage = ev, usage
	return d, nil
}

// convert reports ok=false for event types it doesn't map, and for known
// types whose shape it can't read, so that both arrive as Unknown.
func convert(typ, id string, raw []byte) (agent.Event, agent.Usage, bool) {
	switch typ {
	case "event_delta":
		var e struct {
			EventID string `json:"event_id"`
			Delta   struct {
				Type    string    `json:"type"`
				Content textBlock `json:"content"`
			} `json:"delta"`
		}
		if json.Unmarshal(raw, &e) != nil || e.Delta.Type != "content_delta" || e.Delta.Content.Type != "text" {
			return nil, agent.Usage{}, false
		}
		return agent.TextDelta{MessageID: e.EventID, Text: e.Delta.Content.Text}, agent.Usage{}, true

	case "agent.message":
		var e struct {
			Content []textBlock `json:"content"`
		}
		if json.Unmarshal(raw, &e) != nil {
			return nil, agent.Usage{}, false
		}
		return agent.MessageDone{MessageID: id, Text: joinText(e.Content)}, agent.Usage{}, true

	case "agent.tool_use", "agent.mcp_tool_use", "agent.custom_tool_use":
		var e struct {
			Name  string          `json:"name"`
			Input json.RawMessage `json:"input"`
		}
		if json.Unmarshal(raw, &e) != nil {
			return nil, agent.Usage{}, false
		}
		return agent.ToolUse{ID: id, Name: e.Name, Input: e.Input}, agent.Usage{}, true

	case "agent.tool_result", "agent.mcp_tool_result":
		var e struct {
			ToolUseID    string      `json:"tool_use_id"`
			MCPToolUseID string      `json:"mcp_tool_use_id"`
			IsError      bool        `json:"is_error"`
			Content      []textBlock `json:"content"`
		}
		if json.Unmarshal(raw, &e) != nil {
			return nil, agent.Usage{}, false
		}
		useID := e.ToolUseID
		if useID == "" {
			useID = e.MCPToolUseID
		}
		return agent.ToolResult{ToolUseID: useID, IsError: e.IsError, Output: joinText(e.Content)}, agent.Usage{}, true

	case "session.status_idle":
		var e struct {
			StopReason struct {
				Type string `json:"type"`
			} `json:"stop_reason"`
		}
		if json.Unmarshal(raw, &e) != nil {
			return nil, agent.Usage{}, false
		}
		return agent.TurnEnded{Reason: stopReason(e.StopReason.Type)}, agent.Usage{}, true

	case "session.status_terminated":
		return agent.TurnEnded{Reason: agent.OtherReason}, agent.Usage{}, true

	case "span.model_request_end":
		// Passed on as Unknown; the turn only reads the usage from it.
		var e struct {
			ModelUsage struct {
				InputTokens  int `json:"input_tokens"`
				OutputTokens int `json:"output_tokens"`
			} `json:"model_usage"`
		}
		if json.Unmarshal(raw, &e) != nil {
			return nil, agent.Usage{}, false
		}
		return nil, agent.Usage{InputTokens: e.ModelUsage.InputTokens, OutputTokens: e.ModelUsage.OutputTokens}, false
	}
	return nil, agent.Usage{}, false
}

func stopReason(s string) agent.StopReason {
	switch r := agent.StopReason(s); r {
	case agent.EndTurn, agent.RequiresAction, agent.BudgetReached, agent.Refusal, agent.RetriesExhausted:
		return r
	}
	return agent.OtherReason
}
