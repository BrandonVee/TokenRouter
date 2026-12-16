# 开发、验证与上游同步

本文记录 TokenRouter 当前工具链、代码生成、测试分层、仓库约束、发布和 fork 同步流程。它替代旧开发指南中的个人机器路径、固定本地凭据和临时故障处置；具体版本始终以 manifest 与 CI 为准。

## 章节导航

- [工具链与本地运行](#工具链与本地运行)：准备环境或更新依赖时读取。
- [代码边界](#代码边界)：新增后端/前端模块时读取。
- [生成代码与迁移](#生成代码与迁移)：修改 Ent schema、Wire 或数据库时读取。
- [验证策略](#验证策略)：提交后检查 GitHub CI 或按要求本地排障时读取。
- [提交与文档](#提交与文档)：形成提交或维护 Project Doc 时读取。
- [同步上游](#同步上游)：引入 upstream PR/commit 时读取。
- [发布](#发布)：创建版本 tag 前读取。

## 工具链与本地运行

| 工具 | 当前来源 | 当前约束 |
| --- | --- | --- |
| Go | `backend/go.mod`、CI、三个源码构建 Dockerfile | `1.27.5` |
| Node.js | `.github/workflows/backend-ci.yml` | `20` |
| pnpm | CI 与根 Makefile | `9`；根命令默认使用 `npx --yes pnpm@9` |
| golangci-lint | CI | `v2.14.0`，配置在 `backend/.golangci.yml` |
| PostgreSQL、Redis | Compose 与集成测试 | 生产必需；测试可由 Testcontainers/Compose 提供 |

lint 由 GitHub CI 安装固定版本并执行，默认不在本机安装或重复运行。用户明确要求本地排障时，再按 CI 的工具版本复现。

升级 Go 时必须同时修改 `backend/go.mod`，根目录、`backend/`、`deploy/` 下 Dockerfile 的 Go 基础镜像，以及 `backend-ci.yml`（两处）、`release.yml`（两处）和 `security-scan.yml` 中的 `go version` 硬断言；workflow 都通过 `go-version-file: backend/go.mod` 安装工具链，任一断言遗漏都会在版本校验步骤失败。

Go 1.27.5 与 `golang.org/x/net v0.64.0` 是转发链路的安全基线，覆盖 [GO-2026-7052](https://pkg.go.dev/vuln/GO-2026-7052) 的反向代理 trailer 处理修复，并包含上一版本对 HTTP/1 请求体超限处理的 [GO-2026-6859](https://pkg.go.dev/vuln/GO-2026-6859) 修复。升级运行实例时使用由修复版工具链构建的二进制或镜像。

Ent schema 加载依赖的 `golang.org/x/tools` 当前为 `v0.52.0`，以读取 Go 1.27 的导出数据。当前 uTLS HTTP/2 与 h2c 兼容实现保留 x/net 接口；Lint 仅对 `http_upstream.go`、对应测试与 `server/http.go` 的这些接口弃用提示设置精确例外，迁移标准库实现前需验证指纹拨号、PING 与 h2c 行为。

前端国际化使用 Vue I18n 11 的 Composition API，消息编译器与运行时同步固定到 11.4.25。HTML 净化使用 DOMPurify 3.5.1 及以上，HTTP 重定向依赖固定为 follow-redirects 1.16.2。前端审计使用官方 npm registry，例外校验器会拒绝端点错误或未知格式的报告，避免把扫描失败误认为通过。

后端压缩依赖的安全基线为 `github.com/andybalholm/brotli v1.2.7` 与 `github.com/klauspost/compress v1.20.2`，分别修复恶意 Brotli 流导致的过量内存分配和压缩帧处理 panic。升级后由 GitHub CI 验证相关回归，并由 Security Scan 执行 `govulncheck`，不能仅以应用编译通过作为发布依据。

不要把个人数据库路径、固定密码或某台机器的服务配置写入工程文档。开发配置使用未提交的环境文件或 `backend/config.yaml`；可提交样例在 `deploy/`。前端开发服务器默认通过 `VITE_DEV_PROXY_TARGET` 代理后端，端口由 `VITE_DEV_PORT` 控制。

常用入口：

```bash
# 后端
cd backend
go run ./cmd/server

# 前端
cd frontend
pnpm install --frozen-lockfile
pnpm run dev

# 完整源码 Compose
docker compose -f deploy/docker-compose.dev.yml up --build
```

根 Makefile 中保留 `build-datamanagementd`/`test-datamanagementd` 目标，但当前仓库没有 `datamanagement/` 源树；不要把这些目标纳入默认通过条件，除非该可选源码已随工作范围提供。

## 代码边界

后端依赖方向是 `handler/server -> service -> repository`，repository 实现 service 定义的接口；`.golangci.yml` 阻止普通 handler/service 直接依赖 repository、Redis 或 GORM，只有列出的运维装配例外。新增外部协议时把 wire format 放在 handler/pkg 适配层，领域状态与幂等规则留在 service，存储细节留在 repository。

所有手写代码都要写必要注释，注释使用中文；生成文件不手改。注释应解释约束、失败语义或非显然原因，不复述语句。跨模块不变量应同步到 Project Doc，并在关键手写入口添加唯一 `@project-doc` 锚点。

前端使用 Vue 3、TypeScript、Pinia、Vue Router、Vue I18n 和项目组件。修改界面时：

- 选择项使用 `frontend/src/components/common/Select.vue` 等自研选择框，不使用原生 `<select>`。
- 用户可见文案进入 `src/i18n/locales/`，中英文 key 保持同构。
- API 类型和调用放在 `src/api/`，跨页面状态进入 store/composable，避免在 view 复制协议。
- 修改依赖必须同步 `frontend/pnpm-lock.yaml`，CI 使用 frozen lockfile。

## 生成代码与迁移

`backend/ent/` 大部分文件由 Ent 生成，`backend/cmd/server/wire_gen.go` 由 Wire 生成。统一使用：

```bash
make -C backend generate
```

该目标依次执行 `go generate ./ent` 和 `go generate ./cmd/server`。修改 `backend/ent/schema/`、生成 feature 或 Wire provider 后，提交对应生成差异，并检查差异只包含预期 schema/依赖变化。

Ent schema 不是生产迁移器。数据库权威变更仍须新增 `backend/migrations/*.sql`，不能依赖 Ent auto-migrate，也不能修改既有迁移。编号、`_notx.sql`、checksum 和 fork 上游重编号规则见 [部署与数据库迁移](deployment_and_migrations.md)。

## 验证策略

默认以目标提交 SHA 对应的 GitHub Actions 结果验收。提交、推送、发布或代码修改本身均不触发本地测试、构建验证、lint、类型检查、安全扫描或浏览器验证，也不为等待 CI 启动本机测试服务器、PostgreSQL/Redis 或测试容器。

| Workflow | 验证范围 |
| --- | --- |
| `backend-ci.yml`（CI） | Ubuntu 上的部署 shell/Compose 检查、后端 unit/integration、前端 lint/类型检查/关键 Vitest 和 golangci-lint。Apple 容器生命周期测试使用仓库内的 `container` 和 `plutil` 模拟程序 |
| `security-scan.yml`（Security Scan） | 后端 `govulncheck`、前端生产依赖审计及例外校验 |
| `release.yml`（Release） | 前端构建、五个平台后端编译、归档校验和及容器镜像发布 |

GitHub CI 继续复用 `backend/Makefile` 的 `test-unit`、`test-integration` 和根 Makefile 的 `test-frontend`；这些共享目标和测试源码应保留。后端集成测试由 CI 的 Testcontainers 提供 PostgreSQL/Redis，不依赖开发者手工配置的本机数据库 DSN。新增关键回归应接入相应 CI 分层，不另建只在个人机器上运行的测试入口。

本地完成代码编辑、必要代码生成、引用核对和 Git diff 审查；提交前执行 `git diff --check`，确认没有意外生成物、环境文件或秘密。推送后检查该提交的 CI 与 Security Scan，失败时根据远端日志修复并重新推送，不能把其它提交的成功结果当成本次验收证据。发布时还要核对对应 tag 的 Release 结果。

只有用户明确要求本地验证或本地排障时，才按问题范围运行必要检查，并复用 CI 的工具版本与命令。清理该任务产生的测试日志、预览内容、验证二进制和临时缓存，不清理生产数据、其它项目资源或全局依赖缓存。

按要求本地排障时可使用 `make secret-scan`：它使用 Python 标准库检查 Git 跟踪文件工作副本中的常见提供商 Key 和完整 PEM 私钥，仅输出路径、行号和类别，不回显凭据；不读取未跟踪环境文件或符号链接目标。明确的公开 OAuth 客户端标识和固定假凭据可在对应行使用 `secret-scan: allow`，不整体豁免测试目录。发现疑似凭据返回 1，文件读取或 Git 错误返回 2，不能把未完成的扫描当作通过。

## 提交与文档

提交信息遵循 Conventional Commits，例如 `feat(gateway): ...`、`fix(billing): ...`、`docs(project): ...`。一次提交应围绕一个可验证目的，生成文件、迁移和契约测试与其源变更一起提交。

`SYNC.md` 是本地同步进度，受 `.gitignore` 保护，永远不要提交。使用 Codex 计划模式时，实施前把计划保存到 `.agents/plans/`。不要覆盖工作区中来源不明的修改；提交前按文件核对 staging 范围。

每次代码变更都从 [工程文档目录](../index.md) 路由到相关专题：如果持久架构、领域不变量、外部契约或运维流程变化，同步正文、分类目录和代码锚点；局部实现细节不应无条件扩写成新文档。README 保持项目入口简洁，工程细节放入 `docs/`。

## 同步上游

同步以 upstream PR/commit 为最小可审查单元，逐项理解变更并保留 fork 的产品、计费、安全和部署语义。冲突解决后审查差异，形成符合 Conventional Commits 的提交并推送，由 GitHub CI 验收；`SYNC.md` 只记录本地进度，不进入提交。

两个 fork 专属规则不可省略：

1. 上游新增 `backend/migrations/` 文件时，按上游顺序把前缀重编号为本 fork 当前最大迁移 ID 依次加一，并修复所有精确文件名引用；不能原名照搬。
2. 上游在 `README.md` 新增的工程文档不直接并入 README；把内容归入 `docs/` 的合适 Project Doc 或相关用户手册，没有合适位置时再创建规范命名的新文档。

同步后检查 `git diff upstream/...` 不足以证明行为正确，还要核对本 fork 的迁移顺序、默认配置、i18n、生成文件、部署样例、文档链接和安全边界。已经存在的 fork 修改不能为减少冲突而静默回退。

### 稳定版兼容移植边界

当前代码选择性移植上游 `v0.2.19`（`dece26153`）的模型、图片按张计费、Vertex 额度、配置、后台交互与安全修复，fork 的版本号独立演进。它不表示已逐提交合并至该上游版本。MiniMax、OpenCode、Command Code、Cline 和 TypeSafe 已按 fork 的平台目录、用户额度与协议准入接入；Qoder 和 DeepSeek 的既有能力继续保留。充值赠金/折扣、渠道扩展价格和普通余额在途估算已适配 fork 资金口径；Gemini 显式缓存和固定费用准入已接入多套餐/指定订阅/余额、幂等账本与缓存账号绑定；分组利润控制已适配五个平台、基础/高级调度和多套餐最低资金倍率，并提供只读离线预演；细粒度管理员 API Key 已适配团队、发票、数据共享、存储和多分组资源边界；Claude 原生额度重置与订阅批量界面也已接入。其余账号目录和运营能力继续逐项适配，本次明确不引入 MCP；不能通过覆盖同名文件把这些边界替换回上游实现。

在此基础上继续移植 `v0.2.20`（`6b4b37db4`）的兼容与安全修复，包括 Bedrock 帧长度、Cloudflare Messages URL、认证错误分类、Setup Token 周用量、Antigravity 响应/Schema、Responses 消息与推理转换、WebSocket 每轮 TTFT/HTTP 桥接指纹、强制协议探测和 GPT Image 账号测试，并补齐上游 413 的最终错误规则优先级。入口正文内存预算、复合 Key 零拷贝预读、正文读取与下游写入的逐次空闲超时已接入；这些变更仍不代表全量对齐该版的新功能与迁移。

请求转发继续选择性移植 `v0.2.26` 至 `v0.2.29` 的修复，涵盖 Codex Desktop 的 HTTP 上下文与任务信封、Chat 与 Responses 工具调用及截断收尾、流式用量与降载重试、Anthropic 桥接预算与错误规则、Gemini API Key 目录分页以及 Tavily Bearer 鉴权。Go 和 x/net 同步上游转发安全补丁。TokenRouter 版本继续独立演进。

管理员账号优先级支持合并连续操作后保存，密钥列表支持按首选分组名称排序；仪表盘近期用户用量可按 Token 或实扣金额取 Top 12，原始与预聚合查询共用该排序维度，缓存键必须包含维度。运维请求详情按账号 ID 补充名称，无法查询时回退到 `#ID`。

## 发布

`.github/workflows/release.yml` 由 `v*` tag 或手动 dispatch 触发。标准发布只构建一次前端，再把 Linux、Windows 和 macOS 的五个 Go 目标分配到独立 runner 并行编译；最终 job 通过 `tools/goreleaser_prebuilt.sh` 把这些二进制导入 GoReleaser，统一生成 Release 归档、校验和、双架构镜像与 manifest。每个镜像架构只执行一次构建，并同时附加 GHCR 与可选 DockerHub 标签；未配置 DockerHub 时不会创建占位镜像。simple release 跳过二进制 matrix，只构建精简镜像集合。GoReleaser 在重跑时会替换部分失败后遗留的同名附件，避免 GitHub Release 资产上传返回 `422 already_exists`。workflow 从 annotated tag body 读取 release notes，并在成功后把 `backend/cmd/server/VERSION` 同步回默认分支。

发布前确保目标提交已推送，且该提交的 CI 与 Security Scan 通过。发布后检查对应 tag 的 Release、附件、镜像、校验和和 VERSION 回写，默认不下载到本机运行验证。实际生产升级还须确认数据库迁移、备份与部署 smoke test；tag 只标识代码版本，不替代迁移/恢复检查。

相关文档：[项目总览](../project_overview.md)、[系统架构](../architecture/system_architecture.md)、[配置边界](../interfaces/configuration.md)、[部署与数据库迁移](deployment_and_migrations.md)、[运维目录](index.md)。
