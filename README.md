# connectops-onedev

OneDev 工具调用域 ConnectorOps（R-ENG-3 小概念仓）——**定义与实现代码同仓**（connector.md 规则 12）。与 [connectops-gh](https://github.com/friddle-self-recursive-agent/connectops-gh) 同构：让内网 OneDev（git.service.code27.cn）具备 gh 同级操作面。

## 定位

- 服务对象：`core-system-developer-loop`（修复循环：issue → 分支修复 → PR → merge → push）与部署侧工作流的 OneDev 通道。
- 内网商用环境（kube-inner）的代码承载仓：`agent/` 父目录（OneDev project 263）。GitHub 故障期（2026-12-17 TLS 全断）作为修复工作区与同步中转。

## 通道（connector.md 规则 11 的 OneDev 形态）

| mode | 传输 | 说明 |
|---|---|---|
| `http` | OneDev REST `https://git.service.code27.cn/~api` + accessToken basic | **唯一通道**——OneDev 无通用 CLI，`mode: cli` 为显式装配错误（不猜不降级） |

REST 词形经 2026-12-17 `~api/application.wadl` 实测钉死（见 onedev/connector.go 头注释锚点表）。认证：basic（用户名占位、accessToken 即密码）；token 引用式取值 `env:ONEDEV_TOKEN`（实例面=secret `developer/onedev-token` 注入），声明面零明文。

## git 域 op（repo-clone / repo-push）

- `repo-clone`：params.project（仓库路径）+ params.dir（目标目录）→ 本机 `git clone`；dir 已存在且为检出=fetch 复用，非检出=显式失败不覆盖。
- `repo-push`：params.dir 内 fetch --prune → 收集「branchPrefix（缺省 `agent/`）∧ 未并入基线」本地修复分支 → 逐支 `--no-ff` 并入基线（冲突=中止整批显式失败——不半推不静默）→ push 基线 → 清理已并分支。产出 JSON `{merged, pushed, base}`。
- token 注入：`GIT_CONFIG_COUNT/KEY/VALUE` 环境变量 → `http.extraHeader: Authorization: Basic …`——**零进 argv、零进 URL**（ps 面零泄漏），只随子进程 env 传递。

## op 集

`issue-list` `issue-get` `issue-create` `issue-comment` `issue-comments` `issue-close` `issue-display`
`pr-get` `pr-create` `pr-comment` `pr-comments` `pr-approve` `pr-merge`
`repo-list` `repo-get` `repo-create` `repo-branches` `repo-commits` `repo-clone-url`
`repo-clone` `repo-push`

`issue-display` 投影 = gh-issue 接口规范化词形（`{number,title,state,body,url,labels[],author,updatedAt}`）——消费面只认本词形，换后端展示面零改（OneDev 回执缺 labels/author 字段=诚实缺席零值）。

## reference 词形

OneDev 的 issue/PR 引用=**项目内编号**（number，非全局 id）：`currentProject=<项目路径>&reference=#<n>`。数字 `issueId`（全局）用于 `issue-get` / `issue-comments` 直达；项目路径与数字 id 的解析走 `repo-list`（`query=Path is "<path>"`）。

## 目录

```
onedev/        实现（go 包，实现 core_system_workservice/connectors.OpsConnector 五方法契约 + ApplyConfig/ConfigSnapshot 可配置契约）
objects/       定义（WorkService/ConnectorOps/Provider 声明 YAML——apply 落 docsRoot 生效）
```

## secret 口径

token 一律引用式取值（`env:ONEDEV_TOKEN` / `secret:` 前缀），声明面零明文；构建无凭证安全，真实取值推迟到 Invoke/Probe/git 域执行。

## 生命周期（R-ENG-3）

声明（objects/ YAML）→ 仓库代码（onedev/）→ **build 生效**（cored 构建面 import 本包注册）→ 运行时；每次变更必提交，未 build 生效=`execution=unbound` 可见。
