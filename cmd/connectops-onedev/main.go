// Command connectops-onedev —— OneDev ops 独立 CLI 入口（2026-12-19 用户令
// 「改造使用 cli 命令」）：主仓零 Go 依赖，经 ConnectorOps CLI 通路调用。
//
// 协议（对齐 core_system_workservice cmd/cored/connector_questions.go:128）：
//
//	echo '{"op":"issue-list","payload":{...},"config":{...}}' | connectops-onedev issue-list --payload-file -
//	connectops-onedev --op issue-list --params '{"count":3}'        # gh-ops 同构 flag 通道
//
// stdin 信封：op=op 名（argv 优先，缺则从 stdin 取）；payload=op 参数 JSON；
// config=可选 Config（mode/project/tokenEnv/baseUrl/host/gitUser/timeout），缺省走
// onedev.Config normalize。stdout 输出 Invoke 的原始 JSON 回执（主仓通路期望 JSON）。
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	onedev "github.com/friddle-self-recursive-agent/connectops-onedev/onedev"
)

type envelope struct {
	Op      string          `json:"op"`
	Payload json.RawMessage `json:"payload"`
	Config  json.RawMessage `json:"config"`
}

func main() {
	var (
		opFlag       = flag.String("op", "", "op 名（必填，或 argv 首位）")
		paramsFlag   = flag.String("params", "{}", "op params JSON（flag 通道）")
		payloadFile  = flag.String("payload-file", "", "'-'=从 stdin 读信封；路径=从文件读")
		modeFlag     = flag.String("mode", "http", "通道（http，onedev 无通用 CLI）")
		projectFlag  = flag.String("project", "", "缺省项目路径")
		tokenEnvFlag = flag.String("token-env", "", "token 环境变量名（缺省 ONEDEV_TOKEN）")
	)
	flag.Parse()

	args := flag.Args()
	op := strings.TrimSpace(*opFlag)
	if op == "" && len(args) > 0 && args[0] != "--payload-file" {
		op = args[0]
	}

	var env envelope
	if *payloadFile == "-" {
		raw, err := io.ReadAll(io.LimitReader(os.Stdin, 1<<20))
		if err != nil {
			fatal("读 stdin 失败: %v", err)
		}
		if err := json.Unmarshal(raw, &env); err != nil {
			fatal("stdin 信封不可解析: %v", err)
		}
	} else if *payloadFile != "" {
		raw, err := os.ReadFile(*payloadFile)
		if err != nil {
			fatal("读 payload 文件失败: %v", err)
		}
		if err := json.Unmarshal(raw, &env); err != nil {
			fatal("payload 文件不可解析: %v", err)
		}
	} else {
		env.Payload = json.RawMessage(*paramsFlag)
	}
	if op == "" {
		op = strings.TrimSpace(env.Op)
	}
	if op == "" {
		fatal("op 必填（argv 首位 / --op / stdin.op）")
	}

	cfg := onedev.Config{Mode: *modeFlag, Project: *projectFlag, TokenEnv: *tokenEnvFlag}
	if len(env.Config) > 0 {
		if err := json.Unmarshal(env.Config, &cfg); err != nil {
			fatal("config 不可解析: %v", err)
		}
	}

	params := env.Payload
	if len(params) == 0 {
		params = json.RawMessage("{}")
	}
	c := onedev.New(cfg)
	out, err := c.Invoke(context.Background(), op, params)
	if err != nil {
		fatal("%s: %v", op, err)
	}
	// 主仓通路期望 stdout 为单个 JSON 回执——原样透传（Invoke 已产 JSON）。
	var pretty any
	if json.Unmarshal(out, &pretty) == nil {
		_ = json.NewEncoder(os.Stdout).Encode(pretty)
	} else {
		_, _ = os.Stdout.Write(bytes.TrimSpace(out))
	}
}

func fatal(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "connectops-onedev: "+format+"\n", args...)
	os.Exit(1)
}
