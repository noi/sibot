// sibot は Slack から Claude Managed Agents と会話するボット。
//
//	sibot run        ボットを起動する（先に provision が必要）
//	sibot provision  agents/ と environments/ の定義からエージェントと環境を作成・更新する
package main

import (
	"errors"
	"fmt"
	"os"
)

const usage = `usage: sibot <command>

commands:
  run        ボットを起動する（先に sibot provision を実行しておく）
  provision  エージェントと環境を作成・更新する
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
