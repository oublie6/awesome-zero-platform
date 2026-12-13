# PC-0001 独立验收报告

日期：2026-12-13。验收人：Codex。结论：**FAIL**。已实现范围存在 1 项 P1、4 项 P2；不能签署“稳定开发基线验收通过”。未发现具有充分证据的 P0；这不等于证明不存在 P0。PC-0001 保持原有 `in_progress`，本报告不修改仓库 Goal 或 Issue 状态。

## 1. 验收基线与执行边界

- 仓库：`oublie6/awesome-zero-platform`；授权分支：`platform-core`。
- 唯一候选：`51db3a2997070178eb01161fe1b5156fca2c1aab`。
- `git fetch origin platform-core` 成功；`git show FETCH_HEAD --format='%H' --no-patch` 返回上述完整 SHA。未追随其他提交。
- 原工作区为干净 `main...origin/main`。遵守本次任务“不得修改 main”，未切换、pull 或修改 main；使用 `git archive <候选 SHA>` 解包到 `/tmp/pc0001-acceptance`。这是精确源码副本，不冒充干净 platform-core checkout。分支 AGENTS.md 的不可变源码/API 替代流程及 Issue #20 最新评论允许只读验收和复用 CI。
- 已读候选 AGENTS.md、完整 current Goal、overview、secure-envelope-v1、admin-platform、security-platform、named-resources、identity-migration、SQL/observability 文档及两个 Issue 正文和评论。候选没有 `docs/principles/`；另读工作区原则索引及 01/04，仅应用通用边界、证据、资源和安全原则；本次显式分支和只读授权优先。
- 本地实际使用 `/opt/goal0042-toolchain/go/bin/go`：Go 1.25.8 linux/amd64；默认 PATH 的 Go 1.18.1 未用于编译。编译、测试串行，`-p 1 -parallel 1`；隔离 GOCACHE 位于 `/tmp/pc0001-go-build`。
- 没有连接现有 MySQL/Redis/Nacos/Kubernetes 或生产服务，没有读取生产凭证。补充测试使用 sqlmock、内存回调、拒绝网络连接的自定义 Dialer；Casbin 测试的 Redis 地址为本机拒绝连接端口，不使用现有依赖。
- 未修改生产代码、原有测试、配置、规范、Goal；未提交、推送、修复、发布或部署。新增验收用例只在临时副本，报告保留复现代码后清理。

## 2. 精确 SHA 的 CI 证据

