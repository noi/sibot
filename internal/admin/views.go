package admin

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"time"

	"github.com/noi/sibot/internal/client/agent"
	"github.com/noi/sibot/internal/manage"
	"github.com/noi/sibot/internal/store"
)

// The JSON shapes follow web/src/api/types.ts.

type workspaceJSON struct {
	TeamID string `json:"teamId"`
	Name   string `json:"name"`
	Domain string `json:"domain"`
}

type versionJSON struct {
	Version   int       `json:"version"`
	CreatedAt time.Time `json:"createdAt"`
	Summary   string    `json:"summary"`
	BySibot   bool      `json:"bySibot"`
	Model     string    `json:"model"`
	Tools     []string  `json:"tools"`
	// Prompt is the bot's part; SystemPrompt is what the API has.
	Prompt       string `json:"prompt"`
	SystemPrompt string `json:"systemPrompt"`
	// FixedVersion is 0 (and FixedLanguage empty) when the prompt doesn't
	// end with a fixed part sibot knows.
	FixedVersion  int    `json:"fixedVersion"`
	FixedLanguage string `json:"fixedLanguage"`
}

type agentJSON struct {
	ID             string        `json:"id"`
	Name           string        `json:"name"`
	Versions       []versionJSON `json:"versions"`
	PinnedVersion  *int          `json:"pinnedVersion"`
	ChangedOutside bool          `json:"changedOutside"`
	FixedOutdated  bool          `json:"fixedOutdated"`
	// Language is the bot's prompt language; FixedPrompt is the current
	// fixed part in it.
	Language     string `json:"language"`
	FixedPrompt  string `json:"fixedPrompt"`
	FixedVersion int    `json:"fixedVersion"`
}

type networkingJSON struct {
	Type                 agent.NetworkingType `json:"type"`
	AllowedHosts         []string             `json:"allowedHosts"`
	AllowPackageManagers bool                 `json:"allowPackageManagers"`
	AllowMCPServers      bool                 `json:"allowMcpServers"`
}

type environmentJSON struct {
	ID         string          `json:"id"`
	Name       string          `json:"name"`
	Networking *networkingJSON `json:"networking"`
}

type memoryEntryJSON struct {
	Path      string    `json:"path"`
	Size      int64     `json:"size"`
	UpdatedAt time.Time `json:"updatedAt"`
}

type memoryJSON struct {
	ID           string            `json:"id"`
	Name         string            `json:"name"`
	Enabled      bool              `json:"enabled"`
	Access       string            `json:"access"`
	Instructions string            `json:"instructions"`
	Memories     []memoryEntryJSON `json:"memories"`
}

type channelJSON struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type userJSON struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type credentialsJSON struct {
	BotTokenSet      bool       `json:"botTokenSet"`
	AppTokenSet      bool       `json:"appTokenSet"`
	SigningSecretSet bool       `json:"signingSecretSet"`
	UpdatedAt        *time.Time `json:"updatedAt"`
	AuthTest         *authJSON  `json:"authTest"`
}

type authJSON struct {
	OK          bool          `json:"ok"`
	Team        workspaceJSON `json:"team"`
	BotUserID   string        `json:"botUserId"`
	BotUserName string        `json:"botUserName"`
	AppID       string        `json:"appId"`
	Error       string        `json:"error,omitempty"`
}

type botJSON struct {
	ID            string           `json:"id"`
	Name          string           `json:"name"`
	Description   string           `json:"description"`
	Enabled       bool             `json:"enabled"`
	Status        string           `json:"status"`
	StatusMessage string           `json:"statusMessage,omitempty"`
	Workspace     *workspaceJSON   `json:"workspace"`
	Agent         *agentJSON       `json:"agent"`
	Environment   *environmentJSON `json:"environment"`
	Memory        *memoryJSON      `json:"memory"`
	ChannelScope  store.Scope      `json:"channelScope"`
	Channels      []channelJSON    `json:"channels"`
	UserScope     store.Scope      `json:"userScope"`
	Users         []userJSON       `json:"users"`
	Repositories  []repositoryJSON `json:"repositories"`
	// ThreadIdleArchive is null when the bot inherits the global default.
	ThreadIdleArchive *string         `json:"threadIdleArchive"`
	Credentials       credentialsJSON `json:"credentials"`
	// Problems are what couldn't be read from the API, or what is missing;
	// the rest of the bot is still shown.
	Problems  []string  `json:"problems"`
	Complete  bool      `json:"complete"`
	CreatedAt time.Time `json:"createdAt"`
}

func (s *Server) botView(ctx context.Context, b store.Bot) botJSON {
	return s.botViewWith(ctx, b, s.statuses(ctx))
}

