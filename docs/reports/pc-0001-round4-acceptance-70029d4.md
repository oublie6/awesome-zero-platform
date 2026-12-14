# PC-0001 Round 4 独立组件回归验收

日期：2026-12-14；执行者：Codex；总体结论：**FAIL**。

R3-01、R3-02、R3-03 的原始直接场景均已有修复证据；关联调用链发现 **1 项 P2（R4-01）**：Coordinator 新实现的成员读取遗漏原有规范化，导致直接 Admin Service 调用可错误禁用最后一名活跃超级管理员。真实隔离 MySQL/Redis、Race 模式重复三次，结果一致。现阶段**不建议建立独立验收合格的稳定开发基线**。没有实施修复，没有修改 Goal；PC-0001 保持 `in_progress`。本结论不是生产发布或部署许可。

## 1. 版本、范围与环境

- 仓库 `oublie6/awesome-zero-platform`，分支 `platform-core`；唯一候选 `70029d48034255b0ecbff49ded5b618b54015b44`，tree `c30a5d9f84a09580abafe3593ef38efad409c488`。
- 比较起点为上一轮报告提交 `d297e0e22e84d5d73d40a24dfe4de4bb7af19587`，也是候选的直接 parent；本轮只有一个实现提交。检查完整 diff：17 文件，658 additions、196 deletions。涉及 Nacos、database、Coordinator、Admin、Bootstrap 及相关测试和两份架构说明、Goal checkpoint。没有依赖/schema/seed/CI 变更。
- 阅读候选 `AGENTS.md`、`docs/goals/current.md` 及其 overview、secure-envelope、#19/#20 引用，强制简单性原则和 Round 3 报告；检查 Admin/named-resources 架构、相关调用者及原有测试。按原则只读参考本机 `origin/main` 的 advisory lock/Coordinator（`152a9b87ca5d3a96bd459df033d9cb76d733b175`），该旧帮助器仍另占连接，不能用来撤销本轮必要修复。未切换、修改或发布 main。
- 原工作区仍在旧 `platform-core` / `51db3a2`，保留既有未跟踪目录 `clients/admin-web/test-results/`、`clients/fair-doudizhu-cocos/`。未冒称干净 checkout 或执行覆盖式同步。采用已授权的不可变源码/API 路径，`git archive 70029d4` 到 `/tmp/pc0001-r4-review`；最终逐字节核对候选全部 292 个受版本控制文件：**PASS**。临时新增验收测试不计入这 292 文件且不提交。
- Go `/opt/goal0042-toolchain/go/bin/go`，`go1.25.8 linux/amd64`；复用现有 module/build cache。测试使用 `GOMAXPROCS=2 -p 1 -parallel 1`。
- 专用容器 `pc0001-r4-mysql`：MySQL 5.7.44、256 MiB、utf8mb4_unicode_ci、独立临时 volume；`pc0001-r4-redis`：Redis 8.8.0-alpine3.23、128 MiB，与前者共享网络 namespace。标签 `codex.acceptance=pc0001-round4`。完整应用候选 `server/database/schema/current.sql` 和 `seed/development.sql`，仅用项目开发凭证。
- 复用历史 namespace 方法，`nsenter -t 1323819 -n` 执行真实依赖测试，不使用既有游戏/生产数据库。结束后 `docker rm -fv pc0001-r4-redis pc0001-r4-mysql`，容器及 MySQL 临时 volume 已删除；标签查询无残留。
- 仅新增本报告。没有改生产源码、已有测试、CI、原则、schema、历史报告或 Goal 状态。

## 2. 精确候选 CI 与历史证据复用

