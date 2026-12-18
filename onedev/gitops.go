// gitops.go —— git 域 op：repo-clone / repo-push（OneDev 仓的本机检出与推送）。
//
// 与 gh repo-push 同构的本机检出语义；差异点：OneDev 主机无宿主登录态——token 引用式
// 取值（env:ONEDEV_TOKEN）后经 GIT_CONFIG_COUNT/KEY/VALUE 环境变量注入
// http.extraHeader basic 认证（不进 argv、不进 URL——ps 面零 token 泄漏；子进程 env
// 继承由 exec 注入，父进程环境不落）。
//
// repo-clone：params.project（仓库路径）+ params.dir（目标目录）→ git clone；
// params.branch 可选（检出分支，缺省 default branch）。dir 已存在且为检出=fetch 复用。
//
// repo-push：params.dir 内 fetch --prune → 收集「branchPrefix ∧ 未并入基线」本地修复分支
// → 逐支 --no-ff 并入基线（冲突=中止整批显式失败）→ push 基线 → 清理已并分支。
// push 凭据=检出自身的 remote 配置（部署侧既有登录态/GIT_CONFIG 注入面），
// 本 op 零 token 组装进 argv/URL（词形与 connectops-gh gh/repopush.go 同源——2026-12-17 对齐）。
package onedev

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"strings"
)

// 缺省词形（与 gh repo-push 同源）。
const (
	defaultBranchPrefix = "agent/"
	defaultBaseBranch   = "main"
	defaultRemote       = "origin"
)

// queryEscape query 参数转义。
func queryEscape(s string) string { return url.QueryEscape(s) }

// gitRun 一次 git 子进程（dir 为工作目录；env 注入认证配置——失败带 stderr 人读面）。
func gitRun(ctx context.Context, dir string, env []string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	if len(env) > 0 {
		cmd.Env = append(os.Environ(), env...)
	}
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	if err := cmd.Run(); err != nil {
		return out.String(), fmt.Errorf("git %s: %w（%s）", strings.Join(args, " "), err, strings.TrimSpace(errOut.String()))
	}
	return out.String(), nil
}

// gitAuthEnv token → GIT_CONFIG_* 环境变量组（http.extraHeader basic；token 零进 argv/URL，
// 只随子进程 env 传递）。env 值缺 token=显式失败（不猜不降级）。
func gitAuthEnv(cfg Config) ([]string, error) {
	token := os.Getenv(cfg.TokenEnv)
	if token == "" {
		return nil, fmt.Errorf("git 域缺 token（env %s 未设——引用式取值；实例面=secret developer/onedev-token）", cfg.TokenEnv)
	}
	basic := basicAuth(cfg.GitUser, token)
	return []string{
		"GIT_CONFIG_COUNT=1",
		"GIT_CONFIG_KEY_0=http.extraHeader",
		"GIT_CONFIG_VALUE_0=Authorization: Basic " + basic,
	}, nil
}

// basicAuth user:token → base64（手写编码表——零额外依赖口味）。
func basicAuth(user, pass string) string {
	const table = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/"
	s := user + ":" + pass
	var b strings.Builder
	for i := 0; i < len(s); i += 3 {
		var chunk [3]byte
		n := copy(chunk[:], s[i:])
		b.WriteByte(table[chunk[0]>>2])
		b.WriteByte(table[(chunk[0]&0x03)<<4|chunk[1]>>4])
		if n > 1 {
			b.WriteByte(table[(chunk[1]&0x0f)<<2|chunk[2]>>6])
		} else {
			b.WriteByte('=')
		}
		if n > 2 {
			b.WriteByte(table[chunk[2]&0x3f])
		} else {
			b.WriteByte('=')
		}
	}
	return b.String()
}

// repoURL 仓库 git 端点（host + /<path>.git）。
func repoURL(cfg Config, project string) string {
	return strings.TrimRight(cfg.Host, "/") + "/" + strings.Trim(project, "/") + ".git"
}

