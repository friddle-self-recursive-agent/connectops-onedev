package onedev

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
)

func newTestConnector(t *testing.T, cfg Config) *Connector {
	t.Helper()
	if cfg.BaseURL == "" {
		cfg.BaseURL = "https://onedev.example/~api"
	}
	return New(cfg)
}

// route 断言：issue-* 词形（query 组装/reference 词形/state 缺省）。
func TestRouteIssueOps(t *testing.T) {
	c := newTestConnector(t, Config{Project: "agent/demo"})
	r, err := c.route("issue-list", odParams{State: "Open"})
	if err != nil {
		t.Fatalf("issue-list route: %v", err)
	}
	if r.method != "GET" || r.path != "/issues" {
		t.Fatalf("issue-list: %s %s", r.method, r.path)
	}
	if enc := r.query.encode(); !strings.Contains(enc, "count=20") || !strings.Contains(enc, `query=State+is+%22Open%22`) {
		t.Fatalf("issue-list query: %s", enc)
	}
	r, err = c.route("issue-comment", odParams{Project: "agent/demo", Number: 3, Body: "hi"})
	if err != nil {
		t.Fatalf("issue-comment route: %v", err)
	}
	if r.path != "/add-issue-comment" || r.rawText != "hi" {
		t.Fatalf("issue-comment: %s raw=%q", r.path, r.rawText)
	}
	if enc := r.query.encode(); !strings.Contains(enc, "reference=%233") || !strings.Contains(enc, "currentProject=agent%2Fdemo") {
		t.Fatalf("issue-comment query: %s", enc)
	}
	r, err = c.route("issue-close", odParams{Project: "agent/demo", Number: 3})
	if err != nil {
		t.Fatalf("issue-close route: %v", err)
	}
	if r.path != "/change-issue-state" {
		t.Fatalf("issue-close path: %s", r.path)
	}
	b, _ := json.Marshal(r.body)
	if !strings.Contains(string(b), `"state":"Closed"`) {
		t.Fatalf("issue-close body: %s", b)
	}
}

// route 断言：pr-* 词形（merge body=text message；approve 无 body）。
func TestRoutePrOps(t *testing.T) {
	c := newTestConnector(t, Config{Project: "agent/demo"})
	r, err := c.route("pr-merge", odParams{Project: "agent/demo", Number: 7, Message: "merge msg"})
	if err != nil {
		t.Fatalf("pr-merge route: %v", err)
	}
	if r.path != "/merge-pull-request" || r.rawText != "merge msg" {
		t.Fatalf("pr-merge: %s raw=%q", r.path, r.rawText)
	}
	if enc := r.query.encode(); !strings.Contains(enc, "reference=%237") {
		t.Fatalf("pr-merge query: %s", enc)
	}
	r, err = c.route("pr-create", odParams{Project: "agent/demo", Title: "T", Body: "D", SourceBranch: "agent/fix", TargetBranch: "main"})
	if err != nil {
		t.Fatalf("pr-create route: %v", err)
	}
	if r.path != "/create-pull-request" {
		t.Fatalf("pr-create path: %s", r.path)
	}
	enc := r.query.encode()
	for _, want := range []string{"currentProject=agent%2Fdemo", "targetProject=agent%2Fdemo", "sourceProject=agent%2Fdemo"} {
		if !strings.Contains(enc, want) {
			t.Fatalf("pr-create query missing %s: %s", want, enc)
		}
	}
}

// route 断言：缺 project/number=显式失败（不猜）。
func TestRouteExplicitFailures(t *testing.T) {
	c := newTestConnector(t, Config{})
	if _, err := c.route("issue-list", odParams{}); err == nil || !strings.Contains(err.Error(), "缺 project") {
		t.Fatalf("issue-list no project: %v", err)
	}
	if _, err := c.route("issue-comment", odParams{Project: "p"}); err == nil {
		t.Fatalf("issue-comment no number: expected error")
	}
	if _, err := c.route("pr-merge", odParams{Project: "p"}); err == nil {
		t.Fatalf("pr-merge no number: expected error")
	}
	if _, err := c.route("repo-branches", odParams{Project: "p"}); err == nil || !strings.Contains(err.Error(), "projectId") {
		t.Fatalf("repo-branches no id: %v", err)
	}
}

