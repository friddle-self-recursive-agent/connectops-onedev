// Package onedev —— connectops-onedev：OneDev 工具调用域 OpsConnector（R-ENG-3 小概念仓，
// 2026-12-17 用户令「写一个 connectops-onedev 的 gh public」——与 connectops-gh 同构，
// 让 OneDev 具备 gh 同级操作面：issue / merge(PR) / commit 读面 / push / clone 等）。
//
// 定义与代码同仓（connector.md 规则 12）：objects/ 目录=WorkService/ConnectorOps/Provider
// 声明 YAML；本包=实现代码。依赖方向恒为本仓 → core_system_workservice 契约层
// （connectors.OpsConnector 五方法），反向禁止。
//
// 通道：OneDev 无通用 CLI（与 gh 不同）——只有 http 通道（OneDev REST /~api +
// accessToken basic 认证；词形经 2026-12-17 /~api/application.wadl 实测钉死）。
// config.mode=cli 为显式装配错误（不猜不降级，指回 http）。
//
// git 域 op（repo-clone / repo-push）：本机 git 子进程执行；token 引用式取值
// （env:ONEDEV_TOKEN），经 GIT_CONFIG_* 环境变量注入 http.extraHeader basic 认证
// （不进 argv、不进 URL，ps 面零泄漏）。词形与 gh repo-push 同构：params.dir 本机检出。
//
// secret 口径（provider.md 规则 2/6）：token 一律引用式取值（env:ONEDEV_TOKEN /
// secret: 前缀），声明面零明文；构建无凭证安全，真实取值推迟到 Invoke/Probe。
//
// REST 词形锚点（2026-12-17 实测 git.service.code27.cn，OneDev application.wadl）：
//
//	issue-list    GET  /~api/issues?query=&offset=&count=
//	issue-get     GET  /~api/issues/{issueId}
//	issue-comments GET /~api/issues/{issueId}/comments
//	issue-create  POST /~api/create-issue?currentProject=&project=          body=json {title,description}
//	issue-comment POST /~api/add-issue-comment?currentProject=&reference=   body=text
//	issue-close   POST /~api/change-issue-state?currentProject=&reference=  body=json {state}
//	pr-get        GET  /~api/get-pull-request?currentProject=&reference=
//	pr-create     POST /~api/create-pull-request?currentProject=&targetProject=&sourceProject= body=json
//	pr-comment    POST /~api/add-pull-request-comment?currentProject=&reference= body=text
//	pr-comments   GET  /~api/get-pull-request-comments?currentProject=&reference=
//	pr-approve    POST /~api/approve-pull-request?currentProject=&reference=
//	pr-merge      POST /~api/merge-pull-request?currentProject=&reference=  body=text（commit message）
//	repo-list     GET  /~api/projects?offset=&count=
//	repo-get      GET  /~api/projects/{projectId}
//	repo-create   POST /~api/projects                                       body=json（codeAnalysisSetting/gitPackConfig 必带空对象）
//	repo-branches GET  /~api/projects/{projectId}/branches
//	repo-commits  GET  /~api/projects/{projectId}/commits?revision=&offset=&count=
//	repo-clone-url GET /~api/projects/{projectId}/clone-url
package onedev

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/connectors"
)

// TypeName 注册名（=ConnectorOps 对象名 connectops-onedev）。
const TypeName = "connectops-onedev"

// Version 实现版本（协议演进只加不改）。
const Version = "0.1.0"

// 超时纪律（issue #205 同款）：缺省 30s；显式低于 5s 抬到 5s（0/负=缺省，零超时挂死禁入）。
const (
	defaultTimeout = 30
	minTimeout     = 5
)

// defaultBaseURL 缺省 OneDev REST 入口（http 通道；可被 config.baseUrl 覆盖）。
const defaultBaseURL = "https://git.service.code27.cn/~api"

// defaultTokenEnv 缺省 token 环境变量名（引用式取值；实例面=developer/onedev-token）。
const defaultTokenEnv = "ONEDEV_TOKEN"

