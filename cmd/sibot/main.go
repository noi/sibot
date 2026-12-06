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
	"net/url"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/noi/sibot/internal/admin"
	"github.com/noi/sibot/internal/bot"
	"github.com/noi/sibot/internal/client/agent"
	"github.com/noi/sibot/internal/client/agent/claude"
	"github.com/noi/sibot/internal/client/chat"
	"github.com/noi/sibot/internal/client/chat/slack"
	"github.com/noi/sibot/internal/client/gcp"
	"github.com/noi/sibot/internal/client/repo"
	"github.com/noi/sibot/internal/client/repo/github"
	"github.com/noi/sibot/internal/fleet"
	"github.com/noi/sibot/internal/gcpaccess"
	"github.com/noi/sibot/internal/iap"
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
  -slack-addr addr  where Slack's Events API requests are taken (run, bot;
                    http transport only), at /slack/events
                    (SIBOT_SLACK_ADDR, default 127.0.0.1:8485)

environment:
  ANTHROPIC_API_KEY      the Claude API key. Without it the SDK looks for a
                         profile, or workload identity federation:
                         ANTHROPIC_FEDERATION_RULE_ID, ANTHROPIC_ORGANIZATION_ID,
                         ANTHROPIC_IDENTITY_TOKEN_FILE (or _TOKEN), and
                         optionally ANTHROPIC_SERVICE_ACCOUNT_ID and
                         ANTHROPIC_WORKSPACE_ID. On Cloud Run the identity token
                         comes from the metadata server when no token is given
                         (audience https://api.anthropic.com, or
                         SIBOT_ANTHROPIC_AUDIENCE)
  K_SERVICE, PORT        set by Cloud Run: a service then listens on $PORT on
                         every interface; -admin-addr and -slack-addr don't
                         apply
  SIBOT_IAP_AUDIENCE     required by admin on Cloud Run: the audience of IAP's
                         assertion, /projects/<number>/locations/<region>/
                         services/<service>
  SIBOT_GITHUB_API_URL   GitHub's API (default https://api.github.com; for
                         GitHub Enterprise Server, https://host/api/v3)
  SIBOT_MASTER_KEY_FILE  required, or SIBOT_MASTER_KEY, or
                         SIBOT_MASTER_KEY_SECRET (exactly one): the key that
                         seals the Slack tokens in the database; see keygen.
                         SIBOT_MASTER_KEY_SECRET names a Secret Manager secret
                         version (projects/<project>/secrets/<secret>/versions/
                         latest), read with Application Default Credentials
  SIBOT_SLACK_TRANSPORT  how bots get Slack's events: socket (Socket Mode,
                         the default) or http (the Events API, which needs a
                         public HTTPS URL)
  SIBOT_PUBLIC_URL       with http, the bot service's public base URL (e.g.
                         https://sibot-bot-xyz.a.run.app): the admin UI puts
                         <url>/slack/events in each app's manifest
  SIBOT_BOT_SERVICE_ACCOUNT
                         the email of the service account the bot service
                         runs as, for the gcloud commands the admin UI shows
                         (set on Cloud Run; locally the commands name you)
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
	defaultSlackAddr = "127.0.0.1:8485"
)

type runFlags struct {
	db, adminAddr string
	// slackAddr is set for a process that takes Slack's HTTP requests.
	slackAddr string
	transport admin.SlackTransport
	// publicURL is the bot service's, for the manifest (http only).
	publicURL string
	// iapAudience is set on Cloud Run, for the admin service: requests must
	// carry IAP's assertion for it.
	iapAudience string
}