// Invoke 断言：repo-* 前置分派 + op 白名单 + cli 模式显式拒绝。
func TestInvokeDispatch(t *testing.T) {
	c := newTestConnector(t, Config{})
	if _, err := c.Invoke(context.Background(), "not-an-op", nil); err == nil || !strings.Contains(err.Error(), "不在") {
		t.Fatalf("op whitelist: %v", err)
	}
	if _, err := c.Invoke(context.Background(), "repo-clone", nil); err == nil || !strings.Contains(err.Error(), "缺 project") {
		t.Fatalf("repo-clone dispatch: %v", err)
	}
	cc := newTestConnector(t, Config{Mode: "cli"})
	if _, err := cc.Invoke(context.Background(), "issue-list", []byte(`{"project":"p"}`)); err == nil || !strings.Contains(err.Error(), "http") {
		t.Fatalf("cli mode reject: %v", err)
	}
}

// gitAuthEnv 断言：token 引用式取值 + GIT_CONFIG 注入词形（token 不进 argv/URL 的机制面）。
func TestGitAuthEnv(t *testing.T) {
	t.Setenv("ONEDEV_TOKEN", "tok123")
	cfg := Config{TokenEnv: "ONEDEV_TOKEN", GitUser: "friddle"}
	env, err := gitAuthEnv(cfg)
	if err != nil {
		t.Fatalf("gitAuthEnv: %v", err)
	}
	var kv = map[string]string{}
	for _, e := range env {
		parts := strings.SplitN(e, "=", 2)
		kv[parts[0]] = parts[1]
	}
	if kv["GIT_CONFIG_COUNT"] != "1" || kv["GIT_CONFIG_KEY_0"] != "http.extraHeader" {
		t.Fatalf("env shape: %v", kv)
	}
	if !strings.HasPrefix(kv["GIT_CONFIG_VALUE_0"], "Authorization: Basic ") {
		t.Fatalf("header: %v", kv)
	}
	if strings.Contains(kv["GIT_CONFIG_VALUE_0"], "\n") {
		t.Fatalf("header must be single line: %v", kv)
	}
	os.Unsetenv("ONEDEV_TOKEN")
	if _, err := gitAuthEnv(cfg); err == nil || !strings.Contains(err.Error(), "ONEDEV_TOKEN") {
		t.Fatalf("missing token: %v", err)
	}
}

// basicAuth 断言（RFC 4648 已知向量）。
func TestBasicAuth(t *testing.T) {
	if got := basicAuth("friddle", "tok123"); got != "ZnJpZGRsZTp0b2sxMjM=" {
		t.Fatalf("basicAuth: %s", got)
	}
	if got := basicAuth("user", "pa"); got != "dXNlcjpwYQ==" {
		t.Fatalf("basicAuth pad: %s", got)
	}
}

