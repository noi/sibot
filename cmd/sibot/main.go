// Command sibot runs Slack bots that talk to Claude Managed Agents, and the
// admin UI that manages them.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/noi/sibot/internal/admin"
	"github.com/noi/sibot/internal/bot"
	"github.com/noi/sibot/internal/client/agent"
	"github.com/noi/sibot/internal/client/agent/claude"
	"github.com/noi/sibot/internal/client/chat"
	"github.com/noi/sibot/internal/client/chat/slack"
	"github.com/noi/sibot/internal/client/repo"
	"github.com/noi/sibot/internal/client/repo/github"
	"github.com/noi/sibot/internal/fleet"
	"github.com/noi/sibot/internal/manage"
	"github.com/noi/sibot/internal/repos"
	"github.com/noi/sibot/internal/secret"
	"github.com/noi/sibot/internal/store"
	"github.com/noi/sibot/internal/store/backend"
	"github.com/noi/sibot/web"
)

const usage = `usage: sibot <command> [flags]

commands:
  run     run every enabled bot and serve the admin UI, in one process
  bot     run every enabled bot (the bot service); waits its turn while
          another process runs them
  admin   serve the admin UI (the admin service); the bots run elsewhere
  keygen  print a new master key, or write it to a new file with -o path

flags (each also read from the environment variable shown):
  -db url           the database (SIBOT_DB, default sibot.db): a SQLite file,
                    created if missing (a path, or sqlite:///path), or Firestore
                    (firestore://<project> or firestore://<project>/<database>)
  -admin-addr addr  where the admin UI listens (run, admin); loopback only
                    (SIBOT_ADMIN_ADDR, default 127.0.0.1:8484)

environment:
  ANTHROPIC_API_KEY      required by run, bot and admin
  SIBOT_GITHUB_API_URL   GitHub's API (default https://api.github.com; for
                         GitHub Enterprise Server, https://host/api/v3)
  SIBOT_MASTER_KEY_FILE  required (or SIBOT_MASTER_KEY): the key that seals
                         the Slack tokens in the database; see keygen
`

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := run(ctx, os.Args[1:], os.Stdout, os.Getenv)
	stop()
	if err != nil {
		fmt.Fprintln(os.Stderr, "sibot:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, stdout io.Writer, getenv func(string) string) error {
	if len(args) == 0 {
		fmt.Fprint(os.Stderr, usage)
		return errors.New("command required")
	}
	switch args[0] {
	case "run", "bot", "admin":
		return serveCmd(ctx, args[0], args[1:], getenv)
	case "keygen":
		return keygen(args[1:], stdout)
	case "provision":
		return errors.New(`"sibot provision" is gone: create bots in the admin UI ("sibot run")`)
	case "-h", "--help", "help":
		_, err := fmt.Fprint(stdout, usage)
		return err
	default:
		fmt.Fprint(os.Stderr, usage)
		return fmt.Errorf("unknown command %q", args[0])
	}
}

const (
	defaultDB        = "sibot.db"
	defaultAdminAddr = "127.0.0.1:8484"
)

type runFlags struct {
	db, adminAddr string
}

// parseFlags reads the flags of cmd (run, bot or admin).
func parseFlags(cmd string, args []string, getenv func(string) string) (runFlags, error) {
	f := runFlags{db: or(getenv("SIBOT_DB"), defaultDB)}
	fs := flag.NewFlagSet(cmd, flag.ContinueOnError)
	fs.StringVar(&f.db, "db", f.db, "database: a SQLite path, sqlite:///path or firestore://<project>[/<database>]")
	if cmd != "bot" {
		f.adminAddr = or(getenv("SIBOT_ADMIN_ADDR"), defaultAdminAddr)
		fs.StringVar(&f.adminAddr, "admin-addr", f.adminAddr, "admin UI address (loopback only)")
	}
	if err := fs.Parse(args); err != nil {
		return runFlags{}, err
	}
	if fs.NArg() > 0 {
		return runFlags{}, fmt.Errorf("%s: unexpected argument %q", cmd, fs.Arg(0))
	}
	if f.adminAddr != "" {
		return f, admin.CheckAddr(f.adminAddr)
	}
	return f, nil
}

func or(s, def string) string {
	if s == "" {
		return def
	}
	return s
}

func serveCmd(ctx context.Context, cmd string, args []string, getenv func(string) string) error {
	f, err := parseFlags(cmd, args, getenv)
	if err != nil {
		return err
	}
	key, err := secret.Load(getenv)
	if err != nil {
		return err
	}
	if getenv("ANTHROPIC_API_KEY") == "" {
		return errors.New("ANTHROPIC_API_KEY is not set")
	}
	log := slog.Default()
	// run refuses a database another sibot runs the bots on, as it always
	// has; bot waits for its turn.
	st, err := backend.Open(ctx, f.db, backend.Options{Key: key, Exclusive: cmd == "run", Logger: log})
	if err != nil {
		return err
	}
	defer func() { _ = st.Close() }()
	cl := claude.New(claude.Config{APIKey: getenv("ANTHROPIC_API_KEY")})
	gh := github.New(github.Config{BaseURL: getenv("SIBOT_GITHUB_API_URL")})
	d := deps{store: st, api: cl, agent: cl, github: gh, newChat: slackClient(log), log: log}

	switch cmd {
	case "bot":
		return runBots(ctx, d)
	case "admin":
		ln, err := net.Listen("tcp", f.adminAddr)
		if err != nil {
			return err
		}
		d.listener = ln
		return serveAdmin(ctx, d)
	}
	lease, err := st.AcquireLease(ctx)
	if err != nil {
		return err
	}
	ln, err := net.Listen("tcp", f.adminAddr)
	if err != nil {
		_ = lease.Release(context.WithoutCancel(ctx))
		return err
	}
	d.listener = ln
	return serve(ctx, d, lease)
}

func slackClient(log *slog.Logger) func(store.SlackTokens) (chat.Client, error) {
	return func(t store.SlackTokens) (chat.Client, error) {
		return slack.New(slack.Config{BotToken: t.BotToken, AppToken: t.AppToken, Logger: log})
	}
}

type deps struct {
	store    store.Store
	api      agent.Resources
	agent    agent.Client
	github   repo.Client
	newChat  func(store.SlackTokens) (chat.Client, error)
	listener net.Listener
	log      *slog.Logger
	// fleet adjusts the fleet's config (tests shorten its intervals).
	fleet func(*fleet.Config)
	// leaseRetry is how often runBots tries for the lease while another
	// process holds it (defaultLeaseRetry when zero).
	leaseRetry time.Duration
}

const defaultLeaseRetry = 5 * time.Second

// serve runs the bots under the lease and the admin server, in one process,
// until ctx is done or the lease is lost.
func serve(ctx context.Context, d deps, lease store.Lease) error {
	defer func() { _ = lease.Release(context.WithoutCancel(ctx)) }()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		select {
		case <-lease.Lost():
			d.log.ErrorContext(ctx, "sibot: lost the lease to run the bots; stopping")
			cancel()
		case <-ctx.Done():
		}
	}()
	fleetDone := make(chan error, 1)
	go func() { fleetDone <- runFleet(ctx, d) }()
	err := serveAdmin(ctx, d)
	cancel()
	if ferr := <-fleetDone; err == nil {
		err = ferr
	}
	return err
}