// Config 连接配置（ConnectorOps spec.config / Provider config；全部声明值，零明文）。
type Config struct {
	Mode     string `json:"mode"`     // 仅 http（缺省 http）；cli=显式装配错误
	Project  string `json:"project"`  // 缺省项目路径（params.project 可逐调用覆盖）
	TokenEnv string `json:"tokenEnv"` // token 环境变量名（缺省 ONEDEV_TOKEN）
	BaseURL  string `json:"baseUrl"`  // REST 入口（缺省 https://git.service.code27.cn/~api）
	Host     string `json:"host"`     // git 域 clone/push 的主机根（缺省 https://git.service.code27.cn）
	GitUser  string `json:"gitUser"`  // git basic 认证用户名（缺省 friddle——OneDev token 模式用户名仅占位）
	Timeout  int    `json:"timeout"`  // 秒（缺省 30）
}

// Connector OpsConnector 实现（一个实例=一份通道绑定）。mu 护 cfg/hc。
type Connector struct {
	mu  sync.Mutex
	cfg Config
	hc  *http.Client
}

// init 契约层自注册（缺省实例=http 模式零配置可用；声明值经 ApplyConfig 注入）。
func init() { connectors.RegisterOpsConnector(New(Config{})) }

// New 构建（无凭证安全：token 只在 Invoke/Probe/git 域执行时从 env 解析）。
func New(cfg Config) *Connector {
	normalize(&cfg)
	return &Connector{cfg: cfg, hc: &http.Client{Timeout: time.Duration(cfg.Timeout) * time.Second}}
}

// ApplyConfig registry 可配置契约（ops_bridge.go:1001 可选接口断言消费；声明值注入）。
func (c *Connector) ApplyConfig(raw []byte) error {
	var cfg Config
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &cfg); err != nil {
			return fmt.Errorf("connectops-onedev: config 不可解析: %w", err)
		}
	}
	normalize(&cfg)
	c.mu.Lock()
	defer c.mu.Unlock()
	c.cfg = cfg
	c.hc = &http.Client{Timeout: time.Duration(cfg.Timeout) * time.Second}
	return nil
}

// ConfigSnapshot 声明面只读快照（诊断自证；返回副本）。
func (c *Connector) ConfigSnapshot() map[string]any {
	c.mu.Lock()
	defer c.mu.Unlock()
	return map[string]any{
		"mode":    c.cfg.Mode,
		"timeout": c.cfg.Timeout,
		"project": c.cfg.Project,
		"baseUrl": c.cfg.BaseURL,
		"host":    c.cfg.Host,
	}
}

// normalize Config 缺省填平（New/ApplyConfig 共用单点）。
func normalize(cfg *Config) {
	if cfg.Mode == "" {
		cfg.Mode = "http" // OneDev 无 CLI——http 为唯一通道
	}
	if cfg.TokenEnv == "" {
		cfg.TokenEnv = defaultTokenEnv
	}
	if cfg.BaseURL == "" {
		cfg.BaseURL = defaultBaseURL
	}
	if cfg.Host == "" {
		cfg.Host = strings.TrimSuffix(defaultBaseURL, "/~api")
	}
	if cfg.GitUser == "" {
		cfg.GitUser = "friddle"
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = defaultTimeout
	}
	if cfg.Timeout < minTimeout {
		cfg.Timeout = minTimeout // 拍间隔与 client 超时失配防线（issue #205 同款）
	}
}

// Type 契约实现（connectors.OpsConnector）。
func (c *Connector) Type() string { return TypeName }

// Version 契约实现。
func (c *Connector) Version() string { return Version }

// Ops op 集（⊆ WorkService onedev.tools 声明——objects/workservice-onedev.yaml 同源）。
// git 域：repo-clone / repo-push（gitops.go 前置分派——REST 不适用本机检出操作）。
func (c *Connector) Ops() []string {
	return []string{
		"issue-list", "issue-get", "issue-create", "issue-comment", "issue-comments", "issue-close", "issue-display",
		"pr-get", "pr-create", "pr-comment", "pr-comments", "pr-approve", "pr-merge",
		"repo-list", "repo-get", "repo-create", "repo-branches", "repo-commits", "repo-clone-url",
		"repo-clone", "repo-push",
	}
}

// odRequest 一次 OneDev REST 调用的通道无关描述。
type odRequest struct {
	method  string
	path    string // /~api 后的形态（/issues、/merge-pull-request、/projects/1/branches…）
	query   urlValues
	body    any    // nil=无请求体；rawText 字段=json.RawMessage 直传（text/plain 词形）
	rawText string // 非 "" = 以 text/plain 发送（add-issue-comment / merge-pull-request 词形）
}

// urlValues query 组装（有序——生成稳定 URL 便于测试断言）。
type urlValues []struct{ k, v string }