// parseFlags reads the flags of cmd (run, bot or admin).
//
// On Cloud Run (K_SERVICE is set) a service listens on $PORT on every
// interface instead: the admin service behind IAP, the bot service with
// Slack's endpoint and a health check only. run isn't for Cloud Run.
func parseFlags(cmd string, args []string, getenv func(string) string) (runFlags, error) {
	cloudRun := getenv("K_SERVICE") != ""
	f := runFlags{db: or(getenv("SIBOT_DB"), defaultDB)}
	fs := flag.NewFlagSet(cmd, flag.ContinueOnError)
	fs.StringVar(&f.db, "db", f.db, "database: a SQLite path, sqlite:///path or firestore://<project>[/<database>]")
	if cloudRun {
		if cmd == "run" {
			return runFlags{}, errors.New(`on Cloud Run, run "sibot bot" and "sibot admin" as two services, not "sibot run"`)
		}
		port := getenv("PORT")
		if port == "" {
			return runFlags{}, errors.New("on Cloud Run (K_SERVICE is set) but PORT isn't")
		}
		if cmd == "admin" {
			f.adminAddr = ":" + port
			if f.iapAudience = getenv("SIBOT_IAP_AUDIENCE"); f.iapAudience == "" {
				return runFlags{}, errors.New("SIBOT_IAP_AUDIENCE is required on Cloud Run: /projects/<number>/locations/<region>/services/<service>, the admin service behind IAP")
			}
		} else {
			f.slackAddr = ":" + port
		}
	} else if cmd != "bot" {
		f.adminAddr = or(getenv("SIBOT_ADMIN_ADDR"), defaultAdminAddr)
		fs.StringVar(&f.adminAddr, "admin-addr", f.adminAddr, "admin UI address (loopback only)")
	}
	f.transport = admin.SlackTransport(or(getenv("SIBOT_SLACK_TRANSPORT"), string(admin.SocketMode)))
	if f.transport != admin.SocketMode && f.transport != admin.HTTPEvents {
		return runFlags{}, fmt.Errorf("SIBOT_SLACK_TRANSPORT %q: want socket or http", f.transport)
	}
	if f.transport == admin.HTTPEvents && cmd != "admin" && !cloudRun {
		f.slackAddr = or(getenv("SIBOT_SLACK_ADDR"), defaultSlackAddr)
		fs.StringVar(&f.slackAddr, "slack-addr", f.slackAddr, "where Slack's Events API requests are taken")
	}
	if err := fs.Parse(args); err != nil {
		return runFlags{}, err
	}
	if fs.NArg() > 0 {
		return runFlags{}, fmt.Errorf("%s: unexpected argument %q", cmd, fs.Arg(0))
	}
	if f.transport == admin.HTTPEvents && cmd != "bot" {
		u, err := checkPublicURL(getenv("SIBOT_PUBLIC_URL"))
		if err != nil {
			return runFlags{}, err
		}
		f.publicURL = u
	}
	if f.adminAddr != "" && !cloudRun {
		return f, admin.CheckAddr(f.adminAddr)
	}
	return f, nil
}