// runBots runs the fleet whenever this process holds the lease, until ctx is
// done. Another process holding it (the previous revision, during a
// deploy) is waited out.
func runBots(ctx context.Context, d deps) error {
	retry := d.leaseRetry
	if retry <= 0 {
		retry = defaultLeaseRetry
	}
	waiting := false
	for {
		lease, err := d.store.AcquireLease(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			if !errors.Is(err, store.ErrLocked) {
				d.log.ErrorContext(ctx, "sibot: take the lease", "err", err)
			} else if !waiting {
				d.log.InfoContext(ctx, "sibot: another process runs the bots; waiting for the lease")
			}
			waiting = true
			select {
			case <-ctx.Done():
				return nil
			case <-time.After(retry):
			}
			continue
		}
		waiting = false
		d.log.InfoContext(ctx, "sibot: took the lease; running the bots")
		lctx, cancel := context.WithCancel(ctx)
		go func() {
			select {
			case <-lease.Lost():
				d.log.ErrorContext(ctx, "sibot: lost the lease; stopping the bots")
				cancel()
			case <-lctx.Done():
			}
		}()
		err = runFleet(lctx, d)
		cancel()
		_ = lease.Release(context.WithoutCancel(ctx))
		if err != nil || ctx.Err() != nil {
			return err
		}
	}
}

// runFleet runs the bots until ctx is done.
func runFleet(ctx context.Context, d deps) error {
	mg := manage.New(d.store, d.api, d.agent, d.log)
	rp := repos.New(d.store, d.github, d.agent, d.log)
	fcfg := fleet.Config{
		Store: d.store, Agent: d.agent, NewChat: d.newChat, Sessions: mg.SessionSpec, Logger: d.log,
		Repos: func(id string) bot.Repos { return rp.ForBot(id) },
	}
	if d.fleet != nil {
		d.fleet(&fcfg)
	}
	fl, err := fleet.New(fcfg)
	if err != nil {
		return err
	}
	return fl.Run(ctx)
}

// serveAdmin serves the admin UI and API on d.listener until ctx is done.
func serveAdmin(ctx context.Context, d deps) error {
	mg := manage.New(d.store, d.api, d.agent, d.log)
	rp := repos.New(d.store, d.github, d.agent, d.log)
	ui, ok := web.UI()
	if !ok {
		d.log.WarnContext(ctx, "sibot: built without the admin UI; build web/ first (npm ci && npm run build) to get it")
		ui = nil
	}
	srv := &http.Server{
		Handler: admin.New(admin.Config{
			Store: d.store, Manage: mg, Repos: rp, Agent: d.agent, NewChat: d.newChat, UI: ui, Logger: d.log,
		}),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       time.Minute,
		// Listing bots asks the API about each of them; deleting a running
		// one waits for it to stop.
		WriteTimeout: 2 * time.Minute,
		IdleTimeout:  2 * time.Minute,
	}
	srvDone := make(chan error, 1)
	go func() { srvDone <- srv.Serve(d.listener) }()
	d.log.InfoContext(ctx, "sibot: admin UI", "url", "http://"+d.listener.Addr().String())

	var srvErr error
	select {
	case <-ctx.Done():
	case srvErr = <-srvDone:
	}
	sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	_ = srv.Shutdown(sctx)
	if srvErr != nil && !errors.Is(srvErr, http.ErrServerClosed) {
		return fmt.Errorf("admin server: %w", srvErr)
	}
	return nil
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