// add 追加一个 query 参数。
func (u *urlValues) add(k, v string) { *u = append(*u, struct{ k, v string }{k, v}) }

// encode 序列化（url.QueryEscape + & 连接；空集=""）。
func (u *urlValues) encode() string {
	parts := make([]string, 0, len(*u))
	for _, kv := range *u {
		parts = append(parts, queryEscape(kv.k)+"="+queryEscape(kv.v))
	}
	return strings.Join(parts, "&")
}

// odParams op params 声明形态（JSON）。
type odParams struct {
	Project      string   `json:"project"`   // 项目路径（如 agent/core_system_workservice）
	ProjectID    int64    `json:"projectId"` // 项目数字 id（已知时免解析）
	IssueID      int64    `json:"issueId"`   // issue 数字 id（issue-get/comments 直达）
	Number       int      `json:"number"`    // issue/PR 项目内编号（reference 词形 #<n>）
	State        string   `json:"state"`     // issue-close 目标态（缺省 Closed）/ issue-list 过滤
	Title        string   `json:"title"`
	Body         string   `json:"body"` // issue 描述=description / comment 内容
	SourceBranch string   `json:"sourceBranch"`
	TargetBranch string   `json:"targetBranch"`
	Assignee     string   `json:"assignee"`
	Query        string   `json:"query"` // issue-list / pr 域 OneDev criteria 查询（透传）
	Offset       int      `json:"offset"`
	Count        int      `json:"count"`        // 缺省 20
	Revision     string   `json:"revision"`     // repo-commits 起点（缺省 default branch）
	Dir          string   `json:"dir"`          // git 域：本地检出/目标目录
	Branch       string   `json:"branch"`       // git 域：clone 的分支/推送的基线
	BranchPrefix string   `json:"branchPrefix"` // git 域：repo-push 修复分支前缀（缺省 agent/）
	Remote       string   `json:"remote"`       // git 域：远端名（缺省 origin）
	Only         []string `json:"only"`         // git 域：repo-push 只并这些分支（前缀仍是硬闸）
	Message      string   `json:"message"`      // pr-merge 的 merge commit message
}

// Invoke 执行一次 op（调用即效果）。通道分派：repo-clone / repo-push=git 域（gitops.go）；
// 其余走 OneDev REST（http）。
func (c *Connector) Invoke(ctx context.Context, op string, params []byte) ([]byte, error) {
	if !hasOp(c.Ops(), op) {
		return nil, fmt.Errorf("op %s 不在 %s 声明集", op, TypeName)
	}
	var p odParams
	if len(params) > 0 {
		if err := json.Unmarshal(params, &p); err != nil {
			return nil, fmt.Errorf("params 不可解析: %w", err)
		}
	}
	c.mu.Lock()
	mode := c.cfg.Mode
	hc := c.hc
	cfg := c.cfg
	c.mu.Unlock()
	if mode != "http" {
		return nil, fmt.Errorf("mode=%s 不可用（OneDev 无通用 CLI——ConnectorOps config.mode 改 http）", mode)
	}
	if p.Project == "" {
		p.Project = cfg.Project
	}
	switch op {
	case "repo-clone":
		return repoClone(ctx, cfg, p)
	case "repo-push":
		return repoPush(ctx, cfg, p)
	}
	req, err := c.route(op, p)
	if err != nil {
		return nil, err
	}
	raw, err := c.doHTTP(ctx, req, hc)
	if err != nil {
		return nil, err
	}
	if op == "issue-display" {
		return issueDisplay(raw) // 展示投影出口单点（gh-issue 接口同词形，换后端零漂移）
	}
	return raw, nil
}

// projectResolve 项目路径 → 数字 id（issues 域非必须、branches/commits/clone-url 必须）。
// 词形：GET /~api/projects?offset=0&count=1&query=Path is "<path>"（OneDev criteria 语法）。
func (c *Connector) projectResolve(ctx context.Context, hc *http.Client, path string) (int64, error) {
	if strings.TrimSpace(path) == "" {
		return 0, fmt.Errorf("projectResolve: 缺项目路径")
	}
	q := urlValues{}
	q.add("offset", "0")
	q.add("count", "1")
	q.add("query", fmt.Sprintf("Path is %q", path))
	raw, err := c.doHTTP(ctx, odRequest{method: "GET", path: "/projects", query: q}, hc)
	if err != nil {
		return 0, err
	}
	var arr []struct {
		ID   int64  `json:"id"`
		Path string `json:"path"`
	}
	if err := json.Unmarshal(bytes.TrimSpace(raw), &arr); err != nil {
		return 0, fmt.Errorf("projectResolve 回执不可解析: %w（%s）", err, truncate(string(raw), 200))
	}
	if len(arr) == 0 {
		return 0, fmt.Errorf("projectResolve: 项目 %q 无命中（声明面/参数核对）", path)
	}
	return arr[0].ID, nil
}

