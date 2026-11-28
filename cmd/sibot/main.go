// Command sibot is a Slack bot that talks to Claude Managed Agents.
package main

import (
	"errors"
	"fmt"
	"os"
)

const usage = `usage: sibot <command>

commands:
  run        start the bot (run "sibot provision" first)
  provision  create or update the agent and environment from agents/ and environments/
`

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "sibot:", err)
		os.Exit(1)
	}
}

var errNotImplemented = errors.New("not implemented yet")

func run(args []string) error {
	if len(args) == 0 {
		fmt.Fprint(os.Stderr, usage)
		return errors.New("command required")
	}
	switch args[0] {
	case "run":
		return errNotImplemented
	case "provision":
		return errNotImplemented
	case "-h", "--help", "help":
		fmt.Print(usage)
		return nil
	default:
		fmt.Fprint(os.Stderr, usage)
		return fmt.Errorf("unknown command %q", args[0])
	}
}