func (s *Server) botViewWith(ctx context.Context, b store.Bot, statuses map[string]store.BotStatus) botJSON {
	state, msg := s.botStatus(b, statuses)
	v := botJSON{
		ID: b.ID, Name: b.Name, Description: b.Description, Enabled: b.Enabled,
		Status: string(state), StatusMessage: msg,
		Complete:     b.AgentID != "" && b.EnvironmentID != "" && b.MemoryStoreID != "",
		ChannelScope: b.ChannelScope,
		Channels:     []channelJSON{},
		UserScope:    b.UserScope,
		Users:        []userJSON{},
		Repositories: []repositoryJSON{},
		Problems:     []string{},
		CreatedAt:    b.CreatedAt,
	}
	problem := func(what string, err error) {
		v.Problems = append(v.Problems, what+": "+err.Error())
	}
	if !v.Complete {
		v.Problems = append(v.Problems, manage.ErrIncomplete.Error())
	}
	if b.ThreadIdleArchive > 0 {
		d := formatDuration(b.ThreadIdleArchive)
		v.ThreadIdleArchive = &d
	}

	if app, err := s.cfg.Store.GetSlackApp(ctx, b.ID); err == nil {
		ws := workspaceJSON{TeamID: app.TeamID, Name: app.TeamName, Domain: app.TeamDomain}
		v.Workspace = &ws
		updated := app.UpdatedAt
		v.Credentials = credentialsJSON{
			BotTokenSet: true, AppTokenSet: app.AppTokenSet, SigningSecretSet: app.SigningSecretSet, UpdatedAt: &updated,
			AuthTest: &authJSON{OK: true, Team: ws, BotUserID: app.BotUserID, BotUserName: app.BotUserName, AppID: app.AppID},
		}
	} else if !errors.Is(err, store.ErrNotFound) {
		problem("Slack app", err)
	}
	if chs, err := s.cfg.Store.ListChannels(ctx, b.ID); err == nil {
		for _, c := range chs {
			v.Channels = append(v.Channels, channelJSON{ID: c.ID, Name: c.Name})
		}
	} else {
		problem("channels", err)
	}
	if rs, err := s.cfg.Store.ListRepositories(ctx, b.ID); err == nil {
		for _, r := range rs {
			v.Repositories = append(v.Repositories, repositoryView(r))
		}
	} else {
		problem("repositories", err)
	}
	if us, err := s.cfg.Store.ListUsers(ctx, b.ID); err == nil {
		for _, u := range us {
			v.Users = append(v.Users, userJSON{ID: u.ID, Name: u.Name})
		}
	} else {
		problem("users", err)
	}

	if b.AgentID != "" {
		a, err := s.cfg.Manage.Agent(ctx, b.ID)
		if err != nil {
			problem("agent", err)
		}
		v.Agent = agentView(b, a)
	}
	if b.EnvironmentID != "" {
		v.Environment = &environmentJSON{ID: b.EnvironmentID, Name: "sibot-env-" + b.ID}
		if n, err := s.cfg.Manage.Networking(ctx, b.ID); err == nil {
			v.Environment.Networking = networkingView(n)
		} else {
			problem("environment", err)
		}
	}
	if b.MemoryStoreID != "" {
		m := &memoryJSON{
			ID: b.MemoryStoreID, Name: "sibot-memory-" + b.ID,
			Enabled: b.Memory.Enabled, Access: b.Memory.Access, Instructions: b.Memory.Instructions,
			Memories: []memoryEntryJSON{},
		}
		if ms, err := s.cfg.Manage.Memories(ctx, b.ID); err == nil {
			for _, e := range ms {
				m.Memories = append(m.Memories, memoryEntryJSON{Path: e.Path, Size: e.Size, UpdatedAt: e.UpdatedAt})
			}
		} else {
			problem("memory store", err)
		}
		v.Memory = m
	}
	return v
}

func agentView(b store.Bot, a manage.AgentState) *agentJSON {
	out := &agentJSON{ID: b.AgentID, Name: "sibot-agent-" + b.ID, Versions: []versionJSON{},
		ChangedOutside: a.ChangedOutside, FixedOutdated: a.FixedOutdated,
		Language: b.PromptLanguage, FixedPrompt: manage.FixedPart(manage.FixedVersion, b.PromptLanguage), FixedVersion: manage.FixedVersion}
	if b.PinnedVersion > 0 {
		p := b.PinnedVersion
		out.PinnedVersion = &p
	}
	for _, ver := range a.Versions {
		tools := ver.Tools
		if tools == nil {
			tools = []string{}
		}
		out.Versions = append(out.Versions, versionJSON{
			Version: ver.Version, CreatedAt: ver.CreatedAt, Summary: ver.Summary, BySibot: ver.BySibot,
			Model: ver.Model, Tools: tools, Prompt: ver.Prompt, SystemPrompt: ver.System, FixedVersion: ver.FixedVersion, FixedLanguage: ver.FixedLanguage,
		})
	}
	return out
}

func networkingView(n agent.Networking) *networkingJSON {
	hosts := n.AllowedHosts
	if hosts == nil {
		hosts = []string{}
	}
	return &networkingJSON{Type: n.Type, AllowedHosts: hosts, AllowPackageManagers: n.AllowPackageManagers, AllowMCPServers: n.AllowMCPServers}
}

var durationRE = regexp.MustCompile(`^(\d+)(m|h|d)$`)

// parseDuration reads the UI's durations: a whole number of minutes, hours
// or days, at least a minute.
func parseDuration(s string) (time.Duration, error) {
	m := durationRE.FindStringSubmatch(s)
	if m == nil {
		return 0, fmt.Errorf("%w: duration %q: use a number with m, h or d (e.g. 30m, 72h, 7d)", errBadRequest, s)
	}
	n, err := strconv.Atoi(m[1])
	if err != nil || n > 365*24*60 {
		return 0, fmt.Errorf("%w: duration %q is too long", errBadRequest, s)
	}
	unit := map[string]time.Duration{"m": time.Minute, "h": time.Hour, "d": 24 * time.Hour}[m[2]]
	d := time.Duration(n) * unit
	if d < store.MinThreadIdleArchive {
		return 0, fmt.Errorf("%w: duration %q is shorter than a minute", errBadRequest, s)
	}
	return d, nil
}

func formatDuration(d time.Duration) string {
	switch {
	case d%(24*time.Hour) == 0:
		return strconv.Itoa(int(d/(24*time.Hour))) + "d"
	case d%time.Hour == 0:
		return strconv.Itoa(int(d/time.Hour)) + "h"
	default:
		return strconv.Itoa(int(d/time.Minute)) + "m"
	}
}
