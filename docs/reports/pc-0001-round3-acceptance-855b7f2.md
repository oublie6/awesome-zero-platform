# PC-0001 Round 3 独立回归验收报告

日期：2026-12-13；执行者：Codex；候选结论：**FAIL**。

R2-01 至 R2-05 的原始直接触发场景均有修复证据；本轮扩展检查确认 **3 项 P2**：Nacos 最后有效更新丢失、直接 Coordinator 写入可复活已删除角色、合法单连接池下角色操作自阻塞。当前候选不建议确立为独立验收合格的稳定开发基线。未确认 P0/P1，不等于证明不存在。PC-0001 仍为 `in_progress`；本报告不修改 Goal，也不实现修复。

## 1. 受验版本、方法和环境

- 仓库：`oublie6/awesome-zero-platform`；授权分支：`platform-core`。
- 唯一受验源码：`855b7f2def3c63d3b4635306e0c1fd6223fb6442`；tree：`fd64030e3c21ba076ea7f2c1842651c232bab1c0`。
- 核心修复：`99363233a06dece12af2b59e887795211f19547d`；简单性原则：`ee5ac755113e0b3b9dcb7806d91c6163ba63371f`。
- 对比 Round 2 基线 `b52c7b41ec9a8a8875f875a0b50743afa0b8f43d`：29 文件，1537 additions、579 deletions，含历史报告和原则文档。逐项检查受影响生产实现、调用者、现有测试、文档和依赖；报告文件没有当作修复源码。
- 阅读候选 AGENTS、current Goal、现有 principles（该分支只有 05 页面，无 README/01—04）、两轮历史报告、架构 overview、Admin、named resources，以及相关公开接口和实际应用接线。main 的游戏实现不迁入、不修改。候选分支 AGENTS 和本轮 objective 明确覆盖默认 main 工作流。
- 原工作区停在旧 `platform-core` 提交 `51db3a2`，保留 `clients/admin-web/test-results/` 和 `clients/fair-doudizhu-cocos/` 两处原有未跟踪目录。没有清理、覆盖、纳入提交或假称干净同步 checkout。采用授权的不可变源码/API 路径：fetch/ls-remote 核实候选，git archive 临时副本执行验收，最终仅新增本报告。
- 本地 Go 1.25.8 linux/amd64：`/opt/goal0042-toolchain/go/bin/go`。测试均 `GOMAXPROCS=2 -p 1 -parallel 1`，编译、依赖启动和重型测试顺序执行，复用已有 Go module/build cache。
- 专用容器：MySQL `5.7.44`（256 MiB、临时数据目录、utf8mb4_unicode_ci）、Redis `8.8.0-alpine3.23`（128 MiB）；标签 `codex.acceptance=pc0001-round3`，使用候选完整 schema 和开发测试凭证。没有接入既有应用、游戏或生产服务。
- 采用上一轮已验证的容器网络命名空间方式：`nsenter -t <本轮MySQL PID> -n`，Redis 与其共享网络；不依赖本机 Docker published loopback 的异常转发。不把 namespace 中的本地测试描述为生产部署。
- 补充验收文件仅位于 `/tmp/pc0001-round3`，未修改生产代码、原有测试、历史报告、schema、CI、原则或 Goal。补充用例的 fixture 曾遗漏 sqlConn 初始化和 Identity DisplayName，分别导致测试自身 nil pointer/输入校验失败，已仅修正新建临时用例并重新执行；不列为产品缺陷。

## 2. 精确 SHA 的 CI 和证据复用