// checkPublicURL accepts an https URL, which is all Slack sends events to,
// and drops a trailing slash. Empty is allowed: the admin UI then says the
// manifest can't name the request URL.
func checkPublicURL(raw string) (string, error) {
	if raw == "" {
		return "", nil
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.RawQuery != "" || u.Fragment != "" {
		return "", fmt.Errorf("SIBOT_PUBLIC_URL %q: want https://host, the bot service's public URL", raw)
	}
	return strings.TrimSuffix(u.String(), "/"), nil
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
	key, err := secret.Load(ctx, getenv, gcp.SecretManager{}.AccessSecretVersion)
	if err != nil {
		return err
	}
	log := slog.Default()
	ccfg, err := claudeConfig(getenv)
	if err != nil {
		return err
	}
	// run refuses a database another sibot runs the bots on, as it always
	// has; bot waits for its turn.
	st, err := backend.Open(ctx, f.db, backend.Options{Key: key, Exclusive: cmd == "run", Logger: log})
	if err != nil {
		return err
	}
	defer func() { _ = st.Close() }()
	cl := claude.New(ccfg)
	gh := github.New(github.Config{BaseURL: getenv("SIBOT_GITHUB_API_URL")})
	d := deps{store: st, api: cl, agent: cl, github: gh, log: log}
	if cmd != "admin" {
		d.gcpMint = gcp.Impersonator{Source: gcp.DefaultTokenSource(getenv)}
	}
	if sa := getenv("SIBOT_BOT_SERVICE_ACCOUNT"); sa != "" {
		d.botPrincipal = "serviceAccount:" + sa
	}
	d.slackSetup = admin.SlackSetup{Transport: f.transport}
	if f.publicURL != "" {
		d.slackSetup.EventsURL = f.publicURL + slack.EventsPath
	}
	var events *slack.Events
	if f.transport == admin.HTTPEvents {
		events = slack.NewEvents(log)
		d.slackEvents = events
	}
	d.newChat = slackClient(log, events)
	if f.iapAudience != "" {
		if d.iap, err = iap.New(iap.Config{Audience: f.iapAudience}); err != nil {
			return err
		}
	}

	var lease store.Lease
	if cmd == "run" {
		if lease, err = st.AcquireLease(ctx); err != nil {
			return err
		}
		defer func() { _ = lease.Release(context.WithoutCancel(ctx)) }()
	}
	var listeners []net.Listener
	defer func() {
		for _, ln := range listeners {
			_ = ln.Close()
		}
	}()
	listen := func(addr string) (net.Listener, error) {
		ln, err := net.Listen("tcp", addr)
		if err == nil {
			listeners = append(listeners, ln)
		}
		return ln, err
	}
	if f.adminAddr != "" {
		if d.listener, err = listen(f.adminAddr); err != nil {
			return err
		}
	}
	if f.slackAddr != "" {
		if d.slackListener, err = listen(f.slackAddr); err != nil {
			return err
		}
	}

	switch cmd {
	case "bot":
		return runBots(ctx, d)
	case "admin":
		return serveAdmin(ctx, d)
	}
	return serve(ctx, d, lease)
}

// anthropicAudience is what Anthropic's workload identity federation expects
// a Google identity token to be issued for.
const anthropicAudience = "https://api.anthropic.com"

// claudeConfig leaves the Claude API's credentials to the SDK (an API key,
// a profile, or federation with an identity token file), except on Cloud
// Run with a federation rule and no other credential: there the identity
// token comes from the metadata server, fresh for each exchange.
func claudeConfig(getenv func(string) string) (claude.Config, error) {
	if getenv("K_SERVICE") == "" || getenv("ANTHROPIC_FEDERATION_RULE_ID") == "" ||
		getenv("ANTHROPIC_API_KEY") != "" || getenv("ANTHROPIC_AUTH_TOKEN") != "" || getenv("ANTHROPIC_PROFILE") != "" ||
		getenv("ANTHROPIC_IDENTITY_TOKEN_FILE") != "" || getenv("ANTHROPIC_IDENTITY_TOKEN") != "" {
		return claude.Config{}, nil
	}
	if getenv("ANTHROPIC_ORGANIZATION_ID") == "" {
		return claude.Config{}, errors.New("ANTHROPIC_FEDERATION_RULE_ID is set but ANTHROPIC_ORGANIZATION_ID isn't")
	}
	md := gcp.Metadata{Host: getenv("GCE_METADATA_HOST")}
	return claude.Config{Federation: &claude.Federation{
		IdentityToken: func(ctx context.Context) (string, error) {
			return md.IdentityToken(ctx, or(getenv("SIBOT_ANTHROPIC_AUDIENCE"), anthropicAudience))
		},
		RuleID:           getenv("ANTHROPIC_FEDERATION_RULE_ID"),
		OrganizationID:   getenv("ANTHROPIC_ORGANIZATION_ID"),
		ServiceAccountID: getenv("ANTHROPIC_SERVICE_ACCOUNT_ID"),
		WorkspaceID:      getenv("ANTHROPIC_WORKSPACE_ID"),
	}}, nil
}

// slackClient makes a Slack client for a bot's tokens: over Socket Mode, or
// over HTTP through events when it is set.
func slackClient(log *slog.Logger, events *slack.Events) func(store.SlackTokens) (chat.Client, error) {
	return func(t store.SlackTokens) (chat.Client, error) {
		return slack.New(slack.Config{BotToken: t.BotToken, AppToken: t.AppToken, SigningSecret: t.SigningSecret, Events: events, Logger: log})
	}
}

type deps struct {
	store    store.Store
	api      manage.API
	agent    agent.Client
	github   repo.Client
	newChat  func(store.SlackTokens) (chat.Client, error)
	listener net.Listener
	// slackEvents takes Slack's Events API requests on slackListener (http
	// transport only).
	slackEvents   *slack.Events
	slackListener net.Listener
	slackSetup    admin.SlackSetup
	// iap is set on Cloud Run: the admin service is reached through it.
	iap *iap.Verifier
	// botPrincipal is the IAM member the bot service runs as, when known.
	botPrincipal string
	// gcpMint mints the bots' Google Cloud tokens; only the process that
	// runs the bots has one.
	gcpMint gcpaccess.Minter
	log     *slog.Logger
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
	slackDone := make(chan error, 1)
	go func() { slackDone <- serveSlack(ctx, d) }()
	err := serveAdmin(ctx, d)
	cancel()
	if serr := <-slackDone; err == nil {
		err = serr
	}
	if ferr := <-fleetDone; err == nil {
		err = ferr
	}
	return err
}

// runBots runs the fleet whenever this process holds the lease, until ctx is
// done. Another process holding it (the previous revision, during a
// deploy) is waited out.
func runBots(ctx context.Context, d deps) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	slackDone := make(chan error, 1)
	go func() { slackDone <- serveSlack(ctx, d) }()
	err := runBotsUnderLease(ctx, d)
	cancel()
	if serr := <-slackDone; err == nil {
		err = serr
	}
	return err
}

