// Command tool is what deploy/setup.sh and deploy/deploy.sh can't easily do
// in shell: read OpenTofu's JSON, and set up Anthropic workload identity
// federation through the Admin API. It isn't part of sibot.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
)

const usage = `usage: tool <command> [arguments]

  plan <plan.json>    classify a plan (tofu show -json) as none, image or other
  output <name>       print an output of tofu output -json (stdin); nothing if unset
  subjects            print "<service> <sub> <email>" per service from tofu output -json (stdin)
  anthropic org       print the Anthropic organization's ID
  anthropic workspaces
                      list the organization's workspaces, one "<id> <name>" per line
  anthropic wif -project <id> -workspace <id> [-service-account <id>]
                      make or reuse the issuer, service account and the two rules
                      for the services in tofu output -json (stdin); print KEY=value

The anthropic commands get an org:admin token from
ant auth print-credentials --profile <profile> --access-token. They exit with
status 3 when there is none or the API rejects it (sign in again), and 4 when
the organization can't use the Admin API (an individual account, or no admin
role).
`

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	err := run(ctx, os.Args[1:], os.Stdin, os.Stdout, os.Stderr)
	stop()
	if err != nil {
		fmt.Fprintln(os.Stderr, "tool:", err)
		var u unauthorizedError
		var na unavailableError
		switch {
		case errors.As(err, &u):
			os.Exit(3)
		case errors.As(err, &na):
			os.Exit(4)
		}
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		_, _ = fmt.Fprint(stderr, usage)
		return errors.New("no command")
	}
	switch args[0] {
	case "plan":
		if len(args) != 2 {
			return errors.New("usage: tool plan <plan.json>")
		}
		f, err := os.Open(args[1])
		if err != nil {
			return err
		}
		defer f.Close() //nolint:errcheck // read only
		kind, reasons, err := classifyPlan(f)
		if err != nil {
			return err
		}
		for _, r := range reasons {
			_, _ = fmt.Fprintln(stderr, r)
		}
		_, err = fmt.Fprintln(stdout, kind)
		return err
	case "output":
		if len(args) != 2 {
			return errors.New("usage: tool output <name> < outputs.json")
		}
		v, err := readOutput(stdin, args[1])
		if err != nil {
			return err
		}
		if v != "" {
			_, err = fmt.Fprintln(stdout, v)
		}
		return err
	case "subjects":
		subjects, err := readSubjects(stdin)
		if err != nil {
			return err
		}
		for _, svc := range services {
			if _, err := fmt.Fprintf(stdout, "%s %s %s\n", svc, subjects[svc].Sub, subjects[svc].Email); err != nil {
				return err
			}
		}
		return nil
	case "anthropic":
		return runAnthropic(ctx, args[1:], stdin, stdout, stderr)
	default:
		_, _ = fmt.Fprint(stderr, usage)
		return fmt.Errorf("unknown command %q", args[0])
	}
}