[CI #1686 / run 49080905183](https://github.com/oublie6/awesome-zero-platform/actions/runs/49080905183) 的 push 运行成功；GitHub commit status 确认 `ci/full=success`。读取全部 job 摘要与每个 job 的完整日志；checkout 日志明确候选完整 SHA。

实际 API 返回 **8 个成功 job：7 个验证 job 加 1 个 report job**。这与“8/8”一致；汇总 job不算额外测试。初期进度消息把它误数成9个，现以API清单和下表为准。

| Job | ID | 已检查的证据与适用范围 |
|---|---:|---|
| unit | 150975467562 | 独立边界、goctl v1.10.1 生成差异、模块 tidy、48-route、gofmt、全包单测、指定安全/资源包 race、二进制 build、两种 Kustomize render、Compose 配置与 HTTPS 开关检查成功 |
| integration | 150975467556 | 临时 MySQL 5.7/Redis，schema/seed 实际应用；`APP_API_INTEGRATION=1 go test -count=1 -p 1 -parallel 1 -tags=integration ./...` 成功；清理成功 |
| external_integration | 150977163504 | unit 成功后启动临时服务，设置 `PC_EXTERNAL_TESTS=1`；三个 `TestExternal.*Real` 包通过：PostgreSQL 0.020s、Kafka 1.169s、Nacos 8.224s；清理成功 |
| log_integration | 150975467258 | 实际 Filebeat→Kafka→go-stash→Elasticsearch 成功；短于 1024 字节的合成 fixture，断言 content/serviceName/trace/span |
| runtime | 150977795995 | 日志末尾明确 `production container HTTP/WS and HTTPS/WSS hardening runtime acceptance passed` |
| admin_web | 150975467490 | Node 22；依赖安装、TypeScript/Vite build 与源码输入差异检查成功；不是浏览器交互验收 |
| secure_envelope | 150975467558 | TypeScript 5 项测试通过、生成向量、Go 打开 TS envelope 成功、安全随机策略通过 |
| report | 150978384110 | 将全部七类 needs 结果逐项与 `success` 比较；任一 failure/skipped 不会被合成为成功 |

审查 `.github/workflows/ci.yml`、Makefile、三个 CI 脚本及 integration 测试的环境开关：候选本次运行没有发现“关键 job 跳过但 ci/full 为成功”的证据。普通单测会跳过显式外部集成测试；后续专用 job 通过设置开关执行。非 verbose 包级日志不足以证明每个边界场景均覆盖，因此不据此声称全部故障测试已通过。

## 3. 分模块验收矩阵

“基础通过”仅指列明的已有证据，不表示整个模块无缺陷；“未验证”与“发现缺陷”分别列示。

| 范围 | 已实现、已检查 | 结论、缺口 |
|---|---|---|
| 1 独立中台架构 | 候选树、起点 7796e86…至候选 diff、边界脚本、schema；foundation→platform/apps 禁止方向；platform 无 apps/business 依赖；server/clients/deploy 无 Doudizhu/gamecore/Cocos 搜索命中；48 路由源码清单独立比对通过；无业务表迁入 | 基础通过。平台独立 build/容器证据来自精确 SHA CI。模块以公开接口协调；AccountStateQueryer 明确记录单体跨模块事务限制，不冒充可直接 RPC 化。未加载历史 Goal 内容 |
| 2 go-zero First | rest/route middleware、sqlx、DB0 ModelCache、httpc、configcenter、kq、logx/OTel 在实际实现中使用；SQL 单个 database/sql 池被 sqlx 包装；Redis WATCH/PubSub 保留原生有语义依据 | 部分通过；普通 Session 生产路径未接 go-zero Redis/追踪，见 F04；sqlx 原始错误追踪见 F03。配置中心是可调用 helper，尚未替代应用 bootstrap；不声称应用资源可热更新 |
| 3 Resources | 类型化 maps、独立 platform 三绑定；名字/引用/密码来源校验；legacy/named 互斥；按类型、名字排序，失败回滚、逆序幂等 Close、closed getter；optional 保留池供驱动重连、排除 readiness | 基础通过；本地资源单测通过。跨 Kafka 集群、Nacos namespace/认证的多实例真实隔离、所有资源中途故障恢复、关闭时在途操作压力未验证；闭后 getter 拒绝不等于所有借出客户端在途请求已撤销 |
| 4 数据库 | MySQL、pgx PostgreSQL 独立池、sqlx.NewSqlConnFromDB；配置池大小/生命周期；事务提交、回滚、panic、原错身份和清理顺序测试；schema 0009 为两个外部身份表增量加入完整 schema | 基础通过，脱敏 FAIL/F03。CI PostgreSQL 是同一 DSN 打开两池的 query/transaction smoke，不证明不同账号、多 DB、重启恢复。CREATE TABLE IF NOT EXISTS 不是任意旧结构自动升级；旧外部表缺约束时 NewExternalBinding 会拒绝启动，不能宣称自动修复。真实旧库升级未执行 |
| 5 Redis | 原生实例保留 DB/User/Password/PoolSize；DB≠0 且 Model.Enabled 被拒绝；Session 绑定与 cache 绑定独立；缓存 key 编码/TTL/invalidation；WATCH、epoch、PubSub；原生 Session 池指标 | 部分 FAIL/F04、F05。go-zero ModelCache 另一个全局地址池、不被 owner Close 管理是已承认待办；没有将此待办单独再报为新缺陷。不同 ACL 同地址错误复用不是可忽略的优化问题。真实断线重连、多 DB/ACL 压力缺证据 |
| 6 账号与安全 | UUIDv7 AccountID、数据库 username/email/phone 唯一；管理员开户、显式开关测试注册；pending proof SHA256+过期+事务消费，provider/subject 和 provider/account 唯一；外部会话 fresh mapping；密码指纹、epoch revoke；JWT/Refresh rotation；双边重绑凭证；last-super-admin 锁与 guard | FAIL/F01。现有 CI 有外部身份抢占、解绑/重绑、指纹、会话撤销回归，但不覆盖启动政策版本错配。邮箱所有权验证明确未提供；WeChat 使用真实凭证的服务端交互未验证，不把 HTTP fake 当作实际微信验收 |
| 7 HTTP/WebSocket | 全局请求 ID/access log/recovery/metrics/security/CORS/bodylimit；路由 authn→Casbin；WebSocket query bearer 拒绝、origin、队列/消息/连接上限、每帧及 heartbeat 撤销检查；消息 span；HPKE TS→Go | 基础通过、追踪存在 F04。握手认证与后续 Session 权限分离合理。消息 span 为独立短 span，不承诺握手与每条消息同一 TraceID。CI 有容器 HTTP/WS、HTTPS/WSS；未做本轮浏览器、移动设备、满载慢客户端耐久测试 |
| 8 Kafka | 命名 topic producer、kq 同步发送、Key/上下文超时、metadata Ping、错误上抛、RWMutex 协调 Close；真实测试发送后 kafka-go Reader 读到匹配 Key/Value | 基础 smoke 通过。Reader 仅测试消费者，不是平台 Consumer API；多集群隔离、broker kill/restart、在途 Close 时间上界未验证。通用 Consumer/SASL/TLS 保持待开发 |
| 9 Nacos | SDK v2.3.6 命名连接、namespace、group/cluster、auth env/TLS 配置入口；ready 后注册、失 ready 注销；healthy/enabled/weight 过滤、server timestamp staleness；configcenter last-good 校验；SDK 资源私有目录、关闭 | FAIL/F02。CI 真服务验证注册/发现/Go HTTP/配置1→2→invalid→3/注销，不包含服务端重启、认证 TLS、多 namespace、长时间 worker/文件泄漏测试。重复同 DataID/Group 配置中心的订阅所有权未验证；SDK 同 key 复用 listener，需专项回归，不能据当前 smoke 称全覆盖 |
| 10 HTTP/Spring Cloud | httpc 实际请求；固定 origin、发现 IP CIDR、保留逻辑 Host/TLS ServerName、禁止跨 origin/redirect；连接池/取消/有限 response drain；没有自定义重试循环 | 基础通过。已有测试是 HTTP 明文 discovered origin；真实证书/SNI、Java OpenFeign 双向、外部服务故障后恢复未验证。httpc URL/trace 可包含 path，文档要求 URL 不放 secret；WeChat 因 query 含 secret 用窄原生 HTTPS 适配器有合理性 |
| 11 可观测性 | logx JSON、有限 HTTP 方法/路径标签；Grafana 六面板对应导出的 HTTP/realtime/process 指标；Jaeger Badger PVC/Recreate/72h；ES 七天 ILM template；两种独立 Filebeat pipeline；go-stash 是独立镜像/无业务依赖 | 基础烟测通过，SQL/Session tracing FAIL/F03/F04。实际 K8s collector/PVC 重启持久化 BLOCKED。直接 Filebeat→ES 没有本轮 E2E 证据，CI 只跑 buffered。64 字节 fingerprint 碰撞、小于64字节等待、emptyDir 丢失/回放、Kafka retention、bulk失败丢失均已披露，不宣称无损/Exactly Once。故障注入、队列积压、ES失败恢复未验证 |
| 12 工程/部署 | 精确 SHA 全 CI、生成/tidy/gofmt/race/build/Admin/HPKE/Compose/Kustomize/生产容器和汇总依赖检查 | 已列基础 gate 通过；不能用渲染替代实际 K8s，也不能用 build 替代 Admin UI交互。Go 依赖锁由 CI验证，Node package安装并不等价所有 npm传递依赖固定。生产安全/HA明确未认证 |

## 4. 去重缺陷汇总

| 编号 | 等级 | 问题 | 证据 |
|---|---|---|---|
| F01 | P1 | Casbin 启动把未对应加载的最新版本贴到旧策略上，撤销权限可持续有效且 readiness 成功 | 独立源码 + 确定性测试；5/5复现 |
| F02 | P2 | Nacos 订阅后的补读可以覆盖已收到的更新，退回旧配置 | 独立源码 + 确定性事件调度测试 |
| F03 | P2 | sqlx 普通语句错误包含私密参数，写入 span status/exception | 独立源码 + OTel recorder 测试 |
| F04 | P2 | 普通 Session Redis 调用无 Redis 子 span，生产接线绕过具备追踪的 managed 路径 | 独立生产调用链 + 普通 GET 失败路径 recorder测试 |
| F05 | P2 | ModelCache 相同地址不同 ACL 凭证仍复用第一个全局连接池 | 项目适配器与精确锁定 go-zero 源码；未执行真实 ACL 复现 |

没有另外列出 P3/P4 缺陷。已披露的未来开发/环境验收不并入缺陷数量。不存在以通过标准放宽换来的 PASS。

### F01：Casbin 启动策略/版本错配

- 位置：`server/platform/authz/adapter/casbinmysql/cluster.go:89`、`:93`；相关 `engine.go:73`、`cluster.go:344`。
- 触发：副本 B 的 NewClustered/New 已通过 LoadPolicy 读到 v1；副本 A 随后撤销规则并提交 v2；B 才执行 Start。
- 实际：Start 只读当前版本 v2，直接 setVersions(v2,v2)，并未重新加载对应策略。后续 Ping 返回成功；poll/reconcile 因 version<=local 直接退出，B 的 v1 allow 可以无限保留到另一次策略变更/重启。预期：标注版本必须与所加载策略同一一致视图；不能确认时不 ready，必须重新协调。
- 证据：`TestAcceptanceStartupVersionSkipsRevocation` 断言 Ping 成功且同版本 reconcile 后旧 allow 应消失，实际失败：`revoked v1 rule still allows access while readiness/poller report v2 synchronized`。重复五次同样失败。mock 精确再现两次独立 SQL 读取之间版本推进；不是声称执行真实多实例故障测试。
- 影响：所有开启 clustered authorization 的副本启动窗口，可能持续授权已被撤销的管理员/API 权限；不是短暂 PubSub 延迟。
- 根因：策略读取与版本读取分离，版本状态对一个未观察过的策略快照作了肯定声明。
- 修复方向：在启动使用策略/版本一致快照或版本前后校验与重载；启动时不能先把未加载版本标记本地已完成。复用现有同步器，避免新框架。
- 同类搜索：NewClustered→New→Start；同版本分支 reconcile/Ping；LoadPolicy 与版本推进的其他顺序也应一起检查，未将推测的其他 race另报确定缺陷。
- 回归：两个真实副本在 LoadPolicy/Start 间设置屏障；另一副本撤销 allow；无后续版本变化时，readiness 和 Enforce 必须符合 v2。覆盖版本查询、reload失败与重试。

### F02：Nacos 补读覆盖较新 watch

- 位置：`server/foundation/nacos/subscriber.go:70`，特别是 `:71`、`:72`；写入 `:42`。
- 触发：AddListener 安装 watch 后 GetConfig 捕获 v1；在 GetConfig 返回前 watch 已处理 v2；随后补读返回 v1。
- 实际：apply 只以 mutex串行和文本相等判断，没有补读前后的更新代次；v2 被 v1覆盖，通知 go-zero 发布旧快照。预期：用于填补初始化空窗的补读不得覆盖其间收到的新回调。
- 证据：`TestAcceptanceStaleReadOverwritesCallback` 的 GetConfig 在返回 v1前同步执行已注册回调 v2；最终 Value 为 v1，测试失败。无 sleep或不确定线程调度；这是可发生的读取/事件交错，不依赖假设 SDK 任意逆序事件。
- 影响：任何使用 NewConfigCenter 的参数订阅在初始化阶段可回退到旧值，可能持续到下一次更新。已有 CI1→2→invalid→3是串行稳定场景，不能覆盖此初始化竞态。
- 根因：update mutex 只防止同一时刻写入，不证明数据新旧关系。
- 修复方向：为初始化补读维护观测代次/订阅同步协议；若补读期间发生更新则不要覆盖。保留验证和 last-good 行为。
- 同类：所有进入 apply的回调/初始化路径；同 key重复订阅的所有权需单独验证。
- 回归：精确屏障再现旧读→新callback→旧读返回；并测 invalid callback、关闭、并发有效更新与最后有效值保留。

### F03：普通 SQL span 泄露私密驱动错误

- 位置：`server/foundation/database/database.go:236`；相同路径 `server/foundation/database/external.go:73`。上游 go-zero v1.10.2 `core/stores/sqlx/trace.go:33` 的 endSpan 使用 err.Error() 与 RecordError(err)。
- 触发：普通 sqlx语句产生包含实参的数据库错误，例如更新唯一 email时 MySQL1062 的 `Duplicate entry '<email>'`；启用采样/exporter。
- 实际：DisableLog 只禁语句日志；错误仍原样进入 span.status.description 和 exception.message。预期：调用者保留可分类的错误，通用遥测不携带email/凭证或私密参数。
- 证据：`TestAcceptanceSQLDriverErrorRedaction` 使用 sqlmock返回真实形态 MySQLError1062；OTel recorder在两个字段都捕获 `private-email@example.invalid`；测试两项断言失败。源码说明 WithAcceptable只影响breaker，不进行脱敏。
- 影响：Identity/Admin/Casbin普通sqlx调用和外部SQL包装。已对 TraceTransaction 做的通用错误脱敏不能覆盖普通语句。当前示例是合成email，不声称已在真实 collector观察到生产泄露。
- 根因：把日志关闭等同于整个SQL追踪链路的参数保护，未审查锁定版本 endSpan行为。
- 修复方向：在窄适配器/采集边界对错误遥测脱敏，同时保留原错误给调用者和约束分类；不通过关闭所有追踪规避要求。
- 同类：PG/DM wrapper、原生Session Rotate直接RecordError、全局response内部错误日志等需要按真实错误来源做系统脱敏审查；后两处未另立未证明的泄露缺陷。
- 回归：duplicate email/username、driver DataError、SQL执行/扫描错误；断言status、events、attributes及实际log/OTLP无合成敏感标记，调用者仍能errors.As原错误。

### F04：生产普通 Session Redis 路径缺子 span

- 位置：`server/apps/app-api/internal/bootstrap/bootstrap.go:183`；客户端构造 `server/foundation/cache/cache.go:151`；`server/platform/authn/adapter/redissession/store.go` 的 Create/Get/GetForAccount/Revoke以及admin.go epoch/list路径。
- 触发：应用正常启动并进行登录/认证/撤销/WebSocket Session验证。
- 实际：bootstrap调用 New(nativeClient,prefix)，没有managed参数；cache.Open创建 go-redis.Client未添加trace hook。普通路径走原生命令没有操作span；只有 Rotate的 `redis.watch.rotate`及模型缓存 managed路径具有显式span。预期：普通会话Redis调用继承请求/message trace并产生子span，不只给WATCH画span。
- 证据：逐层生产接线审查；`TestAcceptanceNativeSessionGetChildSpan` 模拟原生GET拨号失败，原错正确返回但Ended子span为0，失败：`normal native session GET emitted no Redis child span`。这是故障路径确定性证据；未冒充真实Redis成功请求/collector验证。
- 影响：登录、每次HTTP权限认证和实时Session检查关键Redis路径的故障定位与性能观测；PoolStats/Prometheus不是追踪替代。
- 根因：保留原生DB/ACL/池语义是合理的，但没有为这些必要的原生路径补齐追踪。
- 修复方向：在owned native client加受控、脱敏、传context的hook或窄调用span；保持DB、账号、TTL精度、WATCH、关闭语义。不要直接切换到地址池以形式满足go-zero。
- 同类：Casbin PubSub与epoch/scan原生命令，按生命周期合理建模，不宣称每个长订阅都该占永久span。
- 回归：在真实非零DB和独立ACL的GET/SETNX/pipeline/revoke成功、timeout/cancel下验证parent trace/span与脱敏；应用组合路径及实际OTLP必须验证。

### F05：ModelCache 的同地址 ACL 隔离未防护

- 位置：`server/foundation/cache/model.go:42`、`:54`。锁定依赖 go-zero v1.10.2 `core/stores/redis/redisclientmanager.go:25` 使用 `clientManager.GetResource(r.Addr, ...)`，创建连接时才读取 r.User/r.Pass，固定DB0。
- 触发：同一进程构造两个ModelCache，地址相同、Username/Password不同，依次首次使用；或同进程App重建并更换cache账号，原全局managed池仍在。
- 实际：地址相同就命中第一个已建池；第二个配置所传User/Pass不会创建新的身份连接，可能用错ACL读写或收到权限错误。预期：配置身份隔离得到保留，不能支持时应在使用前拒绝冲突配置。
- 证据：项目透传User/Pass到RedisConf，但无去重/冲突保护；上游确切地址key与闭包初始化逻辑证明凭证不参与池身份。**本项是源码证据，没有执行真实ACL复现**。native Resources.Redis每个名字创建独立Client，不受此根因影响；单App目前只绑定一个CacheRedis，也不证明多缓存消费者已发生实际泄露。
- 影响：复用公开ModelCache构造器或同进程多App/重建场景；不能把所有named Redis的隔离都认定通过。
- 根因：依赖的地址全局缓存语义与对外命名配置语义冲突。已修DB0校验只解决DB误用，不解决账号/密码身份。
- 修复方向：最小可接受方案是对同地址不同身份的managed缓存使用明确拒绝；完整修复复用正确owner/池语义的窄缓存适配器。不能通过地址字符串伪造新地址绕过协议/安全边界。
- 同类：所有NewModelCache调用、未来任何managed Session接线；同时处理已知全局池Close/凭证轮换待办，但不把待办本身重复计缺陷。
- 回归：真实Redis两个ACL账号与不交集key权限，同地址DB0两个实例；相同凭证复用、不同凭证拒绝/隔离、关闭重建、凭证轮换；断言服务端ACL身份，不仅比指针。

## 5. 本轮实际执行与结果

```text
git status --short --branch
  ## main...origin/main                  # 无工作区修改
git fetch origin platform-core
  成功；FETCH_HEAD=51db3a2997070178eb01161fe1b5156fca2c1aab
git archive 51db3a2997070178eb01161fe1b5156fca2c1aab --output=/tmp/pc0001-acceptance/source.tar
tar -xf ... -C /tmp/pc0001-acceptance
  成功；没有切换 main
/opt/goal0042-toolchain/go/bin/go version
  go version go1.25.8 linux/amd64
python3 scripts/check-route-inventory.py
  Verified 48 fixed route registrations.
```

以下Go命令均在临时候选副本的server目录执行，前缀为 `env GOCACHE=/tmp/pc0001-go-build /opt/goal0042-toolchain/go/bin/go`。

```text
test -count=1 -p 1 -parallel 1 ./foundation/nacos ./foundation/httpclient ./foundation/resources
  nacos       ok 0.039s
  httpclient  ok 0.041s
  resources   ok 0.042s

test -count=1 -p 1 -parallel 1 -run '^TestAcceptance' -v \
  ./foundation/nacos ./foundation/database ./platform/authz/adapter/casbinmysql
  TestAcceptanceStaleReadOverwritesCallback       FAIL: want v2, got v1
  TestAcceptanceCloseDuringListen                FAIL: subscription remains installed
  TestAcceptanceSQLDriverErrorRedaction          FAIL: private parameter in status/event
  TestAcceptanceStartupVersionSkipsRevocation    FAIL: old allow + synchronized v2

test -count=1 -p 1 -parallel 1 -run '^TestAcceptanceStartupVersionSkipsRevocation$' \
  -count=5 ./platform/authz/adapter/casbinmysql
  同一权限撤销缺陷5次全部复现（实际生效count=5）

test -count=1 -p 1 -parallel 1 -run '^TestAcceptanceNativeSessionGetChildSpan$' -v \
  ./platform/authn/adapter/redissession
  FAIL: normal native session GET emitted no Redis child span
```

第一次本地Go命令因共享module cache只读而setup失败，未执行用例；按权限流程获准下载缺失依赖后重跑，取得上述基础PASS。此setup失败不归类产品缺陷。

`TestAcceptanceCloseDuringListen` 是对私有对象直接构造的压力调度，确实发现内部Listen/Cancel不串行；但当前公开NewConfigCenter同步完成AddListener后才返回close函数，未证明生产调用可按此调度进入，故**不作为正式F项**。修复时可保留为内部健壮性检查，不把它升级为已确认外部资源泄漏。

没有重新机械执行已被精确SHA CI证明的全量build/race/Admin/HPKE/容器集成；这是本次显式允许的CI复用策略，不宣称本地重新通过所有gate。没有新增生产测试或调整标准。

## 6. 未执行、未验证和后续事项

| 事项 | 状态/原因 |
|---|---|
| DM官方驱动合法来源、真实DM8 | BLOCKED/待开发；默认构建未注册driver，Optional也硬失败，未宣称已支持 |
| Kafka通用Consumer及SASL/TLS | 待开发；真实读消息只来自测试Reader |
| Spring Cloud Alibaba/OpenFeign Java双向互操作 | 待专项验证；无Java fixture结果，不用Go httptest替代 |
| Redis ModelCache owned池生命周期 | 已知待开发；另外F05必须处理凭证正确性 |
| 实际K8s日志/追踪/监控/PVC持久化 | BLOCKED；只审查源码/渲染CI，未获本轮可用独立验收集群的运行证据；不接现有共享/生产环境 |
| 生产TLS/Auth/NetworkPolicy/HA/容量 | 未完成专项加固；overlay明确为开发测试，不把ClusterIP当认证边界 |
| MySQL/Redis/PostgreSQL/Kafka/Nacos重启、断线、长时间资源/泄漏/关闭压力 | 未执行本轮独立真实故障注入；现有CI主要是连通/功能烟测，不能证明这类恢复 |
| 真实多命名异账号隔离、Nacos auth/TLS/namespace、HTTP真实证书SNI | 源码检查和有限unit/CI，不是完整真实集成通过；F05另有源码反证 |
| collector端完整SQL/Redis/WebSocket trace链与日志脱敏 | 未做真实collector读取；SQL与Session已有直接recorder反证，不能签PASS |
| 直接Filebeat→ES、ILM执行/积压/ES bulk失败/重采集 | 源码及Kustomize，缺真实故障运行证据；buffered synthetic CI不能替代全部pipeline |
| Admin浏览器操作、真实微信凭证、实际设备 | 未执行；只复用Admin build、adapter fake和后端runtime证据 |
| 性能预算/P50/P95/P99/内存及高并发耐久 | 无本候选专项测量，不给性能合格结论；本轮低并发复现不是benchmark |

这些缺口没有被伪造成通过，也没有被扩展为本轮开发任务。Issue19/20旧正文的“尚未实施/blocked”与current Goal多条阶段记录是历史检查点；以源码和本次CI为实现证据，仍建议ChatGPT在后续获准文档更新时维护清楚的当前证据索引。

## 7. 建议集中修复与交接

1. 优先F01：修复启动策略/版本一致性，再进行真实双副本撤销与重启回归；这是稳定基线签署前必须解决的P1。
2. 合并修复F02及Nacos初始化/订阅所有权测试，包含真实服务更新、关闭和多订阅；不要把通过的串行config smoke作为竞态修复证据。
3. F03/F04统一完成SQL/Redis实际调用路径的脱敏追踪；保留原始错误身份、DB/ACL/TTL/取消与池语义。
4. F05明确拒绝或正确隔离同地址不同凭证；结合已承认的ModelCache生命周期工作，避免业务侧自己配置第二套池。
5. ChatGPT完成修复、自测并推送platform-core新候选后，复用新SHA完整CI，同时独立重跑受影响场景和本报告列出的真实集成回归；不要在旧SHA上宣称修复验收通过。

候选可继续作为**保留的开发检查点/回滚参照**；由于F01和其余已确认缺陷，**不适合作为已独立验收通过的稳定开发基线**。已实现能力既有大量真实CI通过证据，也有本轮明确反证，整体结论FAIL。PC-0001完整Goal仍未完成；六类已知后续事项分别保持待开发/待验证/BLOCKED。本轮到交付报告为止，不修复、不提交、不推送。

## 附录：独立复现代码

以下用例只是在临时候选副本新增的验收脚本，不属于仓库提交。各段文件名为建议重建位置；执行命令见上文。

### server/foundation/nacos/acceptance_schedule_test.go

```go
package nacos

import (
 "sync/atomic"
 "testing"
 "github.com/nacos-group/nacos-sdk-go/v2/vo"
)

type acceptanceReader struct {
 get func(vo.ConfigParam)(string,error)
 listen func(vo.ConfigParam) error
 cancel func(vo.ConfigParam) error
}
func (r acceptanceReader) GetConfig(p vo.ConfigParam)(string,error){return r.get(p)}
func (r acceptanceReader) ListenConfig(p vo.ConfigParam)error{return r.listen(p)}
func (r acceptanceReader) CancelListenConfig(p vo.ConfigParam)error{return r.cancel(p)}

// The read captures v1, then a watch callback publishes v2 before the read returns.
func TestAcceptanceStaleReadOverwritesCallback(t *testing.T){
 var callback func(string,string,string,string)
 r:=acceptanceReader{
 listen:func(p vo.ConfigParam)error{callback=p.OnChange;return nil},
 get:func(vo.ConfigParam)(string,error){callback("","","","v2");return "v1",nil},
 cancel:func(vo.ConfigParam)error{return nil},
 }
 s:= &validatedSubscriber{client:r,value:"v0",validate:func(string)bool{return true}}
 defer s.Close()
 if err:=s.AddListener(func(){});err!=nil{t.Fatal(err)}
 got,_:=s.Value()
 if got!="v2"{t.Fatalf("new watch value lost: want v2, got %s",got)}
}

// Close cancels before ListenConfig has installed the subscription.
func TestAcceptanceCloseDuringListen(t *testing.T){
 entered,release:=make(chan struct{}),make(chan struct{})
 var active atomic.Bool
 r:=acceptanceReader{
 listen:func(vo.ConfigParam)error{close(entered);<-release;active.Store(true);return nil},
 get:func(vo.ConfigParam)(string,error){return "v1",nil},
 cancel:func(vo.ConfigParam)error{active.Store(false);return nil},
 }
 s:= &validatedSubscriber{client:r,value:"v0",validate:func(string)bool{return true}}
 done:=make(chan error,1)
 go func(){done<-s.AddListener(func(){})}()
 <-entered
 if err:=s.Close();err!=nil{t.Fatal(err)}
 close(release)
 <-done
 if active.Load(){t.Fatal("subscription remains installed after Close returned")}
}
```

### server/foundation/database/acceptance_redaction_test.go

```go
package database

import (
 "context"
 "strings"
 "testing"
 mysql "github.com/go-sql-driver/mysql"
 sdktrace "go.opentelemetry.io/otel/sdk/trace"
 "go.opentelemetry.io/otel/sdk/trace/tracetest"
)

func TestAcceptanceSQLDriverErrorRedaction(t *testing.T){
 const private="private-email@example.invalid"
 recorder:=tracetest.NewSpanRecorder()
 provider:=sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder))
 defer provider.Shutdown(context.Background())
 ctx,parent:=provider.Tracer("acceptance").Start(context.Background(),"request")
 defer parent.End()
 db,mock:=newMockDB(t)
 defer db.Close()
 mock.ExpectExec("UPDATE identity_accounts").WillReturnError(&mysql.MySQLError{Number:1062,Message:"Duplicate entry '"+private+"' for key 'uq_identity_accounts_email_key'"})
 _,err:=WrapSqlConn(db).ExecCtx(ctx,"UPDATE identity_accounts SET email_key=? WHERE account_id=?",private,"synthetic-id")
 if err==nil{t.Fatal("expected driver error")}
 if err:=mock.ExpectationsWereMet();err!=nil{t.Fatal(err)}
 spans:=recorder.Ended()
 if len(spans)==0{t.Fatal("missing sql child span")}
 for _,span:=range spans{
  if strings.Contains(span.Status().Description,private){t.Errorf("private SQL parameter in span status: %s",span.Status().Description)}
  for _,event:=range span.Events(){for _,a:=range event.Attributes{if strings.Contains(a.Value.AsString(),private){t.Errorf("private SQL parameter in event %s",a.Key)}}}
 }
}
```

### server/platform/authz/adapter/casbinmysql/acceptance_start_test.go

```go
package casbinmysql

import (
 "context"
 "testing"
 "time"
 "github.com/DATA-DOG/go-sqlmock"
 "github.com/redis/go-redis/v9"
)

func TestAcceptanceStartupVersionSkipsRevocation(t *testing.T){
 db,mock,err:=sqlmock.New();if err!=nil{t.Fatal(err)};defer db.Close()
 mock.ExpectQuery("SELECT ptype").WillReturnRows(sqlmock.NewRows([]string{"ptype","v0","v1","v2","v3","v4","v5"}).AddRow("p","user","/secret","GET","","",""))
 redisClient:=redis.NewClient(&redis.Options{Addr:"127.0.0.1:1",DialTimeout:10*time.Millisecond,MaxRetries:-1})
 defer redisClient.Close()
 e,err:=NewClustered(db,redisClient,ClusterConfig{Enabled:true,PollInterval:time.Hour});if err!=nil{t.Fatal(err)}
 // Another replica now revokes the rule and commits version 2. The startup
 // query observes version 2; no subsequent change is necessary or promised.
 mock.ExpectQuery("SELECT version").WillReturnRows(sqlmock.NewRows([]string{"version"}).AddRow(2))
 ctx,cancel:=context.WithCancel(context.Background())
 if err:=e.Start(ctx);err!=nil{cancel();t.Fatal(err)}
 cancel();e.Close()
 if err:=mock.ExpectationsWereMet();err!=nil{t.Fatal(err)}
 mock.ExpectQuery("SELECT version").WillReturnRows(sqlmock.NewRows([]string{"version"}).AddRow(2))
 if err:=e.Ping(context.Background());err!=nil{t.Fatal(err)}
 // A poll at the same durable version should repair any startup gap.
 mock.ExpectQuery("SELECT version").WillReturnRows(sqlmock.NewRows([]string{"version"}).AddRow(2))
 e.reconcilePolicyVersion(context.Background(),2)
 allowed,err:=e.Enforce(context.Background(),"user","/secret","GET");if err!=nil{t.Fatal(err)}
 if allowed{t.Fatal("revoked v1 rule still allows access while readiness/poller report v2 synchronized")}
}
```

### server/platform/authn/adapter/redissession/acceptance_trace_test.go

```go
package redissession

import (
 "context"
 "errors"
 "net"
 "testing"
 "github.com/redis/go-redis/v9"
 sdktrace "go.opentelemetry.io/otel/sdk/trace"
 "go.opentelemetry.io/otel/sdk/trace/tracetest"
)

func TestAcceptanceNativeSessionGetChildSpan(t *testing.T){
 recorder:=tracetest.NewSpanRecorder()
 provider:=sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder))
 defer provider.Shutdown(context.Background())
 ctx,parent:=provider.Tracer("acceptance").Start(context.Background(),"request")
 defer parent.End()
 failure:=errors.New("synthetic dial failure")
 client:=redis.NewClient(&redis.Options{Addr:"unused:6379",MaxRetries:-1,Dialer:func(context.Context,string,string)(net.Conn,error){return nil,failure}})
 defer client.Close()
 store,err:=New(client,"acceptance:");if err!=nil{t.Fatal(err)}
 if _,err:=store.Get(ctx,"session");!errors.Is(err,failure){t.Fatalf("unexpected failure: %v",err)}
 if len(recorder.Ended())==0{t.Fatal("normal native session GET emitted no Redis child span")}
}
```

## 最终完整性检查

候选archive逐文件对比：原有文件全部字节一致；仅新增上列4个临时验收文件。

清理结果：临时候选源码、副本内补充测试和隔离编译缓存已删除；报告保留复现代码。原仓库最终仍为干净main，无提交或推送。共享Go module缓存仅下载缺失依赖，没有删除或改写项目依赖锁。
