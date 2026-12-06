//go:build live

package claude

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2"

	"github.com/noi/sibot/internal/client/agent"
)

// TestVaultProbe answers, against the real API, what the GCP investigation
// design rests on: whether an environment-variable credential's secret and
// hosts can be changed in place, whether those changes, a credential delete
// and an environment allowed-hosts change reach a session that is already
// running, and what the sandbox sees in the variable.
//
// Two echo hosts stand in for Google's APIs: the session sends the variable
// in a header and reads back what arrived. Run it with `make probe-vault`.
// Everything it creates is deleted (the agent archived) at the end.
func TestVaultProbe(t *testing.T) {
	if os.Getenv("ANTHROPIC_API_KEY") == "" {
		t.Skip("needs ANTHROPIC_API_KEY")
	}
	const (
		hostA  = "httpbin.org"
		hostB  = "postman-echo.com"
		envVar = "PROBE_TOKEN"
	)
	ctx := context.Background()
	c := New(Config{})
	p := &probe{t: t, c: c, ctx: ctx}
	name := "sibot-vault-probe-" + randHex(4)
	secret1, secret2 := "s1-"+randHex(12), "s2-"+randHex(12)
	p.redact = []string{secret1, "<secret1>", secret2, "<secret2>"}

	env, err := c.CreateEnvironment(ctx, agent.EnvironmentDef{
		Name:   name,
		Config: agent.CloudConfig(agent.Networking{Type: agent.Limited, AllowedHosts: []string{hostA, hostB}}),
	})
	if err != nil {
		t.Fatal(err)
	}
	p.cleanup("delete environment", func(ctx context.Context) error {
		_, err := c.sdk.Beta.Environments.Delete(ctx, env.ID, anthropic.BetaEnvironmentDeleteParams{})
		return err
	})
	ag, err := c.CreateAgent(ctx, agent.AgentDef{
		Name:  name,
		Model: "claude-sonnet-5-5",
		System: "You are a test harness. When the user gives you a shell command, run it verbatim with the bash tool " +
			"exactly once, then reply with only the word done. Never change, split or retry the command.",
		Tools: []agent.Tool{{Name: "bash"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	p.cleanup("archive agent", func(ctx context.Context) error { return c.ArchiveAgent(ctx, ag.ID) })
	vault, err := c.CreateVault(ctx, agent.VaultDef{Name: name})
	if err != nil {
		t.Fatal(err)
	}
	p.cleanup("delete vault", func(ctx context.Context) error { return c.DeleteVault(ctx, vault.ID) })
	cred, err := c.CreateEnvCredential(ctx, vault.ID, agent.EnvCredentialDef{
		Name: name, EnvVar: envVar, Secret: secret1, AllowedHosts: []string{hostA},
	})
	if err != nil {
		t.Fatal(err)
	}
	credDeleted := false
	p.cleanup("delete credential", func(ctx context.Context) error {
		if credDeleted {
			return nil
		}
		return c.DeleteCredential(ctx, vault.ID, cred.ID)
	})
	sess, err := c.CreateSession(ctx, agent.CreateSessionInput{
		Agent: ag, EnvironmentID: env.ID, VaultIDs: []string{vault.ID}, Title: name,
	})
	if err != nil {
		t.Fatal(err)
	}
	p.sess = sess.ID
	p.cleanup("delete session", func(ctx context.Context) error {
		_, err := c.sdk.Beta.Sessions.Delete(ctx, string(sess.ID), anthropic.BetaSessionDeleteParams{})
		return err
	})
	p.redact = append(p.redact, cred.ID, "<credential-id>", vault.ID, "<vault-id>", env.ID, "<env-id>", ag.ID, "<agent-id>", string(sess.ID), "<session-id>")

	check := func(hosts ...string) string {
		var b strings.Builder
		b.WriteString(`echo "$(date -u +%T) env: $` + envVar + `"; `)
		for _, h := range hosts {
			fmt.Fprintf(&b, `printf '%%s %s: ' "$(date -u +%%T)"; `+
				`out=$(curl -sS -m 15 https://%s/headers -H "X-Probe: $%s" 2>&1); `+
				`echo "$out" | grep -io '"x-probe": *"[^"]*"' || echo "no x-probe header: $(echo "$out" | head -c 150)"; `,
				h, h, envVar)
		}
		return b.String()
	}
	loop := func(cmd string) string {
		return `for i in 1 2 3 4 5 6 7 8; do ` + cmd + ` sleep 10; done`
	}

	t.Logf("A = %s, B = %s; the environment allows both", hostA, hostB)
	p.step("1. baseline: hosts=[A], secret1", check(hostA, hostB), 0, nil)

	p.change("update secret to secret2", func() error {
		_, err := c.UpdateEnvCredential(ctx, vault.ID, cred.ID, agent.EnvCredentialUpdate{Secret: secret2})
		return err
	})
	p.step("2. next turn after secret update", check(hostA, hostB), 0, nil)

	p.change("update credential hosts to [B]", func() error {
		got, err := c.UpdateEnvCredential(ctx, vault.ID, cred.ID, agent.EnvCredentialUpdate{AllowedHosts: []string{hostB}})
		if err == nil {
			t.Logf("    API now reports hosts %v", got.AllowedHosts)
		}
		return err
	})
	p.step("3. next turn after hosts update", check(hostA, hostB), 0, nil)

	p.step("4. during a turn: update credential hosts back to [A] at ~25s", loop(check(hostA, hostB)), 25*time.Second, func() error {
		_, err := c.UpdateEnvCredential(ctx, vault.ID, cred.ID, agent.EnvCredentialUpdate{AllowedHosts: []string{hostA}})
		return err
	})

	p.step("5. during a turn: delete the credential at ~25s", loop(check(hostA)), 25*time.Second, func() error {
		err := c.DeleteCredential(ctx, vault.ID, cred.ID)
		credDeleted = err == nil
		return err
	})
	p.step("6. next turn after credential delete", check(hostA), 0, nil)

	p.step("7. during a turn: drop A from the environment's allowed hosts at ~25s", loop(check(hostA, hostB)), 25*time.Second, func() error {
		_, err := c.UpdateEnvironment(ctx, env.ID, agent.EnvironmentDef{
			Name:   name,
			Config: agent.CloudConfig(agent.Networking{Type: agent.Limited, AllowedHosts: []string{hostB}}),
		})
		return err
	})
	p.step("8. next turn after the environment change", check(hostA, hostB), 0, nil)

	t.Log("Read each line as: <secret1>/<secret2> = the real value reached the host, " +
		"the env value = only the placeholder did, no x-probe header = the request failed or was blocked.")
}

type probe struct {
	t      *testing.T
	c      *Client
	ctx    context.Context
	sess   agent.SessionID
	redact []string
}

func (p *probe) log(format string, args ...any) {
	p.t.Log(strings.NewReplacer(p.redact...).Replace(fmt.Sprintf(format, args...)))
}

// cleanup runs even after a failure, in reverse order, on a context of its own.
func (p *probe) cleanup(what string, f func(context.Context) error) {
	p.t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		if err := f(ctx); err != nil {
			p.t.Errorf("cleanup: %s: %v", what, err)
			return
		}
		p.t.Logf("cleanup: %s", what)
	})
}

func (p *probe) change(what string, f func() error) {
	p.log("%s change: %s", time.Now().UTC().Format(time.TimeOnly), what)
	if err := f(); err != nil {
		p.t.Fatalf("%s: %v", what, err)
	}
}

// step runs cmd in one turn and logs what the bash tool printed. With
// after > 0, change runs that long after the message is sent, while the
// turn is still going.
func (p *probe) step(title, cmd string, after time.Duration, change func() error) {
	p.log("== %s", title)
	ctx, cancel := context.WithTimeout(p.ctx, 5*time.Minute)
	defer cancel()
	ch, err := p.c.RunTurn(ctx, p.sess, agent.UserMessage{Text: "Run this command:\n\n```\n" + cmd + "\n```"})
	if err != nil {
		p.t.Fatal(err)
	}
	changed := make(chan error, 1)
	if change != nil {
		go func() {
			time.Sleep(after)
			p.log("%s change during the turn", time.Now().UTC().Format(time.TimeOnly))
			changed <- change()
		}()
	}
	ran := 0
	for ev := range ch {
		switch e := ev.(type) {
		case agent.ToolUse:
			ran++
		case agent.ToolResult:
			p.log("%s", e.Output)
		case agent.TurnEnded:
			if e.Reason != agent.EndTurn {
				p.t.Fatalf("turn ended with %s", e.Reason)
			}
		case agent.StreamFailed:
			p.t.Fatal(e.Err)
		}
	}
	if ran != 1 {
		p.log("(the agent ran %d commands, not 1)", ran)
	}
	if change != nil {
		if err := <-changed; err != nil {
			p.t.Fatal(err)
		}
	}
}

func randHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
