# PC-0001 Round 2 独立回归验收报告

日期：2026-12-13；执行者：Codex；结论：**FAIL**。

原五项缺陷的直接触发场景已有修复证据，但扩展验收发现 **2 项 P1、2 项 P2、1 项 P3**。当前 SHA 不建议签署为独立验收合格的稳定开发基线。PC-0001 整体仍为 `in_progress`，本报告不修改 Goal，不实现修复。

## 1. 候选、范围与环境

- 仓库：`oublie6/awesome-zero-platform`，分支 `platform-core`。
- 唯一受验源码：`b52c7b41ec9a8a8875f875a0b50743afa0b8f43d`，tree `d646efef8b35a84dac5d13630c2ec8ef2f8433f4`。
- 修复提交：`eca860358132f7ce0f7481b69e9712da8736213c`；候选再修改一处 Nacos 测试 gofmt 对齐。对比 Round 1 `51db3a2997070178eb01161fe1b5156fca2c1aab` 的全部差异：24 文件、1416 additions、121 deletions，包含上轮报告、修复说明和测试。未把报告提交当作源码修复。
- 已完整读取候选 AGENTS.md、current Goal、Round 1 报告及相关架构、缓存所有权说明；检查所有受影响生产文件、接口、测试、应用接线及依赖库实现。未重审无关历史 Goal。
- 现有工作区在 platform-core 旧提交，保留 `clients/admin-web/test-results/`、`clients/fair-doudizhu-cocos/` 两处原有未跟踪目录；未覆盖、清理或纳入提交。通过 `git fetch origin platform-core`、`git ls-remote` 核实候选，使用 `git archive` 得到临时精确副本；不声称原工作区已成为干净候选 checkout。按分支 AGENTS.md 授权的不可变源码/API 流程，只发布本报告。
- 本地 Go：`/opt/goal0042-toolchain/go/bin/go`，Go 1.25.8 linux/amd64。所有 Go 测试 `GOMAXPROCS=2 -p 1 -parallel 1`，编译、测试串行。主机约 8 GiB RAM、无 swap；仍按低并发执行。
- 只创建带 `codex.acceptance=pc0001-round2` 标签的专用容器：MySQL 5.7.44（256 MiB 上限）、Redis 8.8.0-alpine3.23（每个 128 MiB 上限）。数据库从候选完整 schema 新建，仅使用测试凭证。没有连接已有游戏/生产服务、Kubernetes 或生产凭证。
- 本机 Docker 发布端口虽可 TCP 建连但 Redis 应答不可用；改为 `nsenter -t <本轮容器PID> -n` 在本轮容器网络命名空间执行测试。Identity/Authn 原有集成 fixture 硬编码 loopback 和开发测试密码，因此为它们另建同网络命名空间 Redis，调整本轮 MySQL 测试账号密码以匹配 fixture；**没有修改原有测试**。
- 未修改生产代码、原有测试、CI、历史报告、工程规范或 Goal。新增验收用例全部只在临时候选副本。

## 2. 精确候选 CI 证据与复用