// issueDisplay 断言：单条/数组两态投影到 gh-issue 规范化词形（缺字段=零值，不编造）。
func TestIssueDisplay(t *testing.T) {
	single := []byte(`{"id":9,"number":1,"title":"T1","state":"Closed","description":"D1","submitDate":"2026-12-15T14:53:38.598+00:00"}`)
	out, err := issueDisplay(single)
	if err != nil {
		t.Fatalf("single: %v", err)
	}
	var d ghDisplay
	if err := json.Unmarshal(out, &d); err != nil {
		t.Fatalf("single parse: %v", err)
	}
	if d.Number != 1 || d.Title != "T1" || d.State != "Closed" || d.Body != "D1" {
		t.Fatalf("single fields: %+v", d)
	}
	if d.Labels == nil || len(d.Labels) != 0 {
		t.Fatalf("labels must be empty array: %+v", d.Labels)
	}
	arr := []byte(`[{"id":9,"number":1,"title":"a","state":"Open","description":"","submitDate":"2026-12-15T10:00:00Z"},{"id":8,"number":2,"title":"b","state":"Closed","description":"","submitDate":"2026-12-16T10:00:00Z"}]`)
	out, err = issueDisplay(arr)
	if err != nil {
		t.Fatalf("array: %v", err)
	}
	var ds []ghDisplay
	if err := json.Unmarshal(out, &ds); err != nil {
		t.Fatalf("array parse: %v", err)
	}
	if len(ds) != 2 || ds[0].Number != 2 {
		t.Fatalf("array sort desc by updatedAt: %+v", ds)
	}
}

// 缺省填平断言：mode/baseUrl/host/tokenEnv/timeout。
func TestNormalize(t *testing.T) {
	cfg := Config{}
	normalize(&cfg)
	if cfg.Mode != "http" || cfg.BaseURL != "https://git.service.code27.cn/~api" ||
		cfg.Host != "https://git.service.code27.cn" || cfg.TokenEnv != "ONEDEV_TOKEN" ||
		cfg.Timeout != defaultTimeout || cfg.GitUser != "friddle" {
		t.Fatalf("normalize defaults: %+v", cfg)
	}
	low := Config{Timeout: 2}
	normalize(&low)
	if low.Timeout != minTimeout {
		t.Fatalf("timeout floor: %d", low.Timeout)
	}
}

// ApplyConfig + ConfigSnapshot 往返。
func TestApplyConfigSnapshot(t *testing.T) {
	c := newTestConnector(t, Config{})
	if err := c.ApplyConfig([]byte(`{"project":"agent/x","timeout":12}`)); err != nil {
		t.Fatalf("ApplyConfig: %v", err)
	}
	snap := c.ConfigSnapshot()
	if snap["project"] != "agent/x" || snap["timeout"] != 12 {
		t.Fatalf("snapshot: %v", snap)
	}
	if err := c.ApplyConfig([]byte(`{bad`)); err == nil {
		t.Fatalf("bad config: expected error")
	}
}

// route 断言：repo-commits / repo-branches / repo-clone-url 词形（数字 id 前缀路径）。
func TestRouteRepoOps(t *testing.T) {
	c := newTestConnector(t, Config{})
	r, err := c.route("repo-commits", odParams{ProjectID: 264, Count: 5})
	if err != nil {
		t.Fatalf("repo-commits route: %v", err)
	}
	if r.path != "/projects/264/commits" || !strings.Contains(r.query.encode(), "count=5") {
		t.Fatalf("repo-commits: %s %s", r.path, r.query.encode())
	}
	r, err = c.route("repo-clone-url", odParams{ProjectID: 264})
	if err != nil || r.path != "/projects/264/clone-url" {
		t.Fatalf("repo-clone-url: %v %s", err, r.path)
	}
	r, err = c.route("repo-create", odParams{Project: "agent/new", Body: "desc"})
	if err != nil || r.method != "POST" || r.path != "/projects" {
		t.Fatalf("repo-create: %v %s %s", err, r.method, r.path)
	}
	b, _ := json.Marshal(r.body)
	if !strings.Contains(string(b), `"codeAnalysisSetting":{}`) || !strings.Contains(string(b), `"gitPackConfig":{}`) {
		t.Fatalf("repo-create body must carry empty settings (OneDev bean validation): %s", b)
	}
}

// repoURL 词形。
func TestRepoURL(t *testing.T) {
	cfg := Config{Host: "https://git.service.code27.cn/"}
	if got := repoURL(cfg, "agent/core_system_workservice"); got != "https://git.service.code27.cn/agent/core_system_workservice.git" {
		t.Fatalf("repoURL: %s", got)
	}
}
