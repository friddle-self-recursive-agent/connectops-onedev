// smoke: 真实只读冒烟（probe / issue-list / repo-list / issue-display）。
package main

import (
	"context"
	"fmt"
	"os"

	onedev "github.com/friddle-self-recursive-agent/connectops-onedev/onedev"
)

func main() {
	c := onedev.New(onedev.Config{Project: "agent/core_system_workservice"})
	if err := c.Probe(context.Background()); err != nil {
		fmt.Println("PROBE-FAIL:", err)
		os.Exit(1)
	}
	fmt.Println("PROBE-OK")
	out, err := c.Invoke(context.Background(), "repo-list", []byte(`{"count":3}`))
	fmt.Println("REPO-LIST:", onedev.Version, err, trunc(string(out), 300))
	out, err = c.Invoke(context.Background(), "issue-display", []byte(`{"count":3}`))
	fmt.Println("ISSUE-DISPLAY:", err, trunc(string(out), 400))
	out, err = c.Invoke(context.Background(), "repo-clone-url", []byte(`{"projectId":264}`))
	fmt.Println("CLONE-URL:", err, trunc(string(out), 200))
}

func trunc(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