[CI #1689 / Run 49101952230](https://github.com/oublie6/awesome-zero-platform/actions/runs/49101952230) 对候选 `b52c7b4` 的 commit status 为 `ci/full=success`。读取全部 Job 结果与完整日志，checkout 日志证明受验 SHA。共 **8/8 Job 成功：7 个验证 Job、1 个汇总 Job**。

| Job | ID | 证据及边界 |
|---|---:|---|
| unit | 151041877685 | 边界、tidy、goctl 生成、48 路由、gofmt、全包单测、受影响模块 race、build、Kustomize/Compose 通过 |
| integration | 151041877617 | 明确运行 `APP_API_INTEGRATION=1 go test -count=1 -p 1 -parallel 1 -tags=integration ./...`；cache 0.011s、casbinmysql 0.205s、identity 0.304s、authn 0.324s，真实 MySQL/Redis 服务与 schema 已建立；不是 unit 默认跳过模式 |
| external_integration | 151043249007 | `PC_EXTERNAL_TESTS=1` 的 PostgreSQL/Kafka/Nacos 三包真实集成；Nacos 8.418s；源码包含配置初始化→有效更新→无效拒绝→恢复、重复订阅拒绝、退订后重新构造并读取最新值 |
| admin_web | 151041877483 | TypeScript/Vite build 成功；只复用，不冒充浏览器交互 |
| secure_envelope | 151041877615 | 5 项 TS 测试、TS→Go 向量成功；未受本轮修改影响 |
| log_integration | 151041877653 | 实际 Filebeat→Kafka→go-stash→ES 合成日志通过；未重新部署本地 ELK |
| runtime | 151043956451 | `production container HTTP/WS and HTTPS/WSS hardening runtime acceptance passed` |
| report | 151044614757 | 全部 needs 必须为 success 才发布 ci/full；不把 skipped 视作通过 |

CI 非 verbose 集成日志只能证明相关包在启用 fixture 时整体通过，不能直接显示每个测试名。本轮因此独立执行了真实 `TestClusterStartupReloadsRevokedPolicy`、`TestOwnedModelCacheACLIsolation`、`TestNativeClientSessionRoundTrip` 并取得各自 PASS，而非仅依靠包级绿灯。真实 Nacos 当前仅复用上述精确 SHA CI，不声称本地重跑。

Round 1 未受影响的中台边界、48 HTTP 路由、HPKE、Admin build、HTTP/WSS、容器和日志 pipeline 证据继续适用，并有本候选 CI 补充。没有机械重复无关构建。CI 全绿不能覆盖下文新增反证。

## 3. F01—F05 逐项复验

| 原编号 | 直接复现结果 | 扩展验收结论 |
|---|---|---|
| F01 Casbin 启动版本错配 | 原场景独立重建 PASS；真实 MySQL 双 Engine 在 New/Start 间撤权 PASS；连续版本推进到稳定 v2 的现有单测 PASS；reload 失败不推进 localVersion PASS | **部分修复，不能整体签 PASS**：R2-01 证明失败的 reload 仍发布未经确认的 allow，readiness 失败不能拦截 Enforce |
| F02 Nacos 补读覆盖 watch | 原确定性复现原样重建 PASS；有效/无效/重复事件 generation 测试 PASS；订阅安装与关闭顺序测试 PASS；旧 unsubscribe 不取消新订阅的独立用例 PASS | 旧覆盖缺陷已修；**本模块仍有 R2-02 回调重入死锁**。纯 validator 的正常路径不被指控会死锁 |
| F03 SQL 追踪私密错误 | Round 1 MySQL1062 marker 测试 PASS；独立 20 子场景覆盖五种 SQL 方法×direct/prepared×有父/全局 provider，全部 PASS；事务 Session redaction PASS | **本次 SQL span 泄露复验通过**。保留 errors.Is/As、真实 sqlx 路径，未关闭全部追踪。不是对所有业务日志内容作无条件认证 |
| F04 原生 Session Redis 子 span | Round 1 GET 失败路径复现 PASS；现有 redaction 回归 PASS；真实 DB4 会话 Create/Get/GetForAccount/Rotate/List/RevokeByAccount 路径与 span marker 检查 PASS，DB0 反查 epoch 不存在 | **原缺陷复验通过**。捕获 get/set/pipeline/watch/watch.rotate/scan/incr/del，父 TraceID 保留，无合成私密 key/session/digest 出现在所查遥测字段 |
| F05 同地址不同 ACL 复用 | 真实 Redis `ACL WHOAMI` 逐用户一致，A 读 B 的 key 得到权限拒绝；A 关闭后自身 cache 不可用，B 继续命中；错误绑定拒绝、JSON/`*` 格式、损坏回填、正缓存 TTL、singleflight 正常拷贝有对应检查 | **池隔离直接缺陷已修，扩展行为未合格**：R2-03 取消串扰、R2-04 失效失败后的角色权限残留、R2-05 负缓存 TTL 抖动差异。Model Cache 所有权不再列为未来待办 |

F01 原测试原本只期待 Start 读一次 version。重建时仅在临时用例增加修复后实际需要的“加载 v2 空策略、再读 v2”两项 SQL mock 期望，保持同一语义：New 加载旧 allow→另一实例撤权→Start→readiness 成功且不再 allow。未把 mock 调用数量改变误报为生产缺陷。原私有 Close 调度会与新的同步等待协议冲突，改用候选安装屏障测试检查正确关闭顺序，不降低检查标准。

## 4. 新发现缺陷

“新发现”包括本次修复引入及本轮明确检查出的保留问题，下面逐项区分，避免冒充全部是新引入回归。未发现具有充分证据的 P0；不等于证明不存在 P0。

| 编号 | 级别 | 结论 | 主要证据 |
|---|---|---|---|
| R2-01 | P1 | Casbin reload 尚未确认就替换活动策略，重试耗尽后已知不可信 allow 仍可执行 | sqlmock 确定性版本推进、readiness失败、Enforce仍true |
| R2-02 | P2 | Nacos validator 同步调用公开退订函数会自锁，并阻塞整个 Client 生命周期 | 公开 NewConfigCenter 与其返回 close 函数的确定性回调复现 |
| R2-03 | P2 | Model Cache singleflight 混用请求取消，取消的 follower 不及时返回，存活 follower 接收 leader 的 context.Canceled | 专用真实 Redis + 控制 loader/并发屏障的两个复现 |
| R2-04 | P1 | 角色 SQL 删除提交后缓存 DEL 失败，权限清理被跳过，重试无效，重建同名角色继承旧权限 | 真实 MySQL+Redis ACL 拒绝 DEL，实际 Admin service/Repository/Casbin 端到端 |
| R2-05 | P3 | 新 owned backend 对负缓存不再应用 TTL 抖动 | 当前 source 与精确 go-zero v1.10.2 旧行为对照 |

### R2-01：未确认策略不应进入活动授权路径

- 位置：`server/platform/authz/adapter/casbinmysql/cluster.go:330`、`:333`、`:338`、`:351`；授权入口 `engine.go:86`。
- 触发：已有确认 v1 deny。后台同步读取 v2 allow，但读取结束版本已是 v3 revoke；再试读 v4 allow/v5 revoke、v6 allow/v7 revoke，三次均冲突并耗尽重试。后版本读取失败/取消也有同类发布顺序。
- 实际：每次 `e.enforcer.LoadPolicy()` 先替换活动 enforcer，后置版本确认只是更新统计状态。失败保留 localVersion=1 并设置 syncErr，Ping 正确失败，但 Enforce 不检查这些状态，仍使用最后未确认的 v6 allow；独立测试得到 true。
- 预期：失败的候选 snapshot 不得替换已确认 deny，或在已知同步失败时授权入口必须 fail closed。readiness 只能影响后续路由，不能代替当前请求的授权检查。
- 证据：`TestRound2UnconfirmedReloadMustNotGrant` 精确验证三次前后版本冲突，断言 local=1/syncErr非空、Ping失败，随后 Enforce=true，测试 FAIL。
- 根因：版本标记现在正确了，但 **发布策略与确认版本的顺序仍不安全**；确认保护仅包住版本字段，没有包住实际服务的策略。
- 影响：运行中同步或主动写后 reload 的权限安全；可能持续到后续成功协调。**不是声称 Round 1 那个“永久错误标记已同步”仍原样存在，也不是把正常最终一致性传播窗口认作本缺陷**：这里是明确检测失败后继续发布不可信候选。
- 来源：本轮重载校验路径残留的授权安全缺口；原始启动错配测试已通过。
- 同类路径：Start、reloadCommittedVersion、reconcilePolicyVersion 共用 reloadStablePolicy，均需检查失败发布语义；Engine.Enforce/HTTP protected 未以该同步失败为准入闸门。
- 建议：先在非活动对象加载并确认，再发布策略与版本；或定义窄的同步失败授权保护。维持 module ownership 与现有超级管理员保护，不用跨模块表访问弥补。
- 回归：三次持续推进、后置查询失败、取消、版本回退、重试恢复；在直接 Enforce、真实 HTTP 以及已建立连接上验证失败期间不扩大权限。保持真实双副本启动撤权测试。

### R2-02：用户 validator 与内部锁发生重入死锁

- 位置：`server/foundation/nacos/subscriber.go:47`、`:54`、`:56`、`:97`；公开 closeSubscription 在同文件 `NewConfigCenter` 内持有 Client.configMu 调用 sub.Close。
- 触发：NewConfigCenter 已成功返回。某个更新需要停止订阅，用户 validator 同步调用返回的 unsubscribe 函数，再返回 validation error。当前公开合同没有声明 validator 不得调用生命周期 API。
- 实际：applyWatch 持有 update，applyLocked 持有 mu 调用 validator；unsubscribe 获取 configMu→lifecycle 后在同一个 sub.mu 上等待。validator 无法返回，watch 不退出，Client.Close/其他订阅管理也会受阻。
- 预期：公开回调与公开生命周期操作应有明确且可用的重入/取消协议，不能发生无界自锁；单纯文档未定义并不是证明线程安全。
- 证据：`TestRound2ValidatorCanUnsubscribeWithoutDeadlock` 使用真实公开工厂和返回 close，SDK 窄 fake 只提供监听回调；正常初始化 v1 后调用 stop 更新，250ms 内无法完成，FAIL。没有真实 Nacos 网络超时混杂。
- 根因：在不可重入 mutex 下调用外部函数，又允许外部函数回到同一锁链。
- 影响：仅限触发这种同步重入的使用方式；不声称无副作用的纯 validator 会触发。已确认死锁是接口级证据，不冒充真实 SDK 压力测试。
- 来源：validator 在 mu 下执行属于继承的实现风险；本轮新增 configMu/lifecycle 使 Client 范围阻塞链更明确。不是将它错误标作纯粹新引入。
- 同类路径：初始 validator 在 configMu 内执行；applyWatch/update 与 sub.Close 的等待关系；NewConfigCenter、unsubscribe、Client.Close 的外部回调/SDK调用边界。
- 建议：设计回调与生命周期串行协议，使用户函数不在造成重入自锁的内部临界区运行；保留 generation/last-good 顺序。不要只去掉锁而引入并发旧值覆盖；若需要限制回调合同，应明确提出而非默认为用户不能这样调用。
- 回归：validator 退订/关闭、不同 key初始化、关闭与更新并发；成功退订后重订阅、旧 close不取消新owner、Cancel失败后保留归属。

### R2-03：单飞结果共享与请求取消未隔离

- 位置：`server/foundation/cache/model_owned.go:46`、`:50`、`:51`、`:68`、`:90`、`:96`；所用 go-zero `core/syncx/singleflight.go` 的等待是 WaitGroup.Wait，无可取消等待接口。
- 场景 A：leader 的 DB loader 尚在执行，另一个相同 key 请求已经进入 singleflight 后取消。其 TakeCtx 不会因自己的 ctx 完成而退出，要等无关 leader 结束才到 :96。
- 场景 B：leader 的 ctx 被取消，其 loader 返回 context.Canceled；同 key但 context.Background 的存活 follower 直接在 :90 接收 leader 的取消错误，不运行自己的 loader、不恢复有效请求。
- 实际证据：专用真实 Redis 下 `TestRound2CanceledFollowerDoesNotWaitForLeader` 与 `TestRound2LeaderCancelDoesNotCancelLiveFollower` 均 FAIL；首个用例先等待200ms，释放 leader 后才收到 follower；第二个存活 follower 收到取消错误。
- 预期：取消应属于对应调用者，shared work 的生存期与等待者 ctx应有明确规则；不能用一个请求的取消表示另一个仍存活请求已取消。
- 根因：闭包捕获 leader 的 ctx，同时借用没有取消机制的 DoEx；ctx检查在等待之后，错误检查还先于 follower自己的 ctx检查。
- 影响：热 key 请求的超时、断连、服务端工作堆积和故障率；本轮没有用它推导未测量的吞吐/OOM结论。
- 来源：保留了旧 go-zero singleflight 的请求依赖特征，不声称是本轮独有的退化；新 owned backend 已拥有该行为，不能据此给本轮“调用者取消影响”检查签通过。
- 同类：正/负缓存miss、慢DB、损坏缓存回填；Identity与Admin都使用此 backend。十路正常并发与结果拷贝是独立检查，不能替代取消检查。
- 建议：为 shared work定义有界生命周期与可取消等待，隔离调用者取消；当 leader取消但仍有存活调用者时定义重取/恢复行为；保留单飞、结果隔离、资源上界，不引入无界后台 goroutine。
- 回归：leader/follower分别cancel/deadline、全部等待者退出、loader失败/恢复、并发类型与结果对象隔离；验证不会为退出的等待者保留无限工作。

### R2-04：缓存失效失败中断角色权限清理

- 位置：`server/foundation/cache/model_owned.go:37`；`server/platform/admin/mysqlstore/store.go:188`、`:190`、`:197`；`server/platform/admin/admin.go:324`、`:334`、`:337`。
- 触发：空成员普通角色已有 Casbin 权限。SQL DELETE 成功提交，Redis ACL 暂时拒绝 DEL。新 backend 直接返回失效错误，repo.DeleteRole 返回error，Admin.DeleteRole在 :334提前退出，没有执行 :337 的权限清理。
- 实际：角色元数据已经消失，授权规则仍存在。恢复Redis DEL后重试 DELETE，数据库 RowsAffected=0 返回NotFound，仍不清规则；CreateRole以相同code重建成功，旧 Casbin allow 自动成为新角色权限。
- 证据：`TestRound2RoleDeleteInvalidationFailureLeavesPermissions` 使用实际MySQL、真实Redis ACL `-del/+del`、原Admin Service、Repository和Casbin。查询COUNT=0确认删除已提交；恢复后重试无法完成；重建后 `/round2/private GET` 实际Enforce=true，FAIL。
- 预期：部分成功必须可辨识/可收敛，重试或重建不能让新的空角色继承已删除角色权限。通知用户“不要盲目重试”不能修复服务内部跳过必要清理的控制流。
- 根因：将缓存失效错误与“数据库删除未发生”合为一个返回值，调用者据此停止跨模块编排；新 fail-fast 语义未贯穿上层实际调用链。
- 影响：角色删除/重建的一致性及权限隔离；普通角色无需有现存成员即可出现。本测试不声称已完成HTTP攻击或产生生产账号越权。
- 来源：F05主动改变DelCtx失败返回方式带出的实际组合回归。原架构本已存在权限清理失败的部分成功风险，本项给出缓存失败触发的新路径。
- 同类：CreateRole/UpdateRole、Identity创建/更新与失效返回，其他“先SQL提交、后缓存/授权/审计”的usecase；不能把所有这些路径未经测试均判为权限漏洞。
- 建议：由module公开合同表达已提交结果与失效/清理状态，令删除编排可重试收敛；重建同code前确保不存在遗留权限。用owner公共接口协调，不绕过边界直接修改Casbin表，也不假设跨模块原子事务随服务抽取可保持。
- 回归：真实Redis拒绝DEL/断连/取消，确认DB提交、后续清理、重试、同code重建、客户端重试；故障恢复后不能遗留可用权限。

### R2-05：负缓存过期抖动未保留

- 位置：`server/foundation/cache/model_owned.go:70`；对照精确依赖 go-zero v1.10.2 `core/stores/cache/cachenode.go:278`。
- 旧行为：负缓存先 `aroundDuration(notFoundExpiry)`，再按秒取整并写 `*`。新行为：直接Set `NotFoundTTL`，无抖动；正缓存 :81仍有±5%抖动。
- 证据：源码直接对照；真实Redis测试已确认负缓存marker与命中可用，但没有执行负缓存同步过期压力benchmark。
- 影响：原“保留过期抖动”不能概括负缓存；批量miss的负缓存可能集中到期。不把潜在惊群当作已经测得的事故。
- 来源：新 backend 的兼容性差异；P3，不单独夸大为安全失陷。
- 建议：恢复明确的负缓存抖动策略，或记录并评审这项行为改变；增加可控随机源/过期范围测试，避免概率性脆弱断言。

## 5. 实际执行记录

### 基础和原缺陷复跑

以下均在临时候选server目录，用 `/opt/goal0042-toolchain/go/bin/go`、`GOMAXPROCS=2`：

```sh
go test -count=1 -p 1 -parallel 1 \
  ./foundation/database ./foundation/cache ./foundation/nacos ./foundation/resources \
  ./platform/authn/adapter/redissession ./platform/authz/adapter/casbinmysql
```

原有测试六包全部PASS：database 0.018s、cache 0.017s、nacos 0.021s、resources 0.048s、redissession 0.828s、casbinmysql 0.023s。此命令启动时尚未载入后新增的补充用例，不冒称后续反证也通过。

```sh
go test -count=1 -p 1 -parallel 1 -timeout 30s \
  -run '^Test(Acceptance|Round2|Startup|Catchup|CloseWaits|SQLDriverError|NativeSession)' -v \
  ./foundation/database ./foundation/nacos \
  ./platform/authn/adapter/redissession ./platform/authz/adapter/casbinmysql
```

- 原F01/F02/F03/F04复现均PASS；SQL20子场景与事务PASS；old unsubscribe/new owner PASS。
- Nacos reentrant unsubscribe FAIL；Casbin不可信snapshot授权 FAIL。命令整体exit1，未当作Race或环境错误。

### 真实依赖、缓存与会话

专用Redis容器网络命名空间内，`ROUND2_REDIS_ADDR=127.0.0.1:6379`：

```sh
go test -count=1 -p 1 -parallel 1 -timeout 30s -run '^TestRound2' -v \
  ./foundation/cache ./platform/authn/adapter/redissession
```

缓存两个取消用例FAIL，JSON/负缓存marker/损坏回填/TTL/关闭检查PASS；真实DB4会话与遥测PASS。没有将整条命令写成PASS。

`APP_API_INTEGRATION=1`，专用MySQL/Redis fixture：

```sh
go test -count=1 -p 1 -parallel 1 -timeout 120s -tags=integration \
  -run '^(TestOwnedModelCacheACLIsolation|TestClusterStartupReloadsRevokedPolicy|TestNativeClientSessionRoundTrip|TestIdentityIntegration.*|TestCredentialFingerprintChangesOnResetAndPasswordChangeIntegration|TestSingleStatementRealtimeAuthorityIntegration|TestAuthenticationIntegrationLifecycle)$' \
  -v ./foundation/cache ./platform/authz/adapter/casbinmysql \
  ./platform/authn/adapter/redissession ./platform/identity ./platform/authn
```

前3项真实测试分别PASS 0.01s/0.06s/0.01s。第一次后两包因fixture硬编码loopback/密码而setup失败，不是产品反证；按原fixture配置独立命名空间依赖后，只重跑受阻的Identity/Authn：所有选定测试PASS（identity 0.805s、authn 1.026s）。没有改测试使其通过。

```sh
ROUND2_REAL_MYSQL=1 go test -count=1 -p 1 -parallel 1 -timeout 40s \
  -run '^TestRound2RoleDelete' -v ./platform/admin/mysqlstore
```

角色部分提交用例确定性FAIL 0.04s，记录了真实提交和错误权限结果。

### Race 与补充收尾结果

在专用Redis网络命名空间，以 `ROUND2_REDIS_ADDR=127.0.0.1:6379` 执行：

```sh
go test -race -count=1 -p 1 -parallel 1 -timeout 60s \
  -run '^(TestAcceptance|TestRound2|TestStartup|TestCatchup|TestCloseWaits|TestSQLDriver|TestNativeSession)' -v \
  ./foundation/database ./foundation/cache ./foundation/nacos \
  ./platform/authn/adapter/redissession ./platform/authz/adapter/casbinmysql
```

结果：SQL包装器及原缺陷场景通过；Nacos重入、两个缓存取消场景、Casbin不可信策略场景仍FAIL。整体exit1；日志没有 `WARNING: DATA RACE`。这表示未观察到数据竞争，不是整条Race测试PASS，也不证明没有死锁或逻辑错误。

随后在专用MySQL/Redis网络命名空间，以 `APP_API_INTEGRATION=1 ROUND2_REDIS_ADDR=172.17.0.2:6379` 执行：

```sh
go test -race -count=1 -p 1 -parallel 1 -timeout 40s -tags=integration \
  -run '^(TestRound2OwnedSingleflightCopiesResults|TestRound2ModelCacheRedisChildSpans|TestRound2RealStartCloseConcurrency)$' -v \
  ./foundation/cache ./platform/authz/adapter/casbinmysql
```

全部PASS：cache包1.061s、casbinmysql包1.122s。十路正常单飞只加载一次，返回的map可独立修改；ModelCache GET/SET确实产生同TraceID子Span；5轮并发Start/Close（含重复启动和并发关闭）均在时限内结束。未发现DATA RACE，未将短测试升级为长时间goroutine泄漏认证。

## 6. 锁、资源、兼容性和未完成验证

- Casbin生命周期主要锁顺序为lifecycleMu→adminMu→Casbin内部锁；worker不反向获取lifecycleMu，stateMu为短时状态锁。读写版本错误、回退、三次上界及reload context透传可见；但活动policy发布失败语义存在R2-01。没有把已知syncErr误标Ready的旧行为保留下来。
- SQL仍通过sqlx执行，MySQL可接受错误分类未移除；外部PG/DM入口现在共用WrapSqlConn；prepared、Partial、transaction Session接口仍完整；mutedSQLParent只把内部sqlx provider切为noop，外层及事务回调恢复真实父context。独立recorder确认无重复底层私密span。原始native事务的begin/commit/rollback语义未被本次包装替换。
- SQL wrapper不把原错误内容写入span，但通用HTTP response内部错误日志仍可输出Cause；本轮没有构造当前平台生产调用可触发的新私密SQL日志泄露，故不将它伪装为另一个已确认漏洞，也不据span测试宣称全部日志已认证脱敏。
- Redis命令/pipeline hook保持原next调用与返回错误，名称白名单、统一错误内容不含key/value；trace marker避免同一client两层hook生成重复command span。AddTraceHook注册本身不是幂等，每次调用都会扩展原生hook链；当前构造链通常两次，未发现应用持续构造Store的现行循环。仅声明“不会重复span”不等于“注册内存有幂等上界”，后续应补明确约束。
- owned ModelCache没有新建Redis连接/全局cache cleaner；bootstrap确实使用CacheRedis对应handle，与SessionRedis分开。关闭borrowed handle和真实A/B隔离已验证；Resources逆序Close逻辑未变，继续复用既有测试。没有把比较client指针作为ACL证明。
- 缓存JSON/负标记、损坏回填、正TTL、singleflight结果副本与取消分别检查；并发写后回填旧值原本即为cache-aside限制，修复说明明确没有分布式事务/禁止并发回填保证，不另行扩大为本轮新需求。权限入口Account/credential/provider采用fresh检查，不能用一般profile缓存替代。
- 真实Nacos有效/无效/恢复/重复订阅/重订阅初始化复用本候选CI；本地仅mock/确定性订阅边界。真实SDK CloseClient与高并发validator更新、Nacos宕机/恢复、订阅取消失败后的服务端资源未做本地故障注入，不声明通过。
- 真实凭证轮换、全部资源同时故障与重建、长时间goroutine/heap耐久、SQL每一种driver错误/日志/collector、回调panic及所有底层驱动取消分支未穷尽；不以source或普通Race笼统代替真实故障证据。
- DM官方驱动/DM8、Kafka Consumer/SASL/TLS、Spring Cloud OpenFeign双向、实际K8s observability/PVC与生产安全HA仍为后续开发/专项验收；当前本地这些项目未执行/BLOCKED，和本轮已实现范围的FAIL分开。
- 本报告没有新增业务语义或接口实现；修复建议保持module-owned data和公开合同。不能借本轮FAIL自行重写生产方案或更改Goal。

## 7. 集中修复建议与基线决定

1. 优先R2-01和R2-04：分别保证授权snapshot的确认/发布原子语义，以及部分提交后删除编排的重试收敛、同名角色无权限继承。
2. 修复Nacos回调与生命周期重入协议，保持已经通过的generation/old unsubscribe保护。
3. 明确并实现ModelCache单飞取消合同，补回负缓存TTL策略；评估改变取消行为的兼容性与有界资源成本。
4. ChatGPT统一实现、自测并发布新的platform-core候选，Codex对新的精确SHA重跑受影响用例、真实ACL/双副本/部分提交、Race和相关CI回归。不得把本报告的旧场景PASS迁移成新候选全量PASS。

**稳定基线建议：不通过。** 原直接缺陷场景的PASS与新发现的FAIL同时保留；既不抹去修复效果，也不把仍有重要授权/一致性缺陷的候选认证合格。PC-0001整体不完成。本轮只交付报告，后续修复归ChatGPT。

## 附录：复现证据与最终完整性检查

补充测试、实际结果与发布前检查在收尾时附于下方；这些测试仅存在于临时目录，不加入本次仓库变更。

### 逐项覆盖索引

编号对应本轮objective中的验收项。“源码”不等于已运行；“未专项执行”不冒充PASS。已有反证后不继续无目标重复验证；保留下一候选需补充的明确检查。

| 范围/编号 | 当前证据与判断 |
|---|---|
| F01 1 | 独立旧场景及真实MySQL双Engine启动撤权PASS |
| F01 2—3 | 前后version bracket源码、现有连续推进后稳定测试PASS；实际活动策略发布存在R2-01 |
| F01 4 | 三次耗尽、local不推进、Ping失败有独立证据；Enforce仍allow，FAIL |
| F01 5 | 初始reload失败单测PASS；deadline/context透传源码可见，全部版本读取失败/取消时序未专项逐一执行 |
| F01 6 | 启动/提交后/通知/poll共用reloadStablePolicy，源码已检查；通知作为hint不冒充DB版本 |
| F01 7 | version回退guard、旧/重复通知过滤源码已查；没有把它们全部称作真实故障注入PASS |
| F01 8 | 真实5轮Start/Close并发及Race PASS；短测试不是长期泄漏证明 |
| F01 9 | 锁顺序源码检查与上述Race；R2-01是逻辑发布问题，非数据竞争 |
| F01 10 | 独立反证：readiness失败但直接Enforce放行，FAIL |
| F01 11 | 超级管理员guard未改、候选CI原保护/race回归；本轮角色部分提交另有R2-04，不能把它说成最后super-admin保护失效 |
| F02 1 | 原旧读覆盖用例PASS |
| F02 2 | generation在ListenConfig调用前捕获，SDK同步callback不会持update调用；源码+GetConfig期间事件测试；ListenConfig各个内部时刻未另行真实SDK注入 |
| F02 3—4 | 有效/重复/无效generation单测、last-good原有测试PASS；真实更新/拒绝/恢复复用当前CI |
| F02 5 | 补读错误保留初始validated值的源码路径已查；未另行服务端注入GetConfig错误 |
| F02 6 | AddListener/Close安装屏障PASS；SDK CloseClient并发仅源码，未实测所有组合 |
| F02 7 | 同Client同key公开工厂拒绝，独立测试及当前Nacos CI；namespace归Client配置 |
| F02 8 | 各key归属map已分离；Client.configMu仍串行管理，不把相互独立配置的并行初始化/故障隔离称作已验证 |
| F02 9—10 | CI退订后重新构造读取最新值；本地旧unsubscribe在新owner存活时不取消它PASS；真实重订阅之后下一次事件到达未单独在本地测 |
| F02 11 | 失败取消保留owner且closeErr稳定的源码路径已查；服务端Cancel失败资源释放未实测 |
| F02 12—13 | 公开validator同步unsubscribe确定性死锁，FAIL/R2-02；其他pure validator正常序列测试通过 |
| F03 1 | 原MySQL1062错误私密标记复现PASS |
| F03 2—3 | Exec/Row/Rows/Partial、direct/prepared共20子场景PASS |
| F03 4 | TransactCtx提供受保护Session，内部SQL错误与事务span脱敏PASS |
| F03 5 | MySQL/PG/DM入口共用WrapSqlConn源码；PG当前CI smoke；真实DM8仍BLOCKED，不声称DM实测 |
| F03 6 | recorder检查status/event/attribute不含marker、外层SQL span保留，PASS于所测场景 |
| F03 7 | 检查sqlx.DisableLog和HTTP内部cause日志；不宣称所有业务/driver日志全量脱敏，未确认新生产泄露 |
| F03 8 | 独立errors.Is及errors.As都PASS |
| F03 9 | MySQL1062/1451/1452可接受breaker分类源码未变；未另做breaker连续故障压力 |
| F03 10 | 派生context保留取消/deadline、父链源码；父TraceID与SQL recorder通过，deadline/cancel每种driver未逐项实测 |
| F03 11—12 | 有父span与无父/global provider矩阵PASS；内部noop只抑制sqlx raw-error子span、外部受保护span仍在；无关调用未改全局provider的源码已查 |
| F03 13 | prepared和事务错误路径有PASS；底层driver/Close/panic所有组合未专项穷尽 |
| F03 14 | 原包编译及实际SqlConn/Session/StmtSession调用PASS |
| F04 1 | 原Session GET漏span复现PASS |
| F04 2—3 | 真DB4 Create/GET/GetForAccount/Rotate/List/RevokeByAccount及原非零DB会话测试；SETNX由Create实际执行，span命令可为SET |
| F04 4 | 真账号epoch撤销PASS；Casbin生产client经过cache.Open hook，PubSub长期订阅追踪只审源码，不声称所有控制帧已单独记录 |
| F04 5 | 真WATCH及TxPipelined轮换、普通pipeline通过；捕获watch与父rotation span |
| F04 6 | 独立connection失败/redis.Nil结果通过；服务端断线/重启、每种timeout/cancel故障未全注入 |
| F04 7—8 | 请求TraceID继承、错误状态及合成key/session/digest/driver私密值检查通过于所测场景 |
| F04 9 | nested重复hook命令span被marker抑制；AddHook本身每次注册仍增加链，见正文限制；未用并发Add违反其construction-only合同 |
| F04 10 | marker作用域源码已查；其他client自定义hook内嵌套命令场景未专项执行，不作全覆盖声明 |
| F04 11 | hook只转发一次next、原错误保持；真实会话DB/TTL/WATCH/epoch回归PASS |
| F04 12 | 独立真实ModelCache GET/SET同TraceID子Span PASS |
| F05 所有权1—2 | bootstrap CacheRedis实际handle、borrowed native backend源码，无cache新池/全局cleaner；实际ACL端点验证而非仅指针 |
| F05 所有权3—4 | 真实同地址ACL A/B、WHOAMI、跨key拒绝PASS；mismatch/缺owner单测PASS |
| F05 所有权5—6 | owner Handle.Close后cache不可用、B仍可命中PASS；Resources.Close调用该Close的链路源码未变，未另跑全Resources同时关闭压力 |
| F05 所有权7—8 | 同进程A/B隔离已实测；实际密码轮换、整个owner重建及长期后台任务/heap测量未专项执行；源码无新全局清理worker |
| F05 缓存1—2 | 旧JSON、`*`、正负命中、miss/loader、损坏回填PASS；全部边界输入类型未穷尽 |
| F05 缓存3 | 正TTL范围检查PASS；负TTL取消jitter源码反证R2-05 |
| F05 缓存4—5 | 十路单飞只加载一次、同类型结果map隔离与Race PASS；异构目标类型混用同key未单独承诺 |
| F05 缓存6 | leader/follower取消互相影响有真实Redis确定性反证，FAIL/R2-03 |
| F05 缓存7—8 | 损坏JSON回填、closed owner fail-fast PASS；源码不记录损坏key/content；完整Redis宕机/恢复未全注入 |
| F05 缓存9—10 | 部分提交后角色权限残留实测FAIL/R2-04；其他Identity/Authn fresh安全回归PASS，所有消费者缓存失效故障组合未穷尽 |
| F05 行为变化五点 | 已提交/DEL失败/重试/旧缓存与权限/安全回归分别审查，R2-04给出实际组合反证；普通profile缓存不是认证authority，文档披露并发回填限制不能替代角色删除收敛 |

### 复现代码

#### server/platform/authz/adapter/casbinmysql/acceptance_unstable_test.go

```go
package casbinmysql

import (
 "context"
 "testing"
 "time"
 "github.com/DATA-DOG/go-sqlmock"
 "github.com/redis/go-redis/v9"
)

func TestRound2UnconfirmedReloadMustNotGrant(t *testing.T){
 db,mock,err:=sqlmock.New();if err!=nil{t.Fatal(err)};defer db.Close()
 rows:=func(allow bool)*sqlmock.Rows{r:=sqlmock.NewRows([]string{"ptype","v0","v1","v2","v3","v4","v5"});if allow{r.AddRow("p","user","/private","GET","","","")};return r}
 mock.ExpectQuery("SELECT ptype").WillReturnRows(rows(false))
 client:=redis.NewClient(&redis.Options{Addr:"127.0.0.1:1"});defer client.Close()
 e,err:=NewClustered(db,client,ClusterConfig{Enabled:true,ReloadTimeout:time.Second});if err!=nil{t.Fatal(err)}
 // Represent an already-confirmed deny policy at v1, before background reload.
 e.setVersions(1,1);e.setSyncSuccess(time.Now())
 version:=func(v int){mock.ExpectQuery("SELECT version").WillReturnRows(sqlmock.NewRows([]string{"version"}).AddRow(v))}
 for _,before:=range []int{2,4,6}{version(before);mock.ExpectQuery("SELECT ptype").WillReturnRows(rows(true));version(before+1)}
 e.adminMu.Lock();err=e.reloadStablePolicy(context.Background(),2);e.adminMu.Unlock()
 if err==nil{t.Fatal("fixture must exhaust bounded retry")}
 local,_,syncErr,_,_:=e.syncSnapshot();if local!=1||syncErr==nil{t.Fatal("fixture missing unconfirmed state")}
 version(7)
 if err:=e.Ping(context.Background());err==nil{t.Fatal("fixture must fail readiness")}
 if err:=mock.ExpectationsWereMet();err!=nil{t.Fatal(err)}
 allowed,err:=e.Enforce(context.Background(),"user","/private","GET")
 if err==nil&&allowed{t.Fatal("known-unconfirmed reload granted permission after three version conflicts and failed readiness")}
}
```

#### server/foundation/nacos/acceptance_lifecycle_test.go

```go
package nacos

import (
 "errors"
 "testing"
 "time"
 "github.com/nacos-group/nacos-sdk-go/v2/clients/config_client"
 "github.com/nacos-group/nacos-sdk-go/v2/vo"
)

type round2ConfigSDK struct{
 config_client.IConfigClient
 raw string
 listener func(string,string,string,string)
 canceled int
}
func(f *round2ConfigSDK)GetConfig(vo.ConfigParam)(string,error){return f.raw,nil}
func(f *round2ConfigSDK)ListenConfig(p vo.ConfigParam)error{f.listener=p.OnChange;return nil}
func(f *round2ConfigSDK)CancelListenConfig(vo.ConfigParam)error{f.canceled++;return nil}
func(f *round2ConfigSDK)CloseClient(){}

func TestRound2OldUnsubscribeDoesNotCancelNew(t *testing.T){
 f:=&round2ConfigSDK{raw:"v1"};c:=&Client{config:f}
 _,old,err:=NewConfigCenter[string](c,"id","g","json",func(string)error{return nil});if err!=nil{t.Fatal(err)}
 if _,_,err:=NewConfigCenter[string](c,"id","g","json",func(string)error{return nil});err==nil{t.Fatal("duplicate accepted")}
 if err:=old();err!=nil{t.Fatal(err)}
 next,closeNext,err:=NewConfigCenter[string](c,"id","g","json",func(string)error{return nil});if err!=nil{t.Fatal(err)};defer closeNext()
 if err:=old();err!=nil{t.Fatal(err)}
 if f.canceled!=1{t.Fatal("old unsubscribe canceled replacement")}
 f.listener("","g","id","v2")
 if got,_:=next.GetConfig();got!="v2"{t.Fatalf("replacement lost update: %q",got)}
}

func TestRound2ValidatorCanUnsubscribeWithoutDeadlock(t *testing.T){
 f:=&round2ConfigSDK{raw:"v1"};c:=&Client{config:f}
 var unsubscribe func()error
 _,stop,err:=NewConfigCenter[string](c,"id","g","json",func(s string)error{
  if s=="stop"{if err:=unsubscribe();err!=nil{return err};return errors.New("stop watching")};return nil
 });if err!=nil{t.Fatal(err)};unsubscribe=stop
 done:=make(chan struct{})
 go func(){f.listener("","g","id","stop");close(done)}()
 select{case <-done:case <-time.After(250*time.Millisecond):t.Fatal("validator calling returned unsubscribe deadlocks inside subscriber locks")}
}
```

#### server/foundation/cache/acceptance_owned_test.go

```go
package cache

import (
 "context"
 "errors"
 "os"
 "sync"
 "testing"
 "time"
 "github.com/zeromicro/go-zero/core/syncx"
)

func round2Cache(t *testing.T)(*ModelCache,Handle){
 t.Helper();addr:=os.Getenv("ROUND2_REDIS_ADDR");if addr==""{t.Skip("dedicated acceptance Redis not configured")}
 cfg:=Config{Addr:addr,Password:"pc-round2-only-password",Model:ModelConfig{Enabled:true,KeyPrefix:t.Name(),TTL:time.Second,NotFoundTTL:time.Second}};cfg.Prepare()
 h,err:=Open(context.Background(),cfg);if err!=nil{t.Fatal(err)};t.Cleanup(func(){h.Close()})
 c,err:=NewModelCache(cfg,"acceptance",errors.New("not found"),h.Client());if err!=nil{t.Fatal(err)};return c,h
}
type round2Barrier struct{syncx.SingleFlight;mu sync.Mutex;calls int;joined chan struct{}}
func(b *round2Barrier)DoEx(k string,fn func()(any,error))(any,bool,error){b.mu.Lock();b.calls++;if b.calls==2{close(b.joined)};b.mu.Unlock();return b.SingleFlight.DoEx(k,fn)}

func TestRound2CanceledFollowerDoesNotWaitForLeader(t *testing.T){
 c,_:=round2Cache(t);barrier:=&round2Barrier{SingleFlight:syncx.NewSingleFlight(),joined:make(chan struct{})};c.backend.(*ownedModelBackend).barrier=barrier
 entered,release:=make(chan struct{}),make(chan struct{});leaderDone:=make(chan error,1);followerDone:=make(chan error,1)
 go func(){var v string;leaderDone<-c.TakeCtx(context.Background(),&v,c.Key("k"),func(a any)error{close(entered);<-release;*a.(*string)="v";return nil})}()
 <-entered
 ctx,cancel:=context.WithCancel(context.Background());defer cancel()
 go func(){var v string;followerDone<-c.TakeCtx(ctx,&v,c.Key("k"),func(any)error{return errors.New("duplicate load")})}()
 <-barrier.joined;cancel()
 returned:=false
 select{case err:=<-followerDone:returned=true;if !errors.Is(err,context.Canceled){t.Errorf("wrong cancel result: %v",err)};case <-time.After(200*time.Millisecond):}
 close(release);if err:=<-leaderDone;err!=nil{t.Fatal(err)};if !returned{<-followerDone;t.Fatal("canceled follower remained blocked until unrelated leader loader completed")}
}

func TestRound2LeaderCancelDoesNotCancelLiveFollower(t *testing.T){
 c,_:=round2Cache(t);barrier:=&round2Barrier{SingleFlight:syncx.NewSingleFlight(),joined:make(chan struct{})};c.backend.(*ownedModelBackend).barrier=barrier
 entered:=make(chan struct{});leaderDone:=make(chan error,1);followerDone:=make(chan error,1)
 ctx,cancel:=context.WithCancel(context.Background());defer cancel()
 go func(){var v string;leaderDone<-c.TakeCtx(ctx,&v,c.Key("k"),func(any)error{close(entered);<-ctx.Done();return ctx.Err()})}()
 <-entered
 go func(){var v string;followerDone<-c.TakeCtx(context.Background(),&v,c.Key("k"),func(a any)error{*a.(*string)="follower-live";return nil})}()
 <-barrier.joined;time.Sleep(20*time.Millisecond);cancel();<-leaderDone
 if err:=<-followerDone;errors.Is(err,context.Canceled){t.Fatal("uncanceled follower received leader context.Canceled")}
}

func TestRound2OwnedWireTTLAndCorruption(t *testing.T){
 c,h:=round2Cache(t);ctx:=context.Background();key:=c.Key("old")
 if err:=h.Client().Set(ctx,key,`{"value":"old-wire"}`,time.Minute).Err();err!=nil{t.Fatal(err)}
 var result struct{Value string `json:"value"`};if err:=c.TakeCtx(ctx,&result,key,func(any)error{return errors.New("unexpected load")});err!=nil||result.Value!="old-wire"{t.Fatalf("old JSON incompatible %v",err)}
 h.Client().Set(ctx,key,"broken-private-json",time.Minute)
 if err:=c.TakeCtx(ctx,&result,key,func(v any)error{v.(*struct{Value string `json:"value"`}).Value="reloaded";return nil});err!=nil||result.Value!="reloaded"{t.Fatalf("corrupt refill failed %v",err)}
 ttl,err:=h.Client().PTTL(ctx,key).Result();if err!=nil||ttl<900*time.Millisecond||ttl>1100*time.Millisecond{t.Fatalf("bad jitter ttl %v err %v",ttl,err)}
 key=c.Key("negative");if err:=c.TakeCtx(ctx,&result,key,func(any)error{return c.errNotFound});!errors.Is(err,c.errNotFound){t.Fatal(err)}
 raw,_:=h.Client().Get(ctx,key).Result();if raw!="*"{t.Fatalf("negative format %q",raw)}
 if err:=c.TakeCtx(ctx,&result,key,func(any)error{return errors.New("should not load")});!errors.Is(err,c.errNotFound){t.Fatal(err)}
 if err:=h.Close();err!=nil{t.Fatal(err)};if err:=c.DelCtx(ctx,key);err==nil{t.Fatal("closed owner remained usable")}
}
```

#### server/platform/admin/mysqlstore/acceptance_partial_commit_test.go

```go
package mysqlstore

import (
 "context"
 "os"
 "testing"
 "time"
 "github.com/oublie6/awesome-zero-platform/server/foundation/cache"
 "github.com/oublie6/awesome-zero-platform/server/foundation/database"
 "github.com/oublie6/awesome-zero-platform/server/platform/admin"
 "github.com/oublie6/awesome-zero-platform/server/platform/authn/adapter/redissession"
 "github.com/oublie6/awesome-zero-platform/server/platform/authz/adapter/casbinmysql"
 "github.com/oublie6/awesome-zero-platform/server/platform/identity"
 "github.com/redis/go-redis/v9"
)

func TestRound2RoleDeleteInvalidationFailureLeavesPermissions(t *testing.T){
 if os.Getenv("ROUND2_REAL_MYSQL")!="1"{t.Skip("dedicated MySQL/Redis required")}
 ctx,cancel:=context.WithTimeout(context.Background(),20*time.Second);defer cancel()
 dbc:=database.Config{Addr:"127.0.0.1:3306",Database:"awesome_zero_platform",User:"app_local",Password:"local-dev-only-mysql-password",ParseTime:true};dbc.Prepare()
 db,err:=database.Open(ctx,dbc);if err!=nil{t.Fatal(err)};defer db.Close()
 redisAdmin:=redis.NewClient(&redis.Options{Addr:"127.0.0.1:6379",Password:"local-dev-only-redis-password"});defer redisAdmin.Close()
 const user="round2-invalidation-cache"
 if err:=redisAdmin.Do(ctx,"ACL","SETUSER",user,"on",">round2-only-acl-password","~round2-partial:*","+@all").Err();err!=nil{t.Fatal(err)}
 defer redisAdmin.Do(context.Background(),"ACL","DELUSER",user)
 cfg:=cache.Config{Addr:"127.0.0.1:6379",Username:user,Password:"round2-only-acl-password",Model:cache.ModelConfig{Enabled:true,KeyPrefix:"round2-partial",TTL:time.Minute,NotFoundTTL:time.Second}};cfg.Prepare()
 h,err:=cache.Open(ctx,cfg);if err!=nil{t.Fatal(err)};defer h.Close()
 mc,err:=cache.NewModelCache(cfg,"admin",admin.ErrNotFound,h.Client());if err!=nil{t.Fatal(err)}
 repo,err:=NewCached(db.DB(),mc);if err!=nil{t.Fatal(err)}
 engine,err:=casbinmysql.NewClustered(db.DB(),redisAdmin,casbinmysql.ClusterConfig{Enabled:true,Channel:"round2-partial",PollInterval:time.Hour});if err!=nil{t.Fatal(err)};defer engine.Close();if err:=engine.Start(ctx);err!=nil{t.Fatal(err)}
 sessions,err:=redissession.New(redisAdmin,"round2-partial-sessions:");if err!=nil{t.Fatal(err)}
 svc,err:=admin.NewService(identity.NewService(db),engine,sessions,repo,admin.Config{});if err!=nil{t.Fatal(err)}
 role:=admin.Role{Code:"round2_partial_role",DisplayName:"First role"}
 if _,err:=svc.CreateRole(ctx,role,admin.Actor{});err!=nil{t.Fatal(err)}
 if _,err:=engine.AddPermissionForRole(ctx,role.Code,"/round2/private","GET");err!=nil{t.Fatal(err)}
 if err:=redisAdmin.Do(ctx,"ACL","SETUSER",user,"-del").Err();err!=nil{t.Fatal(err)}
 if err:=svc.DeleteRole(ctx,role.Code,admin.Actor{});err==nil{t.Fatal("expected invalidation failure")}
 var rows int;if err:=db.DB().QueryRowContext(ctx,"SELECT COUNT(*) FROM authorization_roles WHERE role_code=?",role.Code).Scan(&rows);err!=nil||rows!=0{t.Fatalf("role row not committed deleted: %d %v",rows,err)}
 redisAdmin.Do(ctx,"ACL","SETUSER",user,"+del")
 if err:=svc.DeleteRole(ctx,role.Code,admin.Actor{});err==nil{t.Fatal("fixture expected retry unable to delete absent metadata")}
 role.DisplayName="Recreated empty role"
 if _,err:=svc.CreateRole(ctx,role,admin.Actor{});err!=nil{t.Fatal(err)}
 allowed,err:=engine.Enforce(ctx,role.Code,"/round2/private","GET");if err!=nil{t.Fatal(err)}
 if allowed{t.Fatal("recreated role inherited permissions skipped after committed DELETE + failed cache invalidation; retry did not clean policy")}
}
```

### 原始源码完整性

逐文件与候选git archive比较：原有文件全部字节一致。新增验收用例均为临时文件；生产文件、原有测试、schema、配置、CI、Goal和历史报告没有修改。

### 清理与交付边界

本轮三个专用MySQL/Redis容器已停止并删除；临时候选副本与补充测试在报告保留复现代码后清理。原工作区两个未跟踪目录保留；没有修改main、生产代码、原有测试、Goal或历史报告。仅允许新增本文件到 `docs/reports/pc-0001-round2-acceptance-b52c7b4.md`；发布前再次校验platform-core仍为候选，使用候选tree加这一个文件的fast-forward提交，不强推。该报告提交不改变受验源码SHA，也不是新的生产修复候选。