// repoClone repo-clone op 执行体。
func repoClone(ctx context.Context, cfg Config, p odParams) ([]byte, error) {
	if strings.TrimSpace(p.Project) == "" {
		return nil, fmt.Errorf("repo-clone: 缺 project（仓库路径）")
	}
	if strings.TrimSpace(p.Dir) == "" {
		return nil, fmt.Errorf("repo-clone: 缺 dir（目标目录）")
	}
	authEnv, err := gitAuthEnv(cfg)
	if err != nil {
		return nil, err
	}
	if _, serr := os.Stat(p.Dir); serr == nil {
		// 已存在：是检出则 fetch 复用，否则显式失败（不覆盖任何现有内容）。
		if out, err := gitRun(ctx, p.Dir, nil, "rev-parse", "--is-inside-work-tree"); err == nil && strings.TrimSpace(out) == "true" {
			if _, ferr := gitRun(ctx, p.Dir, authEnv, "fetch", "--all", "--prune"); ferr != nil {
				return nil, fmt.Errorf("repo-clone: 检出已存在且 fetch 失败: %w", ferr)
			}
			if p.Branch != "" {
				if _, err := gitRun(ctx, p.Dir, nil, "checkout", p.Branch); err != nil {
					return nil, fmt.Errorf("repo-clone: 切分支失败: %w", err)
				}
			}
			return json.Marshal(map[string]any{"reused": p.Dir, "branch": p.Branch})
		}
		return nil, fmt.Errorf("repo-clone: %s 已存在且非工作检出（不覆盖）", p.Dir)
	}
	args := []string{"clone"}
	if p.Branch != "" {
		args = append(args, "--branch", p.Branch)
	}
	args = append(args, repoURL(cfg, p.Project), p.Dir)
	if _, err := gitRun(ctx, "", authEnv, args...); err != nil {
		return nil, fmt.Errorf("repo-clone: %w", err)
	}
	return json.Marshal(map[string]any{"cloned": p.Dir, "repo": p.Project, "branch": p.Branch})
}

// repoPush repo-push op 执行体（Invoke 前置分派——REST 双通道不适用本机检出）。
func repoPush(ctx context.Context, cfg Config, p odParams) ([]byte, error) {
	if strings.TrimSpace(p.Dir) == "" {
		return nil, fmt.Errorf("repo-push: 缺 dir（本地检出位置未声明——显式缺口不猜测）")
	}
	if p.BranchPrefix == "" {
		p.BranchPrefix = defaultBranchPrefix
	}
	if p.Branch == "" {
		p.Branch = defaultBaseBranch
	}
	if p.Remote == "" {
		p.Remote = defaultRemote
	}
	if _, err := gitRun(ctx, p.Dir, nil, "rev-parse", "--is-inside-work-tree"); err != nil {
		return nil, fmt.Errorf("repo-push: %s 非工作检出（%w）", p.Dir, err)
	}
	authEnv, err := gitAuthEnv(cfg)
	if err != nil {
		return nil, err
	}
	// fetch（凭据=检出自身 remote 配置 + GIT_CONFIG 注入面——零 argv/URL 组装）
	if _, err := gitRun(ctx, p.Dir, authEnv, "fetch", p.Remote, "--prune"); err != nil {
		return nil, fmt.Errorf("repo-push: fetch 失败: %w", err)
	}
	// 修复分支收集：本地分支 ∧ 前缀命中 ∧ 未并入基线；Only 在场=进一步收窄到本批锚定集。
	out, err := gitRun(ctx, p.Dir, nil, "branch", "--format=%(refname:short)")
	if err != nil {
		return nil, fmt.Errorf("repo-push: 分支清单失败: %w", err)
	}
	mergedOut, err := gitRun(ctx, p.Dir, nil, "branch", "--merged", p.Branch, "--format=%(refname:short)")
	if err != nil {
		return nil, fmt.Errorf("repo-push: 已并分支清单失败: %w", err)
	}
	mergedSet := map[string]bool{}
	for _, line := range strings.Split(mergedOut, "\n") {
		mergedSet[strings.TrimSpace(line)] = true
	}
	onlySet := map[string]bool{}
	for _, b := range p.Only {
		onlySet[b] = true
	}
	var toMerge []string
	for _, line := range strings.Split(out, "\n") {
		br := strings.TrimSpace(line)
		if br == "" || !strings.HasPrefix(br, p.BranchPrefix) || mergedSet[br] {
			continue
		}
		if len(onlySet) > 0 && !onlySet[br] {
			continue
		}
		toMerge = append(toMerge, br)
	}
	merged := []string{}
	for _, br := range toMerge {
		if _, err := gitRun(ctx, p.Dir, nil, "checkout", p.Branch); err != nil {
			return nil, fmt.Errorf("repo-push: 切基线失败: %w", err)
		}
		if _, err := gitRun(ctx, p.Dir, nil, "merge", "--no-ff", br, "-m",
			"Merge branch "+br+" (connectops-onedev repo-push)"); err != nil {
			return nil, fmt.Errorf("repo-push: 合并 %s 失败（冲突=中止整批显式失败——不半推不静默）: %w", br, err)
		}
		merged = append(merged, br)
	}
	if len(merged) > 0 {
		if _, err := gitRun(ctx, p.Dir, authEnv, "push", p.Remote, p.Branch); err != nil {
			return nil, fmt.Errorf("repo-push: push 基线失败: %w", err)
		}
		// 清理已并分支（push 成功后才清——失败保全）
		for _, br := range merged {
			_, _ = gitRun(ctx, p.Dir, nil, "branch", "-d", br)
		}
	}
	return json.Marshal(map[string]any{"merged": merged, "pushed": len(merged) > 0, "base": p.Branch})
}