[CI #1693 / Run 49132791703](https://github.com/oublie6/awesome-zero-platform/actions/runs/49132791703) 的 `ci/full=success`。读取全部 Job 结果与日志，checkout 为候选完整 SHA。**8/8 Job 成功：7 个验证 Job、1 个汇总 Job**。

| Job | ID | 当前 CI 证据及边界 |
|---|---:|---|
| unit | 151139595118 | standalone boundary、tidy、goctl、48 routes、format、全包单测、指定安全/资源包 race、build、Kustomize/Compose 通过 |
| integration | 151139595262 | schema/seed，明确执行 `APP_API_INTEGRATION=1 go test -count=1 -p 1 -parallel 1 -tags=integration ./...`；真实 MySQL/Redis，casbinmysql 0.202s、identity 0.226s |
| external_integration | 151141212474 | `PC_EXTERNAL_TESTS=1` 的 PostgreSQL/Kafka/Nacos `TestExternal.*Real`；Nacos 8.222s；真实有效→无效拒绝→恢复与退订/重订阅是稳定序列 smoke |
| secure_envelope | 151139595386 | TS 测试及 TS→Go 向量成功；不重跑未受影响的完整 HPKE |
| admin_web | 151139595402 | TypeScript/Vite build、输入清洁检查通过；不是浏览器交互证据 |
| log_integration | 151139595451 | 真实 buffered log pipeline 通过；没有本地重启 ELK |
| runtime | 151141898394 | 日志明确 `production container HTTP/WS and HTTPS/WSS hardening runtime acceptance passed` |
| report | 151142769256 | 汇总成功；不把失败诊断步骤 skipped 误作关键门禁跳过 |

复用 [Round 2 报告](pc-0001-round2-acceptance-b52c7b4.md) 的未受影响 SQL 20 场景脱敏矩阵、Redis Session DB4/span/epoch 和普通资源生命周期证据。当前 diff 没有改动这些底层实现；新 Casbin 读写事务另有本轮 trace/rollback 测试。按照 objective 不机械重跑 SQL20、完整 HPKE、Admin build、ELK 和整套容器 runtime。真实 Nacos 本轮只复用候选 CI，本地确定性 fake 仅证明适配器协议，不冒充真实 SDK 故障压力。

## 3. R2-01—R2-05 复验结论

| 原缺陷 | 直接场景 | 扩展判断 |
|---|---|---|
| R2-01 P1 未确认策略发布 | **PASS**：独立重建三次版本冲突，确认 enforcer 指针未替换、local=1/known=7、Enforce fail closed、Ping 不清错；稳定 reload 后恢复；现有 `TestUnconfirmedPolicyNeverGrants` 通过 | 原发布漏洞已修；事务失败/版本回退/重试恢复/immutable 返回值及真实双实例有进一步证据。尚未穷尽所有真实网络故障 |
| R2-02 P2 validator 退订死锁 | **PASS**：历史公开 unsubscribe 原始复现原样重建；新 `Client.Close` 重入也通过；旧 unsubscribe 不取消新 owner | 不能给整个 Nacos 模块签 PASS：R3-01 是本次锁外校验后 generation 合并语义的确定性缺陷 |
| R2-03 P2 缓存取消串扰 | **PASS**：真实 Redis 下 canceled follower 及时退出、leader 取消不影响 live follower、取消目标不被后台写入；补充超时/退出/重开/独立副本通过 | 成熟 singleflight 的实际源码语义和资源上界已审查。不是强制中断任意忽略 context 的 Go 函数 |
| R2-04 P1 删除后残余权限 | **PASS**：真实 MySQL+Redis ACL `-del`；角色删除成功、元数据不存在、删除重试成功、同名重建不继承权限；孤儿规则重建清理通过 | 正常 Admin 路径修复成立；直接 Coordinator 仍可在删除后重新写孤儿权限和成员（R3-02），锁使用存在 R3-03 |
| R2-05 P3 负缓存无 jitter | **PASS**：正负写入都调用同一 go-zero mathx.Unstable；真实 Redis 各 8 个 TTL 范围检查、纳秒 TTL 不变永久缓存、取消/loader 错误不生成负缓存 | 不以样本必须碰巧出现不同 TTL 判断通过；非固定行为来自实际源码和公式；未声称做过同步过期压力 benchmark |

旧测试的 API/内部结构已变化时，保持原观察语义而适配 fixture：Casbin 增加 RR 事务期望，缓存 loader 接收共享 context，singleflight 等待者屏障采用 pinned 库实际进入等待后的 `Done` 观察。没有把 SQL mock 次数或私有 barrier 类型变化误报为生产回归。原 Nacos 公开用例无需改生产接口即可重跑。

## 4. 新发现和集中根因

### R3-01 — P2：无效事件错误淘汰最后有效更新

- 位置：`server/foundation/nacos/subscriber.go:58`、`:61`、`:69`—`:75`、`:122`—`:132`。
- 场景 A：已发布 v1。v2 有效，validator 进入后由 channel 阻塞；随后 invalid 回调先返回 false；放行 v2 validator。**实际保留 v1，丢失应保留的最后有效 v2**。
- 场景 B：SDK `ListenConfig` 安装期间同步回调 v2，再回调 invalid；返回后补读 v1。pending 只保留 invalid；v2 从未被校验/发布，最终仍是 v1。
- 预期：invalid 不成为配置，也不使最后一份有效更新凭空消失。旧 catch-up 不覆盖新事件与“保留最新有效配置”需要分别维持；不能用一个观测 generation 同时代表最新有效提交。
- 根因：观测无效事件也递增 generation，慢的有效 candidate 因 `generation != s.generation` 被拒绝；安装 pending 单槽同样只留下最后一次原始观察。两种复现合并为一个根因，不分别凑缺陷数。
- 证据：`TestRound3SlowValidFollowedByInvalid`、`TestRound3InstallValidFollowedByInvalid` 均得 `got "v1" want v2`；Race 模式各重复三次稳定 FAIL，无 DATA RACE。
- 影响：客户端可一直使用比最后有效配置更旧的参数，直到再收到一次有效事件。不是接受无效配置，不推导未测的安全事故。相较 Round 2，这是锁外并行校验/安装缓冲路径需要补齐的语义。
- 建议：在窄适配器中明确观测代次与有效提交代次；仅凭未通过验证的事件不能使已观察有效候选永久失效。安装缓冲也需保持 last-good 语义。保留锁外 validator、避免自锁和通知串行，不能简单撤销 generation 或重新在生命周期锁内执行外部回调。

### R3-02 — P2：直接 Coordinator 路径仍可复活不存在的角色授权

- 位置：`server/platform/authz/adapter/casbinmysql/coordinator.go:28`—`:43`、`:64`—`:79`、`:98`—`:105`；Admin 存在性校验位于 `server/platform/admin/admin.go:425`、`:516`、`:546`，没有覆盖 Coordinator 的直接写入口。
- 实际部署依据：`server/apps/app-api/internal/bootstrap/bootstrap.go:243`—`:256` 将同一个 Coordinator 接到 authz Service 的 PolicyManager、AuthzAdmin 和 Admin。不是只测试一个未部署的内部 Engine。
- 触发：通过真实 Admin 创建并删除空成员普通角色，查询 MySQL 确认 metadata 不存在。Admin.ReplaceRolePermissions 正确返回 NotFound。随后调用公开 Coordinator.AddPermissionForRole(deletedRole) 和 AddRoleForUser(UUID subject, deletedRole)。
- 实际：两次修改都 `true/nil`；直接 Enforce(subject, `/r3/private`, GET) 为 **true/nil**。即使串行且共享 advisory lock，合法先后顺序 delete→write 仍能产生孤儿权限和成员。不是 Redis 传播延迟、旧本地策略或脏读。
- 预期：本轮“所有实际部署授权写入口均协调并校验角色存在性”的约束必须成立，或由明确且受限的公开合同区分允许绕开 Admin 的低层能力；当前同一公开部署对象没有实现这个限制。
- 根因：锁只串行化操作，不能代替 durable role existence 检查。Admin 校验很好地保护 HTTP 用例，但 Coordinator 的另一组写入口没有等价约束。现有 `TestRoleDeleteAndRecreateWithUnavailableCache` 甚至使用直接 Coordinator 写入孤儿来模拟“合同外”数据，这不能证明公开 Coordinator 已被关闭。
- 证据：`TestRound3CoordinatorRejectsDeletedRole`，真实 MySQL/Redis；Race 模式三次均 `grant=true/<nil> bind=true/<nil> allowed=true/<nil>`。
- 范围/级别：P2，符合 objective 明确要求的直接调用路径缺口；测试 subject 是合成 UUID，未创建/登录真实账号，也**没有证明未经授权 HTTP 用户可以直接调用 Coordinator**，故不升格为已证实的远程越权/P1。Admin HTTP 的存在性保护通过。
- 同类：ReplacePermissionsForRole、ReplaceRolesForUser、ReplaceRawRules 也直接转到 Engine；只查锁遗漏不能覆盖该根因。Engine 嵌入暴露亦应检查。
- 建议：收敛实际部署的写合同，令存在性检查与写入处于同一现有协调范围；通过所有者公开接口/注入窄检查实现，不能让 authz 直接查询 Admin 私有表，不能为了验收新增通用 SDK 或跨模块事务。

### R3-03 — P2：advisory lock 占住唯一连接，角色操作等待自己

- 位置：`server/foundation/database/advisory_lock.go:37`—`:41`、`:62`；`server/platform/admin/mysqlstore/superadmin_lock.go:13`；`server/platform/admin/admin.go:335`—`:354`；配置允许范围 `server/foundation/database/database.go:147`—`:151`。
- 条件：合法 MySQL `MaxOpenConns=1, MaxIdleConns=1`（无需并发请求）；执行新纳入锁的 Admin.CreateRole。
- 实际：WithAdvisoryLock 以 db.Conn 占住唯一连接并 GET_LOCK；callback 的 GetRole/策略读取/创建仍从同一 sql.DB 另取连接，无法获得。500ms 请求超时后返回 `context deadline exceeded`，池 WaitCount=1。并不是 MySQL 不可用；同一 fixture 建立 Engine 与普通查询已成功。
- 预期：公开允许配置能执行正常操作，或在启动明确拒绝不能满足锁资源需求的配置；不能正常启动却令所有相关请求等待自身到超时。
- 证据：`TestRound3CreateRoleOneConnectionPool`；Race 三次均稳定复现约 0.52s。错误后 InUse=0，说明本用例退出清理成功；不声称发生连接泄漏。
- 来源：锁帮助器本身是继承风险，本轮将锁扩展到所有角色生命周期，新增暴露于原可独立执行的角色创建等路径；不是宣称锁实现完全由本次引入。
- 同类：pool 更大时，多个等待 GET_LOCK 的请求也占连接，可能挤压锁持有者执行 SQL 所需容量；此扩大情形是源码风险，**没有将其宣称为已实测的默认池死锁**。ctx reentry 避免重复 GET_LOCK，但不会把保留连接交给 callback。
- 建议：明确锁连接/执行连接的预算与所有权，采用最小的有界协调/容量保护或启动约束；保留跨实例协调和取消清理。仅把超时增大或只建议用户配更多连接无法证明高竞争下不会耗尽。释放错误目前被忽略，连接丢失后的锁安全仍需独立故障验证。

## 5. 重要覆盖和边界

### 授权快照、失败和生命周期

- 版本和规则在同一 `sql.LevelRepeatableRead, ReadOnly:true` 事务读取，首个一致性 SELECT 建立 MVCC 视图；在隔离 Enforcer 构建后再次读 durable version，最多三次尝试，成功后在 stateMu 内一次发布指针/版本/可信状态。已读取完整实现，不用 mock 声称 MySQL 实际隔离级别已做 wire-level 截获。
- 独立三次冲突测试、版本回退和恢复、begin/version/rules/commit/confirm 五类失败均 PASS；失败不替换原指针且 Enforce 返回 unavailable。Ping 不清除失败。返回 RawRule、Explain.Values 修改不改变 active policy。Explain 一次捕获一个 active 指针。
- 新增四组 SQLMock：clustered true/false × commit error/commit 成功后 reload 失败。已知不可信期间拒绝授权；重复同一已持久化命令，即使 transform 是 no-op，也重载并恢复，PASS。commit error 模拟“服务端可能已提交”的后续 DB 状态，不声称已实际注入网络不明确提交。
- 真实 MySQL 多 Engine：通知收敛、错频道漏通知由 poll 修复、并发两组写不丢、New/Start 之间撤权，四项全部 PASS。Engine 的非集群写也走版本化事务，真实角色 fixture 使用非集群 Engine 验证。
- HTTP RequireAuthorization 与 Admin protected 都在 Enforce error 时终止，不执行 handler；现有 WS 每帧安全边界是 authn/Identity authority，当前没有独立 Casbin 授权分支，不能伪称每帧都调用 Casbin。后台没有发现另一条隐式强制忽略错误的授权路径。
- lifecycleMu→adminMu→stateMu 的方向明确；worker 不反取 lifecycleMu；读者仅短暂捕获指针。Start 重复、Close/cancel 原测试/当前 CI 继续适用；本轮本地没有再做 Round 2 五轮 Start/Close 压力。watcher 重连与旧 hint 过滤已审源码；真实 Redis kill/restart 未专项重做。
- EngineInfo 先取 stateSnapshot，再 snapshotRules，诊断字段不承诺单次原子快照，重载间可能取得不同时间的 count；未证明授权放行漏洞，不另列同级缺陷，也不把诊断与授权强行描述为完全同一线性化快照。

### Nacos

- 历史补读覆盖、有效/无效/重复 catch-up、安装/Close 屏障、慢旧有效不能覆盖新有效、public unsubscribe、old unsubscribe、新 Client.Close 重入、通知中递归新更新最终收敛均有本地 PASS。
- 独立订阅失败 ownership 测试：Listen 失败可重建；Cancel 失败返回 error、保留 owner 并拒绝替换，避免旧清理误删新 SDK key，PASS。这是 adapter fake 的边界，不是假称服务端故障注入。
- pinned go-zero v1.10.2 `configurator.go:65`—`:154`：构造先 load、再 AddListener，onChange 同步读取/解析/Store，用户 listeners 另开 GoSafe；串行通知有实际意义。Nacos SDK v2.3.6 `config_client.go:87`—`:108` 为每个回调启动 goroutine，慢 validator 与新事件可以实际重叠；`:297`—`:356` 按 DataID/Group/namespace key 管 cacheMap；Cancel 删除 key；CloseClient 在 mutex 内 Shutdown/cancel，并不等价同步 drain 全部用户回调。
- validator 已在内部 mu/lifecycle 外。安装期间缓存事件可避免 SDK 同步调用 validator→Close 自锁，但 pending 语义有 R3-01。Close 设置 closed 后阻止未提交 validator；已经进入 listener 的通知不 drain，不能认证“退订返回后任何已开始的 go-zero parse 绝不发布”。该边界需在后续修复/合同说明保留。

### Cache、Identity 与角色

- 真实 Redis：leader/follower 分别取消、loader 五秒超时、单等待者取消使任务退出且不生成负缓存、新请求重新加载、panic 在调用者可 recover 后同 key 正常加载、十个等待者一次 loader、不同 key 独立、嵌套 map/slice 对象独立、损坏 JSON 回填、非指针拒绝、loader error 不缓存，均 PASS。
- 全部等待者取消的语义既审查 singleflight counter，也新增两个等待者的真实 Redis 屏障测试：先取消 A 时 loader 存活，取消 B 后 loader 收到取消，然后新请求能重启；另有单等待者退出和分别取消/存活测试。没有将其包装成“所有人数排列及完成/cancel 同时发生的边界均穷尽”。返回前再次检查 caller ctx，能够拒绝取消调用者的结果交付。
- Identity 四个实际 cache loader 均使用 loadCtx，未再闭包捕获原始请求。profile cache 可陈旧、cache-aside 并发失效后旧回填仍是既有语义；安全状态/credential/provider 使用 fresh authority。没有提出分布式事务式缓存一致性新要求。
- Admin 元数据已移除 cache，`NewCached` 保留为明确兼容 shim；原 ACL 拒绝 DEL 的直接角色缺陷通过。真实 repository 注入一次 metadata DeleteRole 失败后，策略已撤、元数据仍在，恢复后删除/重建无历史权限，PASS。
- 双实例 Admin 的 DeleteRole→ReplaceRolePermissions / ReplaceAccountRoles / 带初始角色 CreateAccount：A 保持共同锁并完成删除，查询真实 MySQL processlist 确认 B 处于 `User lock`，再释放 A；三条 B 写路径均 NotFound，PASS。不是只根据 goroutine 启动或固定 sleep 推断发生了竞争。
- 真实 utf8mb4_unicode_ci 下：UUID role code 拒绝；大小写别名创建冲突；大小写不规范 permission 赋予被拒；带空格/大小写 DeleteRole 使用 canonical code 清除其向父角色的 hierarchy；系统角色大写别名仍 protected，PASS。
- 删除仍会拒绝有成员/入边的角色，不把该既有合同误解为必须强制删除全部成员。clearRoleRules 同时过滤 p subject、g subject/target；权限撤销失败会在 metadata delete 前返回，源码顺序正确。
- 禁用后的 session revoke 失败、重复禁用继续 revoke、enable 前 revoke 失败阻断、密码 reset 前后 revoke，现有 Admin 单测和本轮 Race 通过。Identity 的全部原有真实 integration 与 race 通过；另补真实 MySQL + 故障 cache backend：CreateAccount/UpdateProfile/Disable/Enable 的 durable 提交均不因 DEL 错误误报失败；故意给普通 GetAccountByID 返回 stale active account，VerifyPassword 仍拒绝已禁用账号；ResetPassword 后旧口令拒绝、新口令成功，Race PASS。四条 generic 错误日志不含注入错误的 synthetic-private-marker；不冒称真实 Redis ACL 版 Identity 故障。

## 6. 历史 F01—F05 防退化

| 编号 | 结论及证据 |
|---|---|
| F01 startup/version | 本地真实双 Engine 启动撤权、SQLMock 连续推进、失败不推进和独立不可信快照测试 PASS；不再把 readiness 当作唯一授权闸门 |
| F02 catch-up | 旧补读覆盖直接缺陷 PASS；本轮新 R3-01 独立列示，不能概括整个 Nacos 无时序问题 |
| F03 SQL redaction | 底层未改，复用 Round 2 20 场景及 error identity 证据；本轮新读写事务的 cleanup/span 测试本地通过，未关闭 tracing |
| F04 Redis tracing | 底层/Session 接线未改，复用 Round 2 DB4/session/native spans 和候选 CI；不声称本地重跑全部 collector 或真实 OTLP |
| F05 ACL/owner | 当前真实两个 ACL 的 WHOAMI、跨 key 拒绝、关闭 A 后 A 不可用/B 继续工作，PASS；没有重引入地址级全局池；取消/TTL 单独检查，不互相替代 |

## 7. 简单性、可读性与新依赖

1. **Casbin 明显改善**：删除 applyRawRules/restoreRawRules/上下文注入 adapter 及集群/非集群双写路径，改成单一 durable mutation 和 isolated candidate；stateMu 是现有锁，指针/版本/错误集中发布，没有引入大框架。保留 local/known version 是表达“已知陈旧”的必要状态，不因两个字段而判重复。全部构建/事务读按策略总量 O(n)，本轮没有 throughput/large-policy benchmark，不认证性能预算。
2. **Nacos 各状态有真实用途，但不变量仍有缺口**：lifecycle 管 SDK 安装/移除，mu 管值/代次，notifying/notifyPending 管 go-zero 同步解析；不能仅凭 flag 数量判复杂，也不能为减少 flag 去掉同步保护。R3-01 具体证明 observed generation 与 accepted generation 概念混用，安装 pending 丢失历史有效 candidate。建议用最小明确状态语义修正，而非通用事件框架/无界队列。必须同时保留关闭重入和 last-good。
3. **Singleflight 复用合理**：不再自建等待计数/共享取消并发框架；reflect.New 仅用于既有 any destination 的独立结果分配，不是插件系统；JSON 解码到各 caller 解释了副本所有权。五秒边界与 loader ctx 合同明确。
4. **Admin 简化有收益但所有权合同未收拢**：删除无实际收益的角色/资源 cache，复用既有锁、revoke-before-delete，不引入 Saga/Outbox。clearRoleRules 与 Engine.DeleteRole 都表达 role rule 过滤，前者作为 Admin 公共端口编排有目的；不因少量重复建议直接越权访问别模块数据。但存在性检查只有 Admin 一处、另一 deployed 写入口却绕过，R3-02 是具体合同/认知成本，不能用“共享锁”掩盖。
5. **锁资源过程可读却不完整**：reserve/GET_LOCK/defer release 可直接跟踪；R3-03 表明 reentrant context 只解决锁名重入，未说明 callback 第二条连接需求。修复应补资源预算/边界，不叠加无依据的协调层。
6. `NewCached` 虽忽略 cache，但明确服务现有调用者/测试兼容，不能未经评估删除；未发现必须另立 P3/P4 的纯风格问题。除三个功能缺陷外，本轮不以行数、文件数或偏好签“设计失败”。

新增依赖 **resenje.org/singleflight v0.4.3**：已核实 go.mod/go.sum 和本机实际下载源码；go 1.18 module，无额外外部 module 依赖；LICENSE 为 BSD 三条款，分发需保留声明。Go 1.25.8 实际选用 context.WithoutCancel（withoutcancel_go121.go），保留 leader values、移除 deadline/cancel；Group.Do 建 shared cancel，最后 waiter 离开取消并移除 call；loader goroutine recover 为 panicError，在等待调用者重新 panic，退出后可重新同 key 工作。项目再叠五秒 work timeout，未用 WithoutCancel 创建无期限数据库任务。此窄依赖解决 go-zero 当前 singleflight 不可取消等待的确切缺口，未增加 Redis owner/pool。许可证与源审查通过不等于做过全面供应链安全审计。

## 8. 实际执行记录

命令均在 `/tmp/pc0001-round3/server`，`go` 指 pinned 路径，前缀 `GOMAXPROCS=2`；真实依赖命令另加 `nsenter -t <own MySQL PID> -n`、`APP_API_INTEGRATION=1`。

```sh
go test -count=1 -p 1 -parallel 1 \
  ./foundation/cache ./foundation/nacos \
  ./platform/authz/adapter/casbinmysql ./platform/admin ./platform/identity
```

首次原候选五包均 PASS（cache .029s、nacos .024s、casbinmysql .041s、admin .039s、identity .139s），在补充文件加入前执行。

```sh
go test -count=1 -p 1 -parallel 1 -tags=integration \
  -run 'Test(Cluster|Owned|RoleDelete)' -v \
  ./foundation/cache ./platform/authz/adapter/casbinmysql ./platform/admin/mysqlstore
```

真实集成：cache .036s、Casbin .356s、Admin store .098s，所有选中测试均 PASS，无 skip；含四个 cluster 场景、两个 owned cache 场景、ACL 拒绝 DEL 角色生命周期。

```sh
go test -count=1 -p 1 -parallel 1 -v \
  ./platform/authz/adapter/casbinmysql ./platform/admin ./platform/identity

go test -race -count=1 -p 1 -parallel 1 -tags=integration \
  -skip 'TestRound3(SlowValid|InstallValid|CoordinatorRejects|CreateRoleOne)' \
  ./foundation/cache ./foundation/nacos ./platform/authz/adapter/casbinmysql \
  ./platform/admin/... ./platform/identity
```

全部 PASS；第二条包耗时依次 cache 6.141s、nacos 1.159s、casbinmysql 1.938s、admin 1.054s、mysqlstore 1.262s、identity 3.622s。明确排除的四个反证测试随后单独执行，而不是删除/隐藏失败。

```sh
go test -race -count=1 -p 1 -parallel 1 -tags=integration \
  -run 'Test(Round2|Round3)' \
  -skip 'TestRound3(SlowValid|InstallValid|CoordinatorRejects|CreateRoleOne)' -v \
  ./foundation/cache ./foundation/nacos ./platform/admin/mysqlstore

go test -race -count=1 -p 1 -parallel 1 -run '^TestRound3' -v \
  ./platform/authz/adapter/casbinmysql

go test -race -count=3 -p 1 -parallel 1 -tags=integration \
  -run '^TestRound3(SlowValid|InstallValid|CoordinatorRejects|CreateRoleOne)' -v \
  ./foundation/nacos ./platform/admin/mysqlstore
```

第一条：cache 6.141s、nacos 1.145s、mysqlstore 1.253s 全 PASS，包含历史原始 Nacos 两个复现、十路单飞、副本/错误/超时、metadata fail/retry、真实 MySQL lock waiter 三条双实例路径。第二条 1.151s PASS，包含五类读失败、持续冲突/回退/恢复/返回对象隔离、四组提交/重试用例。第三条 **FAIL**：两个 Nacos 用例和两个 Admin 用例各三次相同反证，包耗时 .092s/1.932s，无 DATA RACE。

另执行 `TestRound3RoleNamespacesAndHierarchy`（Race，1.243s PASS）；Identity `TestRound3CommittedIdentityIgnoresAuxiliaryInvalidation`（Race，1.321s PASS）在 DisplayName fixture 修正后重跑；日志只有 generic committed-write cache invalidation failed，不含注入的私密 marker。基础、重点和回归 Race 的范围均明确；没有将 skip 的外部集成当成本地 PASS。

## 9. 未执行、证据限制和后续交接

- 没有本地重新部署 Nacos/PostgreSQL/Kafka；真实集成复用精确候选 CI。本轮 Nacos 重入、无效更新时序、失败归属来自确定性 fake + Race，SDK 实际固定版本源码单独查验。
- 未执行真实进程 kill 于撤权/metadata-delete 间、真实事务 commit 断线、advisory lock 连接 kill/RELEASE_LOCK 失败、Redis 重启后的 watcher reconnection、长期并发 goroutine/heap 耐久、大策略性能或持续配置风暴。metadata 失败和 ambiguous commit 已做窄 fault simulation，但不替代这些实机故障。
- 双实例并发实际覆盖权限替换/成员绑定/带角色开户；Delete/Create、Raw Policy、hierarchy 的跨实例竞争未逐一实机执行；相同锁/存在性校验已审源码，顺序的重建/层级/case/UUID 有实测。直接 Coordinator 缺口已有充分反证，不继续无目标排列穷举，也不将未测组合签 PASS。
- 取消与结果完成同时发生的全部排列、异构类型共享同 key、所有非法 destination、所有 SDK shutdown 与活动 callback 组合未穷尽；不存在要求任意 Go loader 可被强杀的验收标准。
- HTTP error 处理、WS 当前 authn 边界已审源码；没有本地重跑“故障授权引擎 + 已建立 WS + HTTP”的整套 live fault fixture。不得用当前 CI 的正常 runtime 成功冒充该故障组合 PASS。
- DM8 官方驱动、Kafka Consumer/SASL/TLS、Spring OpenFeign 双向、实际 Kubernetes observability/PVC、生产安全/HA 仍是已知后续范围，不计为本轮 FAIL 原因。未使用真实生产凭证/设备/集群；没有真实 WeChat SDK 交互或生产发布结论。
- 三个共同根因分别交回 ChatGPT 修复；修复应保持 module-owned data、窄公共合同、现有最终一致性模型、go-zero First、资源上界和简单性原则。Codex 不在验收中代为改代码或降低断言。

**基线决定：FAIL，不建议签稳定基线。** 已修复的两项历史 P1 不抹去，但三个 P2 仍影响正确性/实际工程约束。下一候选只需围绕三个根因及关联路径补齐修复/测试，再按整体验收约定确认新的精确 SHA；本报告不代表 PC-0001 开发完成。


## 10. 补充结果、完整性和交付

`TestRound3AllWaitersCancelThenRestart`：两个等待者先后取消的真实 Redis + Race 屏障复验 PASS；先取消 A 时 loader 不退出，取消最后等待者 B 后收到 cancel，新请求同 key 正常重启。

原 archive 内 291 个普通文件逐字节比较未变；仅新增下列 6 个临时补充测试。临时用例 gofmt 不触碰原文件。本报告为唯一发布文件；报告提交父节点必须为受验 SHA，发布前再次核实远端，fast-forward + expected SHA，禁止 force。报告提交不改变受验生产源码，也不把 CI 证据偷换到报告提交。

专用容器、临时候选副本和补充测试在报告及复现代码保留后清理；原工作区两个未跟踪目录保留。未修改 main、生产代码、原有测试、历史报告、CI、原则或 Goal。

## 附录：独立补充用例

以下是本轮实际使用的新建临时文件，仅作为报告可重建的证据，不加入源码包。依赖候选现有 test helper；在精确候选副本按路径重建，执行第 8 节命令。反证测试的正确产品预期保持为断言，因此当前候选执行应 FAIL，不能反转断言制造绿灯。

### server/foundation/cache/round3_acceptance_test.go

```go
//go:build integration

package cache

import (
	"context"
	"errors"
	"fmt"
	"github.com/redis/go-redis/v9"
	"os"
	"testing"
	"time"
)

func TestRound3CacheBoundaries(t *testing.T) {
	if os.Getenv("APP_API_INTEGRATION") != "1" {
		t.Skip("disposable Redis required")
	}
	r := redis.NewClient(&redis.Options{Addr: "127.0.0.1:6379", Password: "local-dev-only-redis-password"})
	defer r.Close()
	ctx := context.Background()
	prefix := fmt.Sprintf("r3:%d:", time.Now().UnixNano())
	b := newOwnedModelBackend(r, ModelConfig{TTL: time.Minute, NotFoundTTL: time.Minute}, errModelNotFound)
	t.Run("all-canceled-restart", func(t *testing.T) {
		c, cancel := context.WithCancel(ctx)
		entered, exited := make(chan struct{}), make(chan struct{})
		done := make(chan error, 1)
		key := prefix + "cancel"
		var v string
		go func() {
			done <- b.TakeCtx(c, &v, key, func(work context.Context, target any) error {
				close(entered)
				<-work.Done()
				close(exited)
				return errModelNotFound
			})
		}()
		<-entered
		cancel()
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
		select {
		case <-exited:
		case <-time.After(time.Second):
			t.Fatal("loader not canceled")
		}
		if n := r.Exists(ctx, key).Val(); n != 0 {
			t.Fatal("cancellation cached negative")
		}
		if err := b.TakeCtx(ctx, &v, key, func(_ context.Context, target any) error { *target.(*string) = "restart"; return nil }); err != nil || v != "restart" {
			t.Fatal(v, err)
		}
	})
	t.Run("bounded-work", func(t *testing.T) {
		var v string
		started := time.Now()
		err := b.TakeCtx(ctx, &v, prefix+"timeout", func(work context.Context, _ any) error {
			deadline, ok := work.Deadline()
			if !ok || time.Until(deadline) > modelLoadTimeout {
				t.Error("missing bounded deadline")
			}
			<-work.Done()
			return work.Err()
		})
		if !errors.Is(err, context.DeadlineExceeded) || time.Since(started) > 7*time.Second {
			t.Fatal(err, time.Since(started))
		}
	})
	t.Run("panic-cleanup", func(t *testing.T) {
		func() {
			defer func() {
				if recover() == nil {
					t.Error("panic swallowed")
				}
			}()
			var v string
			_ = b.TakeCtx(ctx, &v, prefix+"panic", func(context.Context, any) error { panic("synthetic panic") })
		}()
		var v string
		if err := b.TakeCtx(ctx, &v, prefix+"panic", func(_ context.Context, d any) error { *d.(*string) = "recovered"; return nil }); err != nil || v != "recovered" {
			t.Fatal(v, err)
		}
	})
	t.Run("nested-copy-corruption-and-destination", func(t *testing.T) {
		type item struct{ Names []string }
		key := prefix + "nested"
		var a, bv item
		if err := b.TakeCtx(ctx, &a, key, func(_ context.Context, d any) error { d.(*item).Names = []string{"a"}; return nil }); err != nil {
			t.Fatal(err)
		}
		if err := b.TakeCtx(ctx, &bv, key, func(context.Context, any) error { return errors.New("unexpected load") }); err != nil {
			t.Fatal(err)
		}
		a.Names[0] = "mutated"
		if bv.Names[0] != "a" {
			t.Fatal("shared nested memory")
		}
		if err := b.TakeCtx(ctx, item{}, key, func(context.Context, any) error { return nil }); err == nil {
			t.Fatal("nonpointer accepted")
		}
		if err := r.Set(ctx, key, "{broken", time.Minute).Err(); err != nil {
			t.Fatal(err)
		}
		if err := b.TakeCtx(ctx, &a, key, func(_ context.Context, d any) error { d.(*item).Names = []string{"fixed"}; return nil }); err != nil || a.Names[0] != "fixed" {
			t.Fatal(a, err)
		}
	})
	t.Run("ttl-and-failure", func(t *testing.T) {
		for _, negative := range []bool{false, true} {
			for i := 0; i < 8; i++ {
				key := fmt.Sprintf("%sttl:%v:%d", prefix, negative, i)
				var v string
				err := b.TakeCtx(ctx, &v, key, func(_ context.Context, d any) error {
					if negative {
						return errModelNotFound
					}
					*d.(*string) = "positive"
					return nil
				})
				if negative && !errors.Is(err, errModelNotFound) || !negative && err != nil {
					t.Fatal(err)
				}
				ttl := r.PTTL(ctx, key).Val()
				if ttl < 56*time.Second || ttl > 64*time.Second {
					t.Fatal("ttl outside ±5% with execution allowance", ttl)
				}
			}
		}
		tiny := newOwnedModelBackend(r, ModelConfig{TTL: time.Nanosecond, NotFoundTTL: time.Nanosecond}, errModelNotFound)
		var v string
		_ = tiny.TakeCtx(ctx, &v, prefix+"tiny", func(context.Context, any) error { return errModelNotFound })
		if ttl := r.PTTL(ctx, prefix+"tiny").Val(); ttl == -time.Millisecond {
			t.Fatal("permanent tiny negative")
		}
		boom := errors.New("loader failed")
		err := b.TakeCtx(ctx, &v, prefix+"error", func(context.Context, any) error { return boom })
		if !errors.Is(err, boom) || r.Exists(ctx, prefix+"error").Val() != 0 {
			t.Fatal("error cached", err)
		}
	})
}

func TestRound3CacheConcurrentKeysAndCopies(t *testing.T) {
	if os.Getenv("APP_API_INTEGRATION") != "1" {
		t.Skip("disposable Redis required")
	}
	r := redis.NewClient(&redis.Options{Addr: "127.0.0.1:6379", Password: "local-dev-only-redis-password"})
	defer r.Close()
	b := newOwnedModelBackend(r, ModelConfig{TTL: time.Minute, NotFoundTTL: time.Second}, errModelNotFound)
	key := fmt.Sprintf("r3:many:%d", time.Now().UnixNano())
	entered, release := make(chan struct{}), make(chan struct{})
	done := make(chan error, 10)
	type object struct{ M map[string]string }
	values := make([]object, 10)
	go func() {
		done <- b.TakeCtx(context.Background(), &values[0], key, func(_ context.Context, d any) error {
			close(entered)
			<-release
			d.(*object).M = map[string]string{"k": "v"}
			return nil
		})
	}()
	<-entered
	for i := 1; i < 10; i++ {
		joined := &joinedContext{Context: context.Background(), joined: make(chan struct{})}
		go func(i int) {
			done <- b.TakeCtx(joined, &values[i], key, func(context.Context, any) error { return errors.New("duplicate database load") })
		}(i)
		select {
		case <-joined.joined:
		case <-time.After(time.Second):
			close(release)
			t.Fatal("waiter not registered")
		}
	}
	var other string
	if err := b.TakeCtx(context.Background(), &other, key+":other", func(_ context.Context, d any) error { *d.(*string) = "independent"; return nil }); err != nil {
		close(release)
		t.Fatal(err)
	}
	close(release)
	for i := 0; i < 10; i++ {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	values[0].M["k"] = "changed"
	for i := 1; i < 10; i++ {
		if values[i].M["k"] != "v" {
			t.Fatal("shared mutable map", i)
		}
	}
}

func TestRound3AllWaitersCancelThenRestart(t *testing.T) {
	if os.Getenv("APP_API_INTEGRATION") != "1" {
		t.Skip("disposable Redis required")
	}
	r := redis.NewClient(&redis.Options{Addr: "127.0.0.1:6379", Password: "local-dev-only-redis-password"})
	defer r.Close()
	b := newOwnedModelBackend(r, ModelConfig{TTL: time.Minute, NotFoundTTL: time.Second}, errModelNotFound)
	ctx := context.Background()
	a, stopA := context.WithCancel(ctx)
	defer stopA()
	bc, stopB := context.WithCancel(ctx)
	defer stopB()
	joined := &joinedContext{Context: bc, joined: make(chan struct{})}
	entered, exited := make(chan struct{}), make(chan struct{})
	aDone, bDone := make(chan error, 1), make(chan error, 1)
	key := fmt.Sprintf("r3:all:%d", time.Now().UnixNano())
	var va, vb string
	go func() {
		aDone <- b.TakeCtx(a, &va, key, func(work context.Context, _ any) error {
			close(entered)
			<-work.Done()
			close(exited)
			return work.Err()
		})
	}()
	<-entered
	go func() {
		bDone <- b.TakeCtx(joined, &vb, key, func(context.Context, any) error { return errors.New("duplicate load") })
	}()
	<-joined.joined
	stopA()
	if err := <-aDone; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	select {
	case <-exited:
		t.Fatal("canceled loader with live waiter")
	default:
	}
	stopB()
	if err := <-bDone; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	select {
	case <-exited:
	case <-time.After(time.Second):
		t.Fatal("all callers gone but loader alive")
	}
	if err := b.TakeCtx(ctx, &va, key, func(_ context.Context, d any) error { *d.(*string) = "new work"; return nil }); err != nil || va != "new work" {
		t.Fatal(va, err)
	}
}
```

### server/foundation/nacos/round2_original_acceptance_test.go

```go
package nacos

import (
	"errors"
	"github.com/nacos-group/nacos-sdk-go/v2/clients/config_client"
	"github.com/nacos-group/nacos-sdk-go/v2/vo"
	"testing"
	"time"
)

type round2ConfigSDK struct {
	config_client.IConfigClient
	raw      string
	listener func(string, string, string, string)
	canceled int
}

func (f *round2ConfigSDK) GetConfig(vo.ConfigParam) (string, error) { return f.raw, nil }
func (f *round2ConfigSDK) ListenConfig(p vo.ConfigParam) error      { f.listener = p.OnChange; return nil }
func (f *round2ConfigSDK) CancelListenConfig(vo.ConfigParam) error  { f.canceled++; return nil }
func (f *round2ConfigSDK) CloseClient()                             {}

func TestRound2OldUnsubscribeDoesNotCancelNew(t *testing.T) {
	f := &round2ConfigSDK{raw: "v1"}
	c := &Client{config: f}
	_, old, err := NewConfigCenter[string](c, "id", "g", "json", func(string) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := NewConfigCenter[string](c, "id", "g", "json", func(string) error { return nil }); err == nil {
		t.Fatal("duplicate accepted")
	}
	if err := old(); err != nil {
		t.Fatal(err)
	}
	next, closeNext, err := NewConfigCenter[string](c, "id", "g", "json", func(string) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	defer closeNext()
	if err := old(); err != nil {
		t.Fatal(err)
	}
	if f.canceled != 1 {
		t.Fatal("old unsubscribe canceled replacement")
	}
	f.listener("", "g", "id", "v2")
	if got, _ := next.GetConfig(); got != "v2" {
		t.Fatalf("replacement lost update: %q", got)
	}
}

func TestRound2ValidatorCanUnsubscribeWithoutDeadlock(t *testing.T) {
	f := &round2ConfigSDK{raw: "v1"}
	c := &Client{config: f}
	var unsubscribe func() error
	_, stop, err := NewConfigCenter[string](c, "id", "g", "json", func(s string) error {
		if s == "stop" {
			if err := unsubscribe(); err != nil {
				return err
			}
			return errors.New("stop watching")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	unsubscribe = stop
	done := make(chan struct{})
	go func() { f.listener("", "g", "id", "stop"); close(done) }()
	select {
	case <-done:
	case <-time.After(250 * time.Millisecond):
		t.Fatal("validator calling returned unsubscribe deadlocks inside subscriber locks")
	}
}
```

### server/foundation/nacos/round3_acceptance_test.go

```go
package nacos

import (
	"errors"
	"github.com/nacos-group/nacos-sdk-go/v2/vo"
	"testing"
	"time"
)

func TestRound3SlowValidFollowedByInvalid(t *testing.T) {
	entered, release, finished := make(chan struct{}), make(chan struct{}), make(chan struct{})
	s := &validatedSubscriber{value: "v1", validate: func(v string) bool {
		if v == "v2" {
			close(entered)
			<-release
		}
		return v != "invalid"
	}}
	go func() { defer close(finished); s.applyWatch("v2", func() {}) }()
	<-entered
	s.applyWatch("invalid", func() {})
	close(release)
	<-finished
	got, _ := s.Value()
	if got != "v2" {
		t.Fatalf("last valid update lost: got %q want v2", got)
	}
}

func TestRound3InstallValidFollowedByInvalid(t *testing.T) {
	r := scheduledReader{
		listen: func(p vo.ConfigParam) error {
			p.OnChange("", "", "", "v2")
			p.OnChange("", "", "", "invalid")
			return nil
		},
		get:    func(vo.ConfigParam) (string, error) { return "v1", nil },
		cancel: func(vo.ConfigParam) error { return nil },
	}
	s := &validatedSubscriber{client: r, value: "v1", validate: func(v string) bool { return v != "invalid" }}
	defer s.Close()
	if err := s.AddListener(func() {}); err != nil {
		t.Fatal(err)
	}
	got, _ := s.Value()
	if got != "v2" {
		t.Fatalf("installation discarded last valid update: got %q want v2", got)
	}
}

func TestRound3PublicValidatorClosesClient(t *testing.T) {
	f := &lifecycleConfigSDK{fakeConfigReader: fakeConfigReader{raw: "v1"}}
	c := &Client{config: f}
	_, stop, err := NewConfigCenter[string](c, "id", "g", "json", func(raw string) error {
		if raw == "stop" {
			return c.Close()
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	done := make(chan struct{})
	go func() { f.listener("", "g", "id", "stop"); close(done) }()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("Client.Close reentry deadlocked")
	}
	if _, _, err := NewConfigCenter[string](c, "id", "g", "json", func(string) error { return nil }); err == nil {
		t.Fatal("closed client reused")
	}
}
func TestRound3ReentrantNotificationConverges(t *testing.T) {
	s := &validatedSubscriber{value: "v1", validate: func(string) bool { return true }}
	calls := 0
	var listener func()
	listener = func() {
		calls++
		if calls == 1 {
			s.applyWatch("v3", listener)
		}
	}
	s.applyWatch("v2", listener)
	got, _ := s.Value()
	if got != "v3" || calls != 2 {
		t.Fatal(got, calls)
	}
}

type round3FailSDK struct {
	lifecycleConfigSDK
	cancelError bool
	listenError bool
}

func (f *round3FailSDK) CancelListenConfig(p vo.ConfigParam) error {
	if f.cancelError {
		return errors.New("synthetic cancel failure")
	}
	return f.lifecycleConfigSDK.CancelListenConfig(p)
}
func (f *round3FailSDK) ListenConfig(p vo.ConfigParam) error {
	if f.listenError {
		return errors.New("synthetic listen failure")
	}
	return f.lifecycleConfigSDK.ListenConfig(p)
}
func TestRound3SubscriptionFailureOwnership(t *testing.T) {
	f := &round3FailSDK{lifecycleConfigSDK: lifecycleConfigSDK{fakeConfigReader: fakeConfigReader{raw: "v1"}}, listenError: true}
	c := &Client{config: f}
	if _, _, err := NewConfigCenter[string](c, "id", "g", "json", func(string) error { return nil }); err == nil {
		t.Fatal("listen failure ignored")
	}
	f.listenError = false
	_, stop, err := NewConfigCenter[string](c, "id", "g", "json", func(string) error { return nil })
	if err != nil {
		t.Fatal("failed install ownership not released", err)
	}
	f.cancelError = true
	if err := stop(); err == nil {
		t.Fatal("cancel failure ignored")
	}
	if _, _, err := NewConfigCenter[string](c, "id", "g", "json", func(string) error { return nil }); err == nil {
		t.Fatal("replacement accepted after failed cancellation")
	}
	f.cancelError = false
	c.Close()
}
```

### server/platform/admin/mysqlstore/round3_acceptance_test.go

```go
//go:build integration

package mysqlstore

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"github.com/google/uuid"
	"github.com/oublie6/awesome-zero-platform/server/foundation/database"
	"github.com/oublie6/awesome-zero-platform/server/platform/admin"
	"github.com/oublie6/awesome-zero-platform/server/platform/authn/adapter/redissession"
	"github.com/oublie6/awesome-zero-platform/server/platform/authz"
	"github.com/oublie6/awesome-zero-platform/server/platform/authz/adapter/casbinmysql"
	"github.com/oublie6/awesome-zero-platform/server/platform/identity"
	"github.com/redis/go-redis/v9"
	"os"
	"strings"
	"testing"
	"time"
)

func round3Fixture(t *testing.T, decorate ...func(*Store) admin.Repository) (*admin.Service, *Store, *casbinmysql.Coordinator, *sql.DB) {
	t.Helper()
	if os.Getenv("APP_API_INTEGRATION") != "1" {
		t.Skip("disposable dependencies required")
	}
	cfg := database.Config{Addr: "127.0.0.1:3306", Database: "awesome_zero_platform", User: "app_local", Password: "local-dev-only-mysql-password", ParseTime: true}
	cfg.Prepare()
	h, err := database.Open(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { h.Close() })
	r := redis.NewClient(&redis.Options{Addr: "127.0.0.1:6379", Password: "local-dev-only-redis-password"})
	t.Cleanup(func() { r.Close() })
	repo, err := New(h.DB())
	if err != nil {
		t.Fatal(err)
	}
	engine, err := casbinmysql.New(h.DB())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { engine.Close() })
	c, err := casbinmysql.NewCoordinator(engine)
	if err != nil {
		t.Fatal(err)
	}
	sessions, err := redissession.New(r, "round3:sessions:")
	if err != nil {
		t.Fatal(err)
	}
	var selected admin.Repository = repo
	if len(decorate) > 0 {
		selected = decorate[0](repo)
	}
	svc, err := admin.NewService(identity.NewService(h), c, sessions, selected, admin.Config{})
	if err != nil {
		t.Fatal(err)
	}
	return svc, repo, c, h.DB()
}
func TestRound3CoordinatorRejectsDeletedRole(t *testing.T) {
	svc, repo, c, _ := round3Fixture(t)
	ctx := context.Background()
	role := "r3_deleted_" + fmt.Sprint(time.Now().UnixNano())
	subject := uuid.NewString()
	t.Cleanup(func() { c.DeleteUser(ctx, subject); c.DeleteRole(ctx, role); repo.DeleteRole(ctx, role) })
	if _, err := svc.CreateRole(ctx, admin.Role{Code: role, DisplayName: "R3"}, admin.Actor{}); err != nil {
		t.Fatal(err)
	}
	if err := svc.DeleteRole(ctx, role, admin.Actor{}); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.GetRole(ctx, role); !errors.Is(err, admin.ErrNotFound) {
		t.Fatal("role not deleted", err)
	}
	if err := svc.ReplaceRolePermissions(ctx, role, []authz.Permission{{Resource: "/r3/private", Action: "GET"}}, admin.Actor{}); !errors.Is(err, admin.ErrNotFound) {
		t.Fatal("admin guard missing", err)
	}
	granted, grantErr := c.AddPermissionForRole(ctx, role, "/r3/private", "GET")
	bound, bindErr := c.AddRoleForUser(ctx, subject, role)
	allowed, enforceErr := c.Enforce(ctx, subject, "/r3/private", "GET")
	if granted || bound || allowed {
		t.Fatalf("deleted role resurrected via deployed coordinator: grant=%v/%v bind=%v/%v allowed=%v/%v", granted, grantErr, bound, bindErr, allowed, enforceErr)
	}
}
func TestRound3CreateRoleOneConnectionPool(t *testing.T) {
	svc, repo, c, db := round3Fixture(t)
	db.SetMaxIdleConns(1)
	db.SetMaxOpenConns(1)
	role := "r3_pool_" + fmt.Sprint(time.Now().UnixNano())
	t.Cleanup(func() {
		db.SetMaxOpenConns(4)
		c.DeleteRole(context.Background(), role)
		repo.DeleteRole(context.Background(), role)
	})
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	_, err := svc.CreateRole(ctx, admin.Role{Code: role, DisplayName: "R3 pool"}, admin.Actor{})
	if err != nil {
		t.Fatalf("role creation consumes its own only connection: err=%v waits=%d inuse=%d", err, db.Stats().WaitCount, db.Stats().InUse)
	}
}

type round3FailDelete struct {
	*Store
	fail bool
}

func (r *round3FailDelete) DeleteRole(ctx context.Context, code string) error {
	if r.fail {
		return errors.New("injected metadata delete failure")
	}
	return r.Store.DeleteRole(ctx, code)
}
func TestRound3RoleMetadataFailureRetry(t *testing.T) {
	var failing *round3FailDelete
	svc, repo, c, _ := round3Fixture(t, func(r *Store) admin.Repository { failing = &round3FailDelete{Store: r, fail: true}; return failing })
	ctx := context.Background()
	role := "r3_partial_" + fmt.Sprint(time.Now().UnixNano())
	t.Cleanup(func() { c.DeleteRole(ctx, role); repo.DeleteRole(ctx, role) })
	if _, err := svc.CreateRole(ctx, admin.Role{Code: role, DisplayName: "Partial"}, admin.Actor{}); err != nil {
		t.Fatal(err)
	}
	if err := svc.ReplaceRolePermissions(ctx, role, []authz.Permission{{Resource: "/r3/private", Action: "GET"}}, admin.Actor{}); err != nil {
		t.Fatal(err)
	}
	if err := svc.DeleteRole(ctx, role, admin.Actor{}); err == nil {
		t.Fatal("injected failure not observed")
	}
	if _, err := repo.GetRole(ctx, role); err != nil {
		t.Fatal("metadata unexpectedly gone", err)
	}
	if allowed, err := c.Enforce(ctx, role, "/r3/private", "GET"); err != nil || allowed {
		t.Fatal("partially deleted role still grants", allowed, err)
	}
	failing.fail = false
	if err := svc.DeleteRole(ctx, role, admin.Actor{}); err != nil {
		t.Fatal("retry failed", err)
	}
	if _, err := svc.CreateRole(ctx, admin.Role{Code: role, DisplayName: "Recreated"}, admin.Actor{}); err != nil {
		t.Fatal(err)
	}
	if allowed, err := c.Enforce(ctx, role, "/r3/private", "GET"); err != nil || allowed {
		t.Fatal("recreated role inherited", allowed, err)
	}
}
func TestRound3TwoInstanceAdminDeleteThenAssign(t *testing.T) {
	a, repo, ca, _ := round3Fixture(t)
	b, _, _, dbB := round3Fixture(t)
	for _, operation := range []string{"permissions", "membership", "create-account"} {
		t.Run(operation, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
			defer cancel()
			role := "r3_race_" + fmt.Sprint(time.Now().UnixNano())
			if _, err := a.CreateRole(ctx, admin.Role{Code: role, DisplayName: "Race"}, admin.Actor{}); err != nil {
				t.Fatal(err)
			}
			defer func() { ca.DeleteRole(context.Background(), role); repo.DeleteRole(context.Background(), role) }()
			deleted, release := make(chan struct{}), make(chan struct{})
			aDone, bDone := make(chan error, 1), make(chan error, 1)
			go func() {
				aDone <- repo.WithSuperAdminLock(ctx, func(lockCtx context.Context) error {
					if err := a.DeleteRole(lockCtx, role, admin.Actor{}); err != nil {
						return err
					}
					close(deleted)
					<-release
					return nil
				})
			}()
			select {
			case <-deleted:
			case err := <-aDone:
				t.Fatal(err)
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			go func() {
				switch operation {
				case "permissions":
					bDone <- b.ReplaceRolePermissions(ctx, role, []authz.Permission{{Resource: "/r3/race", Action: "GET"}}, admin.Actor{})
				case "membership":
					bDone <- b.ReplaceAccountRoles(ctx, uuid.NewString(), []string{role}, admin.Actor{})
				case "create-account":
					_, err := b.CreateAccount(ctx, identity.CreateAccountInput{}, []string{role}, admin.Actor{})
					bDone <- err
				}
			}()
			// Inspect actual MySQL waiter state before releasing A, rather than assuming
			// a goroutine start or sleep proves B has attempted the cross-instance lock.
			ticker := time.NewTicker(5 * time.Millisecond)
			defer ticker.Stop()
			waiting := false
			for !waiting {
				var n int
				err := dbB.QueryRowContext(ctx, "SELECT COUNT(*) FROM information_schema.processlist WHERE STATE = 'User lock'").Scan(&n)
				if err != nil {
					close(release)
					<-aDone
					t.Fatal(err)
				}
				waiting = n > 0
				if !waiting {
					select {
					case <-ticker.C:
					case <-ctx.Done():
						close(release)
						<-aDone
						t.Fatal("no actual MySQL lock waiter")
					}
				}
			}
			close(release)
			if err := <-aDone; err != nil {
				t.Fatal(err)
			}
			if err := <-bDone; !errors.Is(err, admin.ErrNotFound) {
				t.Fatalf("deleted role assignment not rejected: %v", err)
			}
		})
	}
}

func TestRound3RoleNamespacesAndHierarchy(t *testing.T) {
	svc, repo, c, _ := round3Fixture(t)
	ctx := context.Background()
	code := "r3_case_" + fmt.Sprint(time.Now().UnixNano())
	parent := code + "_parent"
	defer func() {
		c.DeleteRole(ctx, code)
		c.DeleteRole(ctx, parent)
		repo.DeleteRole(ctx, code)
		repo.DeleteRole(ctx, parent)
	}()
	if _, err := svc.CreateRole(ctx, admin.Role{Code: uuid.NewString(), DisplayName: "UUID"}, admin.Actor{}); !errors.Is(err, admin.ErrConflict) {
		t.Fatal("UUID namespace not rejected", err)
	}
	for _, role := range []string{code, parent} {
		if _, err := svc.CreateRole(ctx, admin.Role{Code: role, DisplayName: "Namespace"}, admin.Actor{}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := svc.CreateRole(ctx, admin.Role{Code: strings.ToUpper(code), DisplayName: "Alias"}, admin.Actor{}); !errors.Is(err, admin.ErrConflict) {
		t.Fatal("collation alias created", err)
	}
	if err := svc.ReplaceRolePermissions(ctx, strings.ToUpper(code), []authz.Permission{{Resource: "/r3/alias", Action: "GET"}}, admin.Actor{}); !errors.Is(err, admin.ErrNotFound) {
		t.Fatal("noncanonical role granted", err)
	}
	if _, err := c.AddRoleForUser(ctx, code, parent); err != nil {
		t.Fatal(err)
	}
	if err := svc.DeleteRole(ctx, " "+strings.ToUpper(code)+" ", admin.Actor{}); err != nil {
		t.Fatal(err)
	}
	rules, err := c.ListRawRules(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, rule := range rules {
		for _, v := range rule.Values {
			if v == code {
				t.Fatal("hierarchy reference remains", rule)
			}
		}
	}
	if err := svc.DeleteRole(ctx, strings.ToUpper(admin.SuperAdminRole), admin.Actor{}); !errors.Is(err, admin.ErrProtectedRole) {
		t.Fatal("system alias bypassed protection", err)
	}
}
```

### server/platform/authz/adapter/casbinmysql/round3_acceptance_test.go

```go
package casbinmysql

import (
	"context"
	"errors"
	"fmt"
	"github.com/DATA-DOG/go-sqlmock"
	foundationdb "github.com/oublie6/awesome-zero-platform/server/foundation/database"
	"github.com/oublie6/awesome-zero-platform/server/platform/authz"
	"testing"
)

func TestRound3UnconfirmedSnapshotAndRecovery(t *testing.T) {
	db, m, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	version := func(v int) {
		m.ExpectQuery("SELECT version").WillReturnRows(sqlmock.NewRows([]string{"version"}).AddRow(v))
	}
	rows := func(allow bool) *sqlmock.Rows {
		r := sqlmock.NewRows([]string{"ptype", "v0", "v1", "v2", "v3", "v4", "v5"})
		if allow {
			r.AddRow("p", "user", "/private", "GET", "", "", "")
		}
		return r
	}
	snapshot := func(v int, allow bool) {
		m.ExpectBegin()
		version(v)
		m.ExpectQuery("SELECT ptype").WillReturnRows(rows(allow))
		m.ExpectCommit()
	}
	snapshot(1, false)
	version(1)
	e, err := New(db)
	if err != nil {
		t.Fatal(err)
	}
	old := e.enforcer
	for _, v := range []int{2, 4, 6} {
		snapshot(v, true)
		version(v + 1)
	}
	if err := e.reloadStablePolicy(context.Background(), 2); err == nil {
		t.Fatal("unstable reload accepted")
	}
	if e.enforcer != old {
		t.Fatal("unconfirmed candidate replaced active snapshot")
	}
	local, known, syncErr, _, _ := e.syncSnapshot()
	if local != 1 || known != 7 || syncErr == nil {
		t.Fatal(local, known, syncErr)
	}
	if allowed, err := e.Enforce(context.Background(), "user", "/private", "GET"); err == nil || allowed {
		t.Fatal("untrusted policy grants", allowed, err)
	}
	version(7)
	if err := e.Ping(context.Background()); err == nil {
		t.Fatal("Ping cleared failure")
	}
	snapshot(7, false)
	version(7)
	if err := e.reloadStablePolicy(context.Background(), 7); err != nil {
		t.Fatal(err)
	}
	if allowed, err := e.Enforce(context.Background(), "user", "/private", "GET"); err != nil || allowed {
		t.Fatal(allowed, err)
	}
	// Lower database versions cannot regress the confirmed snapshot.
	snapshot(6, true)
	if err := e.reloadStablePolicy(context.Background(), 0); err == nil {
		t.Fatal("version regression accepted")
	}
	if allow, err := e.Enforce(context.Background(), "user", "/private", "GET"); allow || err == nil {
		t.Fatal("regression did not fail closed")
	}
	snapshot(7, true)
	version(7)
	if err := e.reloadStablePolicy(context.Background(), 7); err != nil {
		t.Fatal(err)
	}
	// Returned raw values and explanation values must be detached from Enforcer.
	raw, err := e.ListRawRules(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	raw[0].Values[1] = "/mutated"
	ex, err := e.Explain(context.Background(), "user", "/private", "GET")
	if err != nil || !ex.Allowed {
		t.Fatal(ex, err)
	}
	ex.CandidateRules[0].Values[1] = "/mutated"
	if allow, err := e.Enforce(context.Background(), "user", "/private", "GET"); err != nil || !allow {
		t.Fatal("returned data mutated policy", allow, err)
	}
	if err := m.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
func TestRound3SnapshotFailures(t *testing.T) {
	for _, stage := range []string{"begin", "version", "rules", "commit", "confirm"} {
		t.Run(stage, func(t *testing.T) {
			db, m, err := sqlmock.New()
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			e := &Engine{db: db, sqlConn: foundationdb.WrapSqlConn(db)}
			base, err := e.buildSnapshot([]authz.RawRule{{PType: "p", Values: []string{"user", "/private", "GET"}}})
			if err != nil {
				t.Fatal(err)
			}
			e.publishSnapshot(base, 1)
			failure := errors.New("synthetic snapshot error")
			begin := m.ExpectBegin()
			if stage == "begin" {
				begin.WillReturnError(failure)
			} else {
				ver := m.ExpectQuery("SELECT version")
				if stage == "version" {
					ver.WillReturnError(failure)
					m.ExpectRollback()
				} else {
					ver.WillReturnRows(sqlmock.NewRows([]string{"version"}).AddRow(2))
					read := m.ExpectQuery("SELECT ptype")
					if stage == "rules" {
						read.WillReturnError(failure)
						m.ExpectRollback()
					} else {
						read.WillReturnRows(sqlmock.NewRows([]string{"ptype", "v0", "v1", "v2", "v3", "v4", "v5"}))
						commit := m.ExpectCommit()
						if stage == "commit" {
							commit.WillReturnError(failure)
						} else {
							m.ExpectQuery("SELECT version").WillReturnError(failure)
						}
					}
				}
			}
			if err := e.reloadStablePolicy(context.Background(), 1); !errors.Is(err, failure) {
				t.Fatal(err)
			}
			if e.enforcer != base {
				t.Fatal("failed candidate published")
			}
			if allow, err := e.Enforce(context.Background(), "user", "/private", "GET"); allow || err == nil {
				t.Fatal("failure not closed", allow, err)
			}
			if err := m.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestRound3CommittedMutationRetry(t *testing.T) {
	for _, clustered := range []bool{false, true} {
		for _, stage := range []string{"reload", "commit"} {
			t.Run(fmt.Sprintf("cluster=%v/%s", clustered, stage), func(t *testing.T) {
				db, m, err := sqlmock.New()
				if err != nil {
					t.Fatal(err)
				}
				defer db.Close()
				version := func(v int) {
					m.ExpectQuery("SELECT version").WillReturnRows(sqlmock.NewRows([]string{"version"}).AddRow(v))
				}
				rows := func(allow bool) *sqlmock.Rows {
					r := sqlmock.NewRows([]string{"ptype", "v0", "v1", "v2", "v3", "v4", "v5"})
					if allow {
						r.AddRow("p", "user", "/private", "GET", "", "", "")
					}
					return r
				}
				m.ExpectBegin()
				version(1)
				m.ExpectQuery("SELECT ptype").WillReturnRows(rows(false))
				m.ExpectCommit()
				version(1)
				e, err := New(db)
				if err != nil {
					t.Fatal(err)
				}
				e.clusterEnabled = clustered
				m.ExpectBegin()
				version(1)
				m.ExpectQuery("SELECT ptype").WillReturnRows(rows(false))
				m.ExpectExec("DELETE FROM authorization_casbin_rules").WillReturnResult(sqlmock.NewResult(0, 0))
				m.ExpectExec("INSERT INTO authorization_casbin_rules").WillReturnResult(sqlmock.NewResult(1, 1))
				m.ExpectExec("UPDATE authorization_policy_state").WillReturnResult(sqlmock.NewResult(0, 1))
				failure := errors.New("synthetic post-write failure")
				commit := m.ExpectCommit()
				if stage == "commit" {
					commit.WillReturnError(failure)
				} else {
					m.ExpectBegin().WillReturnError(failure)
				}
				changed, err := e.AddPermissionForRole(context.Background(), "user", "/private", "GET")
				if !errors.Is(err, failure) || changed != (stage == "reload") {
					t.Fatal(changed, err)
				}
				if allow, err := e.Enforce(context.Background(), "user", "/private", "GET"); allow || err == nil {
					t.Fatal("untrusted post-commit policy grants", allow, err)
				}
				// Assume the ambiguous commit did reach durable storage, then repeat the
				// exact command. A no-op durable transform must still repair local state.
				m.ExpectBegin()
				version(2)
				m.ExpectQuery("SELECT ptype").WillReturnRows(rows(true))
				m.ExpectRollback()
				m.ExpectBegin()
				version(2)
				m.ExpectQuery("SELECT ptype").WillReturnRows(rows(true))
				m.ExpectCommit()
				version(2)
				if changed, err := e.AddPermissionForRole(context.Background(), "user", "/private", "GET"); changed || err != nil {
					t.Fatal(changed, err)
				}
				if allow, err := e.Enforce(context.Background(), "user", "/private", "GET"); !allow || err != nil {
					t.Fatal(allow, err)
				}
				if err := m.ExpectationsWereMet(); err != nil {
					t.Fatal(err)
				}
			})
		}
	}
}
```

### server/platform/identity/round3_acceptance_test.go

```go
//go:build integration

package identity

import (
	"context"
	"errors"
	"fmt"
	foundationcache "github.com/oublie6/awesome-zero-platform/server/foundation/cache"
	"os"
	"testing"
	"time"
)

type round3FailInvalidation struct {
	recordingIdentityCache
	stale *Account
}

func (f *round3FailInvalidation) DelCtx(context.Context, ...string) error {
	return errors.New("synthetic-private-marker-invalidation")
}
func (f *round3FailInvalidation) TakeCtx(ctx context.Context, v any, key string, load func(context.Context, any) error) error {
	if f.stale != nil {
		*v.(*Account) = *f.stale
		return nil
	}
	return load(ctx, v)
}
func TestRound3CommittedIdentityIgnoresAuxiliaryInvalidation(t *testing.T) {
	if os.Getenv("APP_API_INTEGRATION") != "1" {
		t.Skip("disposable MySQL required")
	}
	s, db := newIntegrationService(t)
	f := &round3FailInvalidation{recordingIdentityCache: recordingIdentityCache{notFound: ErrAccountNotFound}}
	cache, err := foundationcache.NewModelCacheWithBackend(f, "r3:identity", ErrAccountNotFound)
	if err != nil {
		t.Fatal(err)
	}
	s.accounts.(*MySQLStore).cache = cache
	ctx := context.Background()
	account, err := s.CreateAccount(ctx, CreateAccountInput{Identity: Identity{Username: fmt.Sprintf("r3_id_%d", time.Now().UnixNano())}, DisplayName: "Round 3 identity", Password: "round3-test-password-123"})
	if err != nil {
		t.Fatal("committed create reported failure", err)
	}
	defer db.ExecContext(ctx, "DELETE FROM identity_accounts WHERE account_id=?", account.ID)
	defer db.ExecContext(ctx, "DELETE FROM identity_password_credentials WHERE account_id=?", account.ID)
	f.stale = &account
	display := "Updated despite cache failure"
	updated, err := s.UpdateProfile(ctx, account.ID, UpdateProfileInput{DisplayName: &display})
	if err != nil || updated.DisplayName != display {
		t.Fatal("committed profile reported failure", err)
	}
	disabled, err := s.DisableAccount(ctx, account.ID)
	if err != nil || disabled.Status != StatusDisabled {
		t.Fatal("committed disable reported failure", err)
	}
	stale, err := s.GetAccountByID(ctx, account.ID)
	if err != nil || stale.Status != StatusActive {
		t.Fatal("fixture did not supply stale profile", err)
	}
	if err := s.VerifyPassword(ctx, account.ID, "round3-test-password-123"); !errors.Is(err, ErrInvalidAccountState) {
		t.Fatal("stale profile authorized disabled account", err)
	}
	enabled, err := s.EnableAccount(ctx, account.ID)
	if err != nil || enabled.Status != StatusActive {
		t.Fatal("committed enable reported failure", err)
	}
	if err := s.ResetPassword(ctx, account.ID, "round3-new-password-123"); err != nil {
		t.Fatal(err)
	}
	if err := s.VerifyPassword(ctx, account.ID, "round3-test-password-123"); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatal("old password accepted", err)
	}
	if err := s.VerifyPassword(ctx, account.ID, "round3-new-password-123"); err != nil {
		t.Fatal(err)
	}
}
```
