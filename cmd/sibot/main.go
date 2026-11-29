// Command sibot is a Slack bot that talks to Claude Managed Agents.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"github.com/noi/sibot/internal/client/agent"
	"github.com/noi/sibot/internal/client/agent/claude"
	"github.com/noi/sibot/internal/config"
	"github.com/noi/sibot/internal/provision"
	"github.com/noi/sibot/internal/store"
)

const usage = `usage: sibot <command> [-config path]

commands:
  run        start the bot (run "sibot provision" first)
  provision  create or update the agent and environment from agents/ and environments/

-config defaults to ./config.yaml; without that file, the defaults apply in
the current directory. Paths in the config file, and the agents/ and
environments/ directories, are relative to the config file's directory.

environment:
  ANTHROPIC_API_KEY  required by provision and run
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

var errNotImplemented = errors.New("not implemented yet")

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
	case "-h", "--help", "help":
		_, err := fmt.Fprint(stdout, usage)
		return err
	default:
		fmt.Fprint(os.Stderr, usage)
		return fmt.Errorf("unknown command %q", args[0])
	}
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
	if _, err := st.GetProvision(ctx, cfg.Agent); errors.Is(err, store.ErrNotFound) {
		return fmt.Errorf("no agent %q provisioned in %s: run \"sibot provision\" first", cfg.Agent, cfg.DBPath)
	} else if err != nil {
		return err
	}
	return errNotImplemented
}