[CI #1695 / Run 49182362145](https://github.com/oublie6/awesome-zero-platform/actions/runs/49182362145)：API 核实 `head_sha=70029d48034255b0ecbff49ded5b618b54015b44`、`completed/success`、8/8 Job 成功，其中 7 个验证 Job、1 个汇总 Job。另读取 unit、integration、external_integration、runtime 日志，核实候选 checkout 与实际命令。

| Job | ID | 证据/用途 |
|---|---:|---|
| unit | 151298028817 | Go 1.25.8、goctl v1.10.1；boundary、tidy、生成代码、48 routes、format、unit/race/build、配置渲染全部成功 |
| integration | 151298028821 | schema/seed；`APP_API_INTEGRATION=1 go test -count=1 -p 1 -parallel 1 -tags=integration ./...`；mysqlstore 0.204s、casbinmysql 0.257s、identity 0.312s |
| external_integration | 151299523163 | `PC_EXTERNAL_TESTS=1`；真实 PostgreSQL/Kafka/Nacos，Nacos 8.423s；本地不重复启动 Nacos |
| secure_envelope | 151298028927 | Job/步骤 API 全成功；复用 HPKE、TS→Go 互通结果 |
| admin_web | 151298028969 | Job/步骤 API 全成功；复用 typecheck/build；不是本轮浏览器交互证据 |
| log_integration | 151298028570 | Job/步骤 API 全成功；复用 buffered log pipeline |
| runtime | 151300373711 | 日志明确 `production container HTTP/WS and HTTPS/WSS hardening runtime acceptance passed` |
| report | 151301209583 | 汇总成功 |

候选 workflow 固定 Go 1.25.8、goctl v1.10.1，Node 配置为 major 22，**没有固定 Node patch**；不将其表述为精确 patch pin。本轮未改 workflow，也未重新执行未受影响的前端/HPKE/runtime 矩阵。复用 [Round 3 报告](pc-0001-round3-acceptance-855b7f2.md) 和其中引用的 Round 2 证据：Singleflight、缓存取消/TTL、Redis DB/生命周期、未变更客户端/日志等。当前 CI 成功没有替代以下本地独立验收。

## 3. R3-01：Nacos 配置管理 — PASS

位置：`server/foundation/nacos/subscriber.go:62`、`:83`、`:124`、`:164`；公共 owner 在 `subscriber.go:191` 起，Client.Close 在 `client.go`。

| 验收项 | 结果与证据 |
|---|---|
| observed 与 accepted | `observed` 记录每次 Watch；仅有效事件推进 `accepted`；无效观察只隔离旧 catch-up。有效重复值也推进 accepted，阻止更慢旧事件覆盖 |
| 有效→无效 | `TestSlowValidFollowedByInvalidKeepsLastGood`、`TestInstallValidFollowedByInvalidKeepsLastGood` 复用上一轮两个时序；结果保持 v2 |
| 慢旧有效→新有效 | `TestSlowValidatorCannotOverwriteNewerObservation`；新补 `TestRound4AcceptedDuplicateFencesOlder`：新事件与当前值重复，也能隔离慢旧 v2 |
| 补读顺序 | `TestCatchupReadCannotOverwriteWatch` 覆盖有效、无效、重复 Watch；catch-up 只在 observed 未变化时发布 |
| 安装缓冲 | 原有 last-good 安装测试及新增 `TestRound4InstallBoundary`；64 个事件中首个有效、其余无效，仍保留有效值 |
| 满容量/溢出 | 容量 64 可完成；第 65 个触发 error、关闭、CancelListenConfig；无用户校验/通知。Cancel 成功/失败均测试；重复 Close 保留失败且不再次取消。错误为脱敏的通用 subscription failed，未提供专门 overflow 错误类型 |
| 回调/生命周期 | 原有 validator→unsubscribe；补 public validator→Client.Close、通知内递归更新并 Close；均完成，无循环等待 |
| 重复、退订、重订阅、Close | 原有 public unsubscribe 后同 key 重订阅、旧 stop 不影响新 owner；补重复 key 被拒、Client.Close 幂等且不再接收订阅 |

原有相关测试与补充时序测试 Race 三次 PASS，无 DATA RACE。安装 SDK 回调只入队，校验和通知均在 lifecycle/mu 锁外；`notifying/notifyPending` 序列化 go-zero 的读取/发布。64 是事件数量上界，不是字节总量预算；没有声称验证了任意大小配置压力。Close 不同步 drain 已开始的回调，这与候选文档一致；fake SDK 验证适配器时序，真实 SDK/服务端行为使用当前 external CI smoke，未冒称本地故障压力验证。

## 4. R3-02：角色管理 — 原始缺陷 PASS，关联回归 FAIL

- `authz/admin.go:56` 的 RoleCatalog 只有 `RequireRole`；由 `admin/mysqlstore/store.go:119` 的元数据 owner 实现。精确 `role.Code == code` 检查拒绝 MySQL 大小写别名，避免一个 DB 角色产生多个 Casbin principal。
- `casbinmysql/coordinator.go:62` 起，AddRole、AddPermission、ReplacePermissions、ReplaceRoles、ReplaceRawRules 都在 `withMutation` 的同一 advisory scope 校验再写；raw g subject/target 都检查，UUID subject 仍归 Identity。显式 removal 可清理历史 orphan。Engine 改为私有字段，实际注入对象不再嵌入暴露底层写接口。
- `admin/admin.go:405` 用窄 DeleteRole 清理策略，删除先撤权再删除 metadata；失败可能留下空角色，仍是文档声明的非跨模块原子事务。新建先清理遗留 orphan。创建账号仍先查角色，再提交 Identity 数据。
- `bootstrap.go:219`—`:273` 在 Authorization.Enabled 时创建同池 Admin store 并注入 Coordinator，即使 Admin HTTP 关闭也有 RoleCatalog；Admin 开启时复用同一个 store。Admin.Enabled 对 Authorization 的配置依赖保持原校验。
- 现有真实 `TestRoleDeleteAndRecreateWithUnavailableCache` PASS：删除/重试/重建、缓存 DEL 拒绝、孤儿清理、五组公开写入口拒绝 deleted role、raw hierarchy subject/target、单连接创建账号/分配角色/禁用账号。
- 新 `TestRound4RoleContractAndContention` 在连接池 1/2 各三次 PASS：大小写别名拒绝、首尾空白写入规范化、role→parent→UUID 层级解析；两个 Engine 共用持久化策略，12 个并发操作（8 次独立新增权限、4 次 Ping），原权限+8 条全部保留。Ping 在另一 Engine 提交后可合法报告 not synchronized，未当作死锁或通过授权；所有写操作必须成功。删除后迟到 grant/raw hierarchy 均拒绝，DB 不留该角色引用，InUse=0。
- **未通过“原有账号管理不退化”要求**：新的 authoritative `RolesForUser`、`UsersForRole` 绕开了原 Engine 读取中的 TrimSpace。R4-01 证明这是会影响最后活跃管理员保护的行为回归，不能因原始 deleted-role 问题已修就给整个组件 PASS。

## 5. R3-03：MySQL 连接管理 — PASS（所测范围）

| 验收项 | 具体证据 |
|---|---|
| 持锁连接执行 SQL | `advisory_lock.go:30` 按 pool 指针绑定；真实 `TestRound4RealConnectionLifecycle` 比较 `CONNECTION_ID()`：持锁原生查询、go-zero QueryRow、Identity 使用的 Resource.WithinTransaction 和嵌套同名锁均为同一物理连接 |
| MaxOpenConns=1 | 原有增强 role lifecycle 测试真实 PASS；账号创建+角色绑定+禁用完成。没有启动时拒绝单连接或额外建 pool |
| 竞争调度与锁顺序 | Engine Start/Ping/mutate/reconcile 共用 `cluster.go:158` WithConnection→adminMu；原有 probe 测试先观察池 WaitCount 后在持锁线程写入，探测随后恢复；补充 1/2 连接、多 Engine 并发全部完成 |
| 嵌套与资源归属 | 同池同步 scope 重用；`TestRound4ScopeOwnershipAndLifetime` 确认另一 pool 不取得此绑定，跨 pool 嵌套明确失败。不是跨库事务，也不按同名锁误判重入 |
| 正常、错误、取消清理 | 正常返回、callback sentinel error、已取消请求、真实执行中 `SELECT SLEEP(2)` 的 100ms deadline；错误 identity 保留、池可恢复 Ping、InUse=0。取消后服务端 named lock 最终释放另行检查 |
| 丢失锁所有权 | 在专用连接主动 RELEASE_LOCK，再让帮助器做 release；必须返回 ownership not confirmed，下一次 CONNECTION_ID 不同；证明不确定物理 session 被弃用。原有 mock 另验证 callback error 与 release failure errors.Join |
| 连接寿命合同 | 读取固定 Go database/sql 源码；Raw 返回 driver.ErrBadConn 的丢弃路径与 ErrConnDone 合同相符。临时保留 scope 的查询返回 ErrConnDone，不静默改用新连接 |
| 原有事务边界 | `database.go:290` 只选择 begin 的 owner，Identity 原有显式 Tx 保留；Casbin 写 transaction 及 RR/ReadOnly 快照选项未变。临时 standalone Tx 不合并成跨模块事务 |
| 固定 go-zero API | 阅读 v1.10.2 `core/stores/sqlx/sqlconn.go`、`tx.go:41` 起；公开 NewSessionFromTx 接受 *sql.Tx，未伪造 *sql.Conn Session。scoped standalone 用短事务借用现有解码；显式 session 不另开嵌套事务；scoped Prepare 明确拒绝逃逸 |
| SQL/可观测性 | 原有 SQL redaction、事务 tracing 单测通过；新 scoped begin/exec/commit 三类错误各 Race 三次，返回原错误、只一个脱敏 SQL span、父 span 正确、不暴露合成私密 marker、无连接泄漏 |

取消语义限制：Go 驱动关闭 socket 不保证 MySQL 在同一瞬间中断已经执行的语句。本地在取消 SLEEP 后立即查询曾看到服务端锁仍占用；隔离测试使用不同锁名分开验证 pool 清理与 server 最终释放，2 秒语句完成后在 3 秒观察窗内释放。不能把这一中间状态说成永久泄漏，也不能宣称已验证任意网络分区/无限阻塞语句立即释放锁。没有更改生产实现来迎合断言。

## 6. 新发现 R4-01 — P2：成员读取规范化回归破坏直接 Service 的最后管理员保护

**具体位置**：`server/platform/authz/adapter/casbinmysql/coordinator.go:204`、`:218`。新方法把原始 role/accountID 直接交给新构建的 Casbin snapshot。比较未改的 `casbinmysql/admin.go:100`—`:122`，原 Engine 两个读取都先 `strings.TrimSpace`。

**关联路径**：`admin/admin.go:578` 的 ensureCanDisableSuperAdmin 依赖 RolesForUser；空列表在 `:583` 直接返回“无需保护”。后续 `SetAccountEnabled` 的 Identity.GetAccountByIDFresh/DisableAccount 会经 `identity/account.go:245` 规范化 UUID，Redis RevokeByAccount 也去空白，因此它们仍操作同一个真实账号。

**预期**：规范 ID 和原来允许的首尾空白 ID 具有一致的角色读取与最后管理员保护，或在变更前一致拒绝输入。最后一名活跃管理员必须返回 ErrProtectedRole 并保持 active。

**实际独立证据**：`TestRound4LastAdminCanonicalReadContract`，隔离真实 MySQL/Redis、MaxOpenConns=1，Race 重复三次。fixture 确认没有其他超级管理员成员，创建唯一 active 管理员，规范 ID 的禁用请求正确返回 ErrProtectedRole；同一账号的首尾空白表示则读取为空，Service 返回 nil，MySQL status=disabled。

```text
Engine roles=[platform_super_admin] err=<nil>; Coordinator roles=[] err=<nil>
last-admin invariant: error=<nil> status=disabled; want protected error and active
--- FAIL: TestRound4LastAdminCanonicalReadContract (1.06s)
--- FAIL: TestRound4LastAdminCanonicalReadContract (1.21s)
--- FAIL: TestRound4LastAdminCanonicalReadContract (1.12s)
FAIL .../platform/admin/mysqlstore 3.510s
```

这是本轮新替换读取实现引入的确定性差异，不是缓存延迟、并发偶发或 DB 池配置问题。`UsersForRole` 有同类遗漏，合并为一个根因。**影响边界**：证明的是组件公开调用合同和 Admin Service 最后管理员保护回归；当前 `adminhttp/admin.go:670` 的 routeParam 已 TrimSpace，因此没有证明通过当前 HTTP 路由能够触发，也没有证明未授权外部用户可以调用 Service。按 P2 记录，不升级为已证实远程越权/P1。

修复方向供 ChatGPT 评估：在新的 authoritative 查询入口保留原有规范化合同，检查依赖查询结果的保护逻辑；避免在外层 HTTP 修补后遗漏内部入口。Codex 未实施修复或修改原有测试。

## 7. 简单性与可读性审查

按 `05-simplicity-and-readability.md` 审查完整 17 文件变更：

- Nacos 两种 generation 分别表达原本冲突的观察/接受语义；有界安装队列满足不能在 lifecycle 内调用 validator 的实际需要。状态字段均能对应安装、失败、关闭、通知的现有路径，没有新增通用状态机框架。
- RoleCatalog 是消费者拥有的窄端口；Admin 保留 metadata ownership，Coordinator 承担统一写校验。删除清理从完整读/过滤/替换缩到一个模块操作，减少重复逻辑。Engine private 和显式 DI 使边界更清楚。
- connectionScope、heldLock 用标准 context/sql.Conn 实现实际 pool/锁所有权，没有新增 pool、通用 ORM、SQL 方言层或跨库事务。短 sql.Tx 是固定 sqlx API 的适配成本，文档明确；不能简单退回另取连接，否则重引入单连接问题。
- `withPolicyLock` 集中“先连接、后互斥锁”的规则，正常和错误释放路径可追踪；uncertain release 会返回错误，且文档说明不能回滚先前已提交数据。
- **R4-01 是可证明的合同遗漏**：在把委托读取改成新构建 snapshot 时，没有保留必要的参数规范化。这个判断来自行为比较与真实测试，不是个人命名/行数偏好。
- 未发现另一项有证据支持、应单独阻塞的过度抽象或重复框架。不将可以进一步缩短的语法、临时测试风格或未实测性能猜测列为缺陷。每次成员读取重建 snapshot 的成本未做 benchmark，不据此断言性能回归。

## 8. 实际命令、结果和临时测试

以下工作目录均为 `/tmp/pc0001-r4-review/server`。`GO=/opt/goal0042-toolchain/go/bin/go`；所有 go test 都显式 `GOMAXPROCS=2`。真实测试前缀 `nsenter -t 1323819 -n env GOMAXPROCS=2 APP_API_INTEGRATION=1`。固定 Go 工具链、候选文件不变，临时验收文件仅新增在隔离副本。

| 命令（省略上述共同前缀） | 实际结果 |
|---|---|
| `$GO test -count=1 -p 1 -parallel 1 ./foundation/nacos ./foundation/database ./platform/authz/... ./platform/admin/... ./platform/identity/...` | PASS；所有有测试包，mysqlstore 无 integration tag 时无测试 |
| `$GO test -count=1 -p 1 -parallel 1 -tags=integration -timeout=3m ./platform/admin/mysqlstore ./platform/authz/adapter/casbinmysql ./platform/identity` | PASS；0.928s / 0.666s / 1.118s；真实 MySQL/Redis |
| `$GO test -race -count=3 -p 1 -parallel 1 -timeout=2m ./foundation/nacos ./foundation/database ./platform/authz/... ./platform/admin/... ./platform/identity/...` | PASS；含首批 Nacos/SQL scope 临时测试，无 DATA RACE |
| `$GO test -race -count=3 -p 1 -parallel 1 -tags=integration -timeout=3m -run 'TestRound4\|TestRoleDeleteAndRecreate' ./foundation/database ./platform/admin/mysqlstore` | 首次 database 临时 fixture 将 Open 的 Handle 误声明为 *Resource，build FAIL；mysqlstore 真实测试 PASS 11.637s。仅修临时 fixture，分包补跑见下行 |
| `$GO test -race -count=3 -p 1 -parallel 1 -tags=integration -timeout=3m -run 'TestRound4' ./foundation/database` | 最终 PASS 7.167s；此前过强的“取消后立即 server lock free”临时断言 FAIL，按第 5 节区分语义后重验 |
| `$GO test -race -count=3 -p 1 -parallel 1 -timeout=2m -run 'TestRound4\|TestSlow\|TestInstall\|TestCatchup\|TestPublic' ./foundation/nacos` | PASS 1.170s |
| `$GO test -race -count=3 -p 1 -parallel 1 -timeout=2m -run 'TestRound4' ./foundation/database` | PASS 1.076s；含 scope、Tx rollback、scoped SQL redaction 三阶段 |
| `$GO test -race -v -count=3 -p 1 -parallel 1 -tags=integration -timeout=2m -run '^TestRound4LastAdminCanonicalReadContract$' ./platform/admin/mysqlstore` | **FAIL 三次**，3.510s；R4-01，无 DATA RACE |
| `git diff --check d297e0e 70029d4` | PASS |
| 候选 292 个 tracked 文件逐字节核对 | PASS；所有生产源码和原有测试保持候选内容 |

表中正则的 `\|` 是表格转义，实际 shell 单引号内使用普通 `|`。日志保留在本机 `/tmp/pc0001-r4-review/{unit,integration,race,focused-real-race,real-database-race,nacos-focused,database-focused,normalization-race}.log`，临时测试分别为 foundation/nacos/round4_acceptance_test.go、foundation/database/round4_acceptance_test.go、round4_mysql_acceptance_test.go、round4_trace_test.go，以及 platform/admin/mysqlstore/round4_acceptance_test.go、round4_normalization_test.go。这些本机证据不冒称永久 CI artifact。

临时 fixture 的修正不属于产品修复：Handle 返回类型；取消观察窗/独立锁名；最后管理员 fixture 初次未补回先前集成测试清除的 wildcard，导致在角色分配前失败，加入受保护 wildcard 后才得到上面的产品断言 FAIL。没有把这些测试设置错误列为产品缺陷，也未削弱最后管理员期望。

## 9. 未覆盖事项与最终交接

- 本轮没有重新执行全部历史测试矩阵，未变更 Singleflight、缓存、客户端、日志、HPKE、整套 runtime 复用历史独立证据和当前精确 SHA CI。
- Nacos 真服务只复用当前 CI；本地补充为确定性适配器 fake，不证明真实网络分区、SDK 重连或任意并发压力。数据库故障注入限于取消/所有权丢失/SQLMock 错误，不声称所有网络不明确提交均已实测。
- DM、Kafka Consumer、Spring Cloud 双向互通、Kubernetes 实际集群等继续排除，不以这些后续事项阻塞本轮。
- 8/8 CI 与原有直接回归成功，均不能抵消 R4-01。候选可以作为明确带已知缺陷的开发 checkpoint，**不能作为独立验收 PASS 的稳定基线**。
- 建议 ChatGPT 修复 R4-01 后提交新候选并完成对应 CI；Codex 到此停止，不实现、修测试或改变 Goal 状态。仅发布本报告，使用候选 parent 的增量树、提交前重查 remote HEAD、expected SHA 非强制 fast-forward，并核对发布 diff。

## 附录：R4-01 独立断言源码

以下临时文件内容完整保留，便于在新的隔离 MySQL/Redis 环境复验。该环境需完整 schema/seed；若 prior Casbin 集成测试清除了规则，本 fixture 会补足 wildcard。不得运行在共享/生产数据库。

```go
//go:build integration

package mysqlstore

import (
	"context"
	"errors"
	"fmt"
	"github.com/oublie6/awesome-zero-platform/server/foundation/database"
	"github.com/oublie6/awesome-zero-platform/server/platform/admin"
	"github.com/oublie6/awesome-zero-platform/server/platform/authn/adapter/redissession"
	"github.com/oublie6/awesome-zero-platform/server/platform/authz/adapter/casbinmysql"
	"github.com/oublie6/awesome-zero-platform/server/platform/identity"
	"github.com/redis/go-redis/v9"
	"os"
	"testing"
	"time"
)

func TestRound4LastAdminCanonicalReadContract(t *testing.T) {
	if os.Getenv("APP_API_INTEGRATION") != "1" {
		t.Skip("isolated MySQL required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cfg := database.Config{Addr: "127.0.0.1:3306", Database: "awesome_zero_platform", User: "app_local", Password: "local-dev-only-mysql-password", ParseTime: true, MaxOpenConns: 1, MaxIdleConns: 1}
	cfg.Prepare()
	db, err := database.Open(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	repo, err := New(db.DB())
	if err != nil {
		t.Fatal(err)
	}
	e, err := casbinmysql.New(db.DB())
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	c, err := casbinmysql.NewCoordinator(e, repo)
	if err != nil {
		t.Fatal(err)
	}
	if existing, err := c.UsersForRole(ctx, admin.SuperAdminRole); err != nil || len(existing) != 0 {
		t.Fatal("fixture requires no existing superadmin members", existing, err)
	}
	rc := redis.NewClient(&redis.Options{Addr: "127.0.0.1:6379", Password: "local-dev-only-redis-password"})
	defer rc.Close()
	sessions, err := redissession.New(rc, "r4:normalization:")
	if err != nil {
		t.Fatal(err)
	}
	svc, err := admin.NewService(identity.NewService(db), c, sessions, repo, admin.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.AddPermissionForRole(ctx, admin.SuperAdminRole, "/*", ".*"); err != nil {
		t.Fatal(err)
	}
	account, err := svc.CreateAccount(ctx, identity.CreateAccountInput{Identity: identity.Identity{Username: fmt.Sprintf("r4admin_%d", time.Now().UnixNano())}, DisplayName: "Round4 invariant", Password: "round4-test-password", Status: identity.StatusActive}, []string{admin.SuperAdminRole}, admin.Actor{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		_, _ = db.DB().Exec("DELETE FROM authorization_casbin_rules WHERE v0=?", account.ID)
		_, _ = db.DB().Exec("DELETE FROM identity_password_credentials WHERE account_id=?", account.ID)
		_, _ = db.DB().Exec("DELETE FROM identity_accounts WHERE account_id=?", account.ID)
	}()
	if _, err := svc.SetAccountEnabled(ctx, account.ID, false, admin.Actor{}); !errors.Is(err, admin.ErrProtectedRole) {
		t.Fatal("canonical guard failed", err)
	}
	padded := " " + account.ID + " "
	oldRoles, oldErr := e.RolesForUser(ctx, padded)
	newRoles, newErr := c.RolesForUser(ctx, padded)
	t.Logf("Engine roles=%v err=%v; Coordinator roles=%v err=%v", oldRoles, oldErr, newRoles, newErr)
	_, operationErr := svc.SetAccountEnabled(ctx, padded, false, admin.Actor{})
	var status string
	if err := db.DB().QueryRowContext(ctx, "SELECT status FROM identity_accounts WHERE account_id=?", account.ID).Scan(&status); err != nil {
		t.Fatal(err)
	}
	if !errors.Is(operationErr, admin.ErrProtectedRole) || status != "active" {
		t.Fatalf("last-admin invariant: error=%v status=%s; want protected error and active", operationErr, status)
	}
}
```
