// Command sibot is a Slack bot that talks to Claude Managed Agents.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/noi/sibot/internal/bot"
	"github.com/noi/sibot/internal/client/agent"
	"github.com/noi/sibot/internal/client/agent/claude"
	"github.com/noi/sibot/internal/client/chat"
	"github.com/noi/sibot/internal/client/chat/slack"
	"github.com/noi/sibot/internal/config"
	"github.com/noi/sibot/internal/provision"
	"github.com/noi/sibot/internal/secret"
	"github.com/noi/sibot/internal/store"
)

const usage = `usage: sibot <command> [-config path]

commands:
  run        start the bot (run "sibot provision" first)
  provision  create or update the agent and environment from agents/ and environments/
  keygen     print a new master key, or write it to a new file with -o path

-config defaults to ./config.yaml; without that file, the defaults apply in
the current directory. Paths in the config file, and the agents/ and
environments/ directories, are relative to the config file's directory.

environment:
  ANTHROPIC_API_KEY  required by provision and run
  SLACK_BOT_TOKEN    required by run: the Bot User OAuth Token (xoxb-…)
  SLACK_APP_TOKEN    required by run: the App-Level Token for Socket Mode (xapp-…)
`

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := run(ctx, os.Args[1:], os.Stdout)
	stop()
	if err != nil {
		fmt.Fprintln(os.Stderr, "sibot:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, stdout io.Writer) error {
	if len(args) == 0 {
		fmt.Fprint(os.Stderr, usage)
		return errors.New("command required")
	}
	switch args[0] {
	case "run":
		cfg, err := parseFlags("run", args[1:])
		if err != nil {
			return err
		}
		return runBot(ctx, cfg)
	case "provision":
		cfg, err := parseFlags("provision", args[1:])
		if err != nil {
			return err
		}
		if os.Getenv("ANTHROPIC_API_KEY") == "" {
			return errors.New("ANTHROPIC_API_KEY is not set")
		}
		return runProvision(ctx, cfg, claude.New(claude.Config{}), stdout)
	case "keygen":
		return keygen(args[1:], stdout)
	case "-h", "--help", "help":
		_, err := fmt.Fprint(stdout, usage)
		return err
	default:
		fmt.Fprint(os.Stderr, usage)
		return fmt.Errorf("unknown command %q", args[0])
	}
}

// keygen writes a new master key for the secrets in the database. It never
// replaces an existing file: losing the key that sealed the stored tokens
// makes them unreadable.
func keygen(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("keygen", flag.ContinueOnError)
	out := fs.String("o", "", "write the key to this new file (mode 0600) instead of stdout")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("keygen: unexpected argument %q", fs.Arg(0))
	}
	key := secret.Generate() + "\n"
	if *out == "" {
		_, err := io.WriteString(stdout, key)
		return err
	}
	f, err := os.OpenFile(*out, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return fmt.Errorf("keygen: %w", err)
	}
	if _, err := io.WriteString(f, key); err != nil {
		_ = f.Close()
		return fmt.Errorf("keygen: %w", err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("keygen: %w", err)
	}
	_, err = fmt.Fprintf(stdout, "wrote %s; point %s at it\n", *out, secret.EnvKeyFile)
	return err
}

const defaultConfigPath = "config.yaml"

func parseFlags(name string, args []string) (config.Config, error) {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	path := fs.String("config", defaultConfigPath, "config file")
	if err := fs.Parse(args); err != nil {
		return config.Config{}, err
	}
	if fs.NArg() > 0 {
		return config.Config{}, fmt.Errorf("%s: unexpected argument %q", name, fs.Arg(0))
	}
	explicit := false
	fs.Visit(func(f *flag.Flag) { explicit = explicit || f.Name == "config" })

	cfg, err := config.Load(*path)
	// The file is optional only at the default path: a path given on the
	// command line that doesn't exist is a mistake, not a request for defaults.
	if errors.Is(err, os.ErrNotExist) && !explicit {
		return config.Default("."), nil
	}
	return cfg, err
}

func runProvision(ctx context.Context, cfg config.Config, api agent.Provisioner, out io.Writer) error {
	// Read the definitions before touching the database or the API, so a
	// broken file changes nothing.
	def, err := provision.Load(cfg.Dir, cfg.Agent)
	if err != nil {
		return err
	}
	st, err := store.Open(ctx, store.Config{Path: cfg.DBPath})
	if err != nil {
		return err
	}
	defer func() { _ = st.Close() }()

	res, err := provision.Apply(ctx, provision.Config{API: api, Store: st}, def)
	if err != nil {
		return err
	}
	p := res.Provision
	_, err = fmt.Fprintf(out, "environment %s (%s): %s\nagent %s (%s v%d): %s\n",
		def.Environment.Name, p.EnvironmentID, res.Environment,
		def.Agent.Name, p.Agent.ID, p.Agent.Version, res.Agent)
	return err
}

func runBot(ctx context.Context, cfg config.Config) error {
	st, err := store.Open(ctx, store.Config{Path: cfg.DBPath})
	if err != nil {
		return err
	}
	defer func() { _ = st.Close() }()

	// The bot never creates agents or environments itself; that is
	// provision's job, so a missing record stops it here.
	p, err := st.GetProvision(ctx, cfg.Agent)
	if errors.Is(err, store.ErrNotFound) {
		return fmt.Errorf("no agent %q provisioned in %s: run \"sibot provision\" first", cfg.Agent, cfg.DBPath)
	} else if err != nil {
		return err
	}

	if os.Getenv("ANTHROPIC_API_KEY") == "" {
		return errors.New("ANTHROPIC_API_KEY is not set")
	}
	sl, err := slack.New(slack.Config{
		BotToken: os.Getenv("SLACK_BOT_TOKEN"),
		AppToken: os.Getenv("SLACK_APP_TOKEN"),
	})
	if err != nil {
		return err
	}
	return serve(ctx, cfg, p, claude.New(claude.Config{}), sl, st.Bot(""), slog.Default())
}

// serve runs the bot until ctx is done.
func serve(ctx context.Context, cfg config.Config, p store.Provision, ag agent.Client, ch chat.Client, st bot.Store, log *slog.Logger) error {
	spec := bot.SessionSpec{Agent: p.Agent, EnvironmentID: p.EnvironmentID}
	channels := make(map[string]bot.Channel, len(cfg.AllowedChannels))
	for _, c := range cfg.AllowedChannels {
		// config accepts only the thread mode for now.
		channels[c.ID] = bot.Channel{Mode: bot.Mode(c.Mode), Session: spec}
	}
	b, err := bot.New(bot.Config{
		Agent:        ag,
		Chat:         ch,
		Store:        st,
		Channels:     channels,
		AllowedUsers: cfg.AllowedUsers,
		IdleArchive:  cfg.ThreadIdleArchive,
		Logger:       log,
	})
	if err != nil {
		return err
	}
	if len(channels) == 0 {
		log.WarnContext(ctx, "sibot: allowed_channels is empty, so the bot will answer no one")
	}
	log.InfoContext(ctx, "sibot: running", "agent", p.Agent.ID, "agent_version", p.Agent.Version,
		"environment", p.EnvironmentID, "channels", len(channels), "users", len(cfg.AllowedUsers))
	return b.Run(ctx)
}