// route op → 通道无关 OneDev REST 请求（op 语义单点）。reference 词形=#<number>（WADL
// currentProject/reference 双 query 参数——2026-12-17 wadl 实测）。
func (c *Connector) route(op string, p odParams) (odRequest, error) {
	if p.Project == "" {
		c.mu.Lock()
		p.Project = c.cfg.Project // config 缺省（Invoke 已填一次——route 直调/单测同面）
		c.mu.Unlock()
	}
	needProject := p.Project == "" && p.IssueID == 0 && op != "repo-list" && op != "repo-create" &&
		op != "repo-branches" && op != "repo-commits" && op != "repo-clone-url" // 这三个用数字 projectId 直达
	if needProject {
		return odRequest{}, fmt.Errorf("op %s 缺 project（params.project 或 config.project 至少一处声明）", op)
	}
	q := urlValues{}
	switch op {
	case "issue-list":
		q.add("offset", itoa(max0(p.Offset)))
		q.add("count", itoa(orDefault(p.Count, 20)))
		if p.Query != "" {
			q.add("query", p.Query)
		} else if p.State != "" {
			q.add("query", fmt.Sprintf(`State is "%s"`, p.State))
		}
		return odRequest{method: "GET", path: "/issues", query: q}, nil
	case "issue-get":
		if p.IssueID == 0 && p.Number > 0 {
			return odRequest{}, fmt.Errorf("issue-get 需 issueId（数字 id，issue-list 回执可得）；项目内编号走 issue-list query 定位")
		}
		if p.IssueID == 0 {
			return odRequest{}, fmt.Errorf("issue-get 缺 issueId")
		}
		return odRequest{method: "GET", path: "/issues/" + itoa64(p.IssueID)}, nil
	case "issue-display":
		if p.IssueID > 0 {
			return odRequest{method: "GET", path: "/issues/" + itoa64(p.IssueID)}, nil
		}
		q.add("offset", itoa(max0(p.Offset)))
		q.add("count", itoa(orDefault(p.Count, 20)))
		if p.Query != "" {
			q.add("query", p.Query)
		}
		return odRequest{method: "GET", path: "/issues", query: q}, nil
	case "issue-create":
		if p.Title == "" {
			return odRequest{}, fmt.Errorf("issue-create 缺 title")
		}
		q.add("currentProject", p.Project)
		q.add("project", p.Project)
		body := map[string]any{"title": p.Title, "description": p.Body}
		return odRequest{method: "POST", path: "/create-issue", query: q, body: body}, nil
	case "issue-comment":
		if p.Number == 0 || p.Body == "" {
			return odRequest{}, fmt.Errorf("issue-comment 缺 number/body")
		}
		q.add("currentProject", p.Project)
		q.add("reference", "#"+itoa(p.Number))
		return odRequest{method: "POST", path: "/add-issue-comment", query: q, rawText: p.Body}, nil
	case "issue-comments":
		if p.IssueID == 0 {
			return odRequest{}, fmt.Errorf("issue-comments 缺 issueId")
		}
		return odRequest{method: "GET", path: "/issues/" + itoa64(p.IssueID) + "/comments"}, nil
	case "issue-close":
		if p.Number == 0 {
			return odRequest{}, fmt.Errorf("issue-close 缺 number")
		}
		q.add("currentProject", p.Project)
		q.add("reference", "#"+itoa(p.Number))
		state := p.State
		if state == "" {
			state = "Closed"
		}
		return odRequest{method: "POST", path: "/change-issue-state", query: q,
			body: map[string]any{"state": state}}, nil
	case "pr-get":
		q.add("currentProject", p.Project)
		q.add("reference", "#"+itoa(p.Number))
		return odRequest{method: "GET", path: "/get-pull-request", query: q}, nil
	case "pr-create":
		if p.Title == "" {
			return odRequest{}, fmt.Errorf("pr-create 缺 title")
		}
		q.add("currentProject", p.Project)
		q.add("targetProject", p.Project)
		q.add("sourceProject", p.Project)
		body := map[string]any{"title": p.Title, "description": p.Body}
		if p.SourceBranch != "" {
			body["sourceBranch"] = p.SourceBranch
		}
		if p.TargetBranch != "" {
			body["targetBranch"] = p.TargetBranch
		}
		return odRequest{method: "POST", path: "/create-pull-request", query: q, body: body}, nil
	case "pr-comment":
		if p.Number == 0 || p.Body == "" {
			return odRequest{}, fmt.Errorf("pr-comment 缺 number/body")
		}
		q.add("currentProject", p.Project)
		q.add("reference", "#"+itoa(p.Number))
		return odRequest{method: "POST", path: "/add-pull-request-comment", query: q, rawText: p.Body}, nil
	case "pr-comments":
		q.add("currentProject", p.Project)
		q.add("reference", "#"+itoa(p.Number))
		return odRequest{method: "GET", path: "/get-pull-request-comments", query: q}, nil
	case "pr-approve":
		if p.Number == 0 {
			return odRequest{}, fmt.Errorf("pr-approve 缺 number")
		}
		q.add("currentProject", p.Project)
		q.add("reference", "#"+itoa(p.Number))
		return odRequest{method: "POST", path: "/approve-pull-request", query: q}, nil
	case "pr-merge":
		if p.Number == 0 {
			return odRequest{}, fmt.Errorf("pr-merge 缺 number")
		}
		q.add("currentProject", p.Project)
		q.add("reference", "#"+itoa(p.Number))
		return odRequest{method: "POST", path: "/merge-pull-request", query: q, rawText: p.Message}, nil
	case "repo-list":
		q.add("offset", itoa(max0(p.Offset)))
		q.add("count", itoa(orDefault(p.Count, 20)))
		if p.Query != "" {
			q.add("query", p.Query)
		}
		return odRequest{method: "GET", path: "/projects", query: q}, nil
	case "repo-create":
		if p.Project == "" {
			return odRequest{}, fmt.Errorf("repo-create 缺 project（完整路径，如 agent/xxx）")
		}
		body := map[string]any{
			"name":                p.Project,
			"description":         p.Body,
			"codeAnalysisSetting": map[string]any{},
			"gitPackConfig":       map[string]any{},
		}
		return odRequest{method: "POST", path: "/projects", body: body}, nil
	case "repo-branches", "repo-commits", "repo-clone-url":
		if p.ProjectID == 0 {
			return odRequest{}, fmt.Errorf("op %s 需 projectId（先 repo-list/repo-get 解析数字 id）", op)
		}
		base := "/projects/" + itoa64(p.ProjectID)
		switch op {
		case "repo-branches":
			return odRequest{method: "GET", path: base + "/branches"}, nil
		case "repo-clone-url":
			return odRequest{method: "GET", path: base + "/clone-url"}, nil
		default: // repo-commits
			q.add("offset", itoa(max0(p.Offset)))
			q.add("count", itoa(orDefault(p.Count, 20)))
			if p.Revision != "" {
				q.add("revision", p.Revision)
			}
			return odRequest{method: "GET", path: base + "/commits", query: q}, nil
		}
	}
	return odRequest{}, fmt.Errorf("op %s 未路由（实现面缺口可见——不即兴）", op)
}