func runBotsUnderLease(ctx context.Context, d deps) error {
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
	if d.gcpMint != nil {
		rt := gcpaccess.NewRuntime(d.store, d.api, d.gcpMint, d.log)
		fcfg.GCP = func(id string) bot.GCP { return rt.ForBot(id) }
		// The admin service asks for checks through the store; whoever
		// runs the bots answers them, since only it mints tokens.
		chk := &gcpaccess.Checker{Store: d.store, Mint: d.gcpMint, Test: gcp.ResourceManager{}, Logger: d.log}
		cctx, stop := context.WithCancel(ctx)
		done := make(chan struct{})
		go func() {
			defer close(done)
			chk.Run(cctx, d.store)
		}()
		defer func() {
			stop()
			<-done
		}()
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
			Slack: d.slackSetup, IAP: d.iap, BotPrincipal: d.botPrincipal,
		}),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       time.Minute,
		// Listing bots asks the API about each of them; deleting a running
		// one waits for it to stop.
		WriteTimeout: 2 * time.Minute,
		IdleTimeout:  2 * time.Minute,
	}
	d.log.InfoContext(ctx, "sibot: admin UI", "url", "http://"+d.listener.Addr().String())
	return serveHTTP(ctx, "admin server", srv, d.listener)
}

// serveSlack serves the bot service's HTTP side on d.slackListener until ctx
// is done: Slack's Events API requests (http transport) and a health check,
// nothing else. It returns at once without a listener (Socket Mode, not on
// Cloud Run). The listener is its own, apart from the admin's.
func serveSlack(ctx context.Context, d deps) error {
	if d.slackListener == nil {
		return nil
	}
	mux := http.NewServeMux()
	if d.slackEvents != nil {
		mux.Handle("POST "+slack.EventsPath, d.slackEvents)
	}
	// Cloud Run reserves some paths ending in z, such as /healthz.
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = io.WriteString(w, "ok\n")
	})
	srv := &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       2 * time.Minute,
	}
	d.log.InfoContext(ctx, "sibot: bot service HTTP", "addr", d.slackListener.Addr().String(), "slack_events", d.slackEvents != nil)
	return serveHTTP(ctx, "bot service HTTP server", srv, d.slackListener)
}

// serveHTTP serves on ln until ctx is done, then shuts srv down.
func serveHTTP(ctx context.Context, name string, srv *http.Server, ln net.Listener) error {
	srvDone := make(chan error, 1)
	go func() { srvDone <- srv.Serve(ln) }()
	var srvErr error
	select {
	case <-ctx.Done():
	case srvErr = <-srvDone:
	}
	sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	_ = srv.Shutdown(sctx)
	if srvErr != nil && !errors.Is(srvErr, http.ErrServerClosed) {
		return fmt.Errorf("%s: %w", name, srvErr)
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