// doHTTP http 通道：OneDev REST + basic 认证（friddle:<accessToken>；token 引用式取值 env）。
func (c *Connector) doHTTP(ctx context.Context, r odRequest, hc *http.Client) ([]byte, error) {
	c.mu.Lock()
	tokenEnv := c.cfg.TokenEnv
	baseURL := c.cfg.BaseURL
	c.mu.Unlock()
	token := os.Getenv(tokenEnv)
	if token == "" {
		return nil, fmt.Errorf("缺 token（env %s 未设——引用式取值，声明面零明文；实例面=secret developer/onedev-token）", tokenEnv)
	}
	urlStr := strings.TrimRight(baseURL, "/") + r.path
	if enc := r.query.encode(); enc != "" {
		urlStr += "?" + enc
	}
	var body io.Reader
	if r.rawText != "" {
		body = strings.NewReader(r.rawText)
	} else if r.body != nil {
		b, err := json.Marshal(r.body)
		if err != nil {
			return nil, err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, r.method, urlStr, body)
	if err != nil {
		return nil, err
	}
	req.SetBasicAuth(token, token) // OneDev accessToken 模式（用户名仅占位——实测 token:token 可用）
	if r.rawText != "" {
		req.Header.Set("Content-Type", "text/plain")
	} else if r.body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := hc.Do(req)
	if err != nil {
		return nil, fmt.Errorf("onedev REST %s %s: %w（timeout=%s，超时核对：拍间隔须大于 client 超时——issue #205 同款）", r.method, r.path, err, hc.Timeout)
	}
	defer resp.Body.Close()
	out, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 300 {
		return out, fmt.Errorf("onedev REST %s %s: HTTP %d（%s）", r.method, r.path, resp.StatusCode, truncate(string(out), 400))
	}
	return out, nil
}

// Probe 通道可达性探测（不发送任何用户内容）：GET /~api/projects?offset=0&count=1。
func (c *Connector) Probe(ctx context.Context) error {
	c.mu.Lock()
	hc := c.hc
	c.mu.Unlock()
	out, err := c.doHTTP(ctx, odRequest{method: "GET", path: "/projects",
		query: urlValues{{k: "offset", v: "0"}, {k: "count", v: "1"}}}, hc)
	if err != nil {
		return err
	}
	if len(out) == 0 {
		return fmt.Errorf("onedev /projects 空响应")
	}
	return nil
}

// ---- 展示投影（gh-issue 接口同词形）----

// ghDisplay 接口规范化展示词形（concepts/ops-interface.md §4：number/title/state/body/
// url/labels[]/author/updatedAt——消费面只认本词形，OneDev 后端同词形注入展示面零改）。
type ghDisplay struct {
	Number    int      `json:"number"`
	Title     string   `json:"title"`
	State     string   `json:"state"`
	Body      string   `json:"body"`
	URL       string   `json:"url"`
	Labels    []string `json:"labels"`
	Author    string   `json:"author"`
	UpdatedAt string   `json:"updatedAt"`
}

// issueDisplay OneDev 原始回执 → gh-issue 接口展示投影（单条对象或数组两态；数组按
// updatedAt 降序；缺字段诚实缺席零值，不编造）。
func issueDisplay(raw []byte) ([]byte, error) {
	trim := bytes.TrimSpace(raw)
	if len(trim) > 0 && trim[0] == '[' {
		var src []odIssue
		if err := json.Unmarshal(trim, &src); err != nil {
			return nil, fmt.Errorf("issue-display 回执不可解析: %w", err)
		}
		out := make([]ghDisplay, 0, len(src))
		for _, it := range src {
			out = append(out, it.display())
		}
		sort.SliceStable(out, func(i, j int) bool { return out[i].UpdatedAt > out[j].UpdatedAt })
		return json.Marshal(out)
	}
	var src odIssue
	if err := json.Unmarshal(trim, &src); err != nil {
		return nil, fmt.Errorf("issue-display 回执不可解析: %w", err)
	}
	return json.Marshal(src.display())
}

// odIssue OneDev issue 回执子集（投影所需字段——缺诚实缺席）。
type odIssue struct {
	ID          int64  `json:"id"`
	Number      int    `json:"number"`
	Title       string `json:"title"`
	State       string `json:"state"`
	Description string `json:"description"`
	SubmitDate  string `json:"submitDate"`
}

// display → ghDisplay（URL=web 面 issues 锚；author/labels OneDev 回执缺席=零值）。
func (it odIssue) display() ghDisplay {
	return ghDisplay{
		Number:    it.Number,
		Title:     it.Title,
		State:     it.State,
		Body:      it.Description,
		URL:       fmt.Sprintf("~issues/%d", it.ID),
		Labels:    []string{},
		UpdatedAt: it.SubmitDate,
	}
}

// ---- 工具 ----

func hasOp(ops []string, op string) bool {
	for _, o := range ops {
		if o == op {
			return true
		}
	}
	return false
}

// itoa int→string。
func itoa(n int) string { return itoa64(int64(n)) }

// itoa64 int64→string。
func itoa64(n int64) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var b [21]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		b[i] = '-'
	}
	return string(b[i:])
}

// orDefault 缺省填平（v<=0 → def）。
func orDefault(v, def int) int {
	if v <= 0 {
		return def
	}
	return v
}

// max0 负值归零。
func max0(v int) int {
	if v < 0 {
		return 0
	}
	return v
}

// truncate 诊断摘（超长截断加省略号——错误面不吞全文）。
func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
