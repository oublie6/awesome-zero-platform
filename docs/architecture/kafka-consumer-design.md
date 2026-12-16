# Kafka Consumer — PC-0001 阶段 01 详细设计

状态：2026-12-15 用户授权设计；**目标合同，尚未实现或验收**。分支 platform-core；设计基线 a4b492df32e40e476161cdcefcad53ac33a4c196，Round 6 报告仅证明其约定范围内的 PASS，不代表全部 PC-0001 已完成。遵循 [AGENTS](../../AGENTS.md)、[原则 05](../principles/05-simplicity-and-readability.md)、[Named resources](named-resources.md)、[当前 Goal](../goals/current.md)。main、游戏业务、数据库 schema、部署环境不在范围内。

## 1. 范围和当前事实

现有 foundation/kafka/producer.go 提供 Config、Client、Producer.Push/PushWithKey、Open/Ping/Close；使用 go-queue/kq v1.2.2 的同步 Pusher，元数据探针使用 kafka-go v0.4.47，仅明文连接。resources.Config.Kafka 和 Resources.Kafka(name) 为现有具名生产者入口。现有真实 Kafka 测试以直接分区 Reader 验证生产，不能作为消费组测试。server/go.mod 固定 go-zero v1.10.2、Go 1.25.8。CI external_integration 已有可销毁 Kafka 容器、PC_EXTERNAL_TESTS、PC_KAFKA_BROKER、TestExternal.*Real 选择器。

本阶段交付：具名 Consumer、显式 Handler、消费组及分区并行、成功后确认、有限重试/失败隔离、可选 DLQ、SASL/TLS、生命周期/健康、指标/Trace、真实集成与操作文档。保留现有 Producer 合同；独立的认证 Producer 是 PC-0001 既有剩余事项，不因本阶段通过自动宣告完成（本阶段内部 DLQ writer 支持认证）。跨语言、DM、完整 Kubernetes 集群测试由后续阶段交付；不新增业务消息、通用事件总线、outbox、Schema Registry 或跨系统事务。

## 2. 技术选型（固定版本源码核对）

- 首选复用现有依赖，不新增 Kafka SDK。kq.Pusher 不变。
- 已读取 [kq v1.2.2 queue.go](https://github.com/zeromicro/go-queue/blob/v1.2.2/kq/queue.go#L205-L291)：共享 channel 的 processors 在 handler 失败且 ForceCommit=false 时继续循环；后续成功消息可能提交较高 offset。它的字符串 Handler 不提供完整分区/offset/header 合同，Stop 还调用全局 logx.Close。简单配置无法满足本设计的失败隔离和生命周期门禁，故不使用 kq.Queue。
- 使用 [kafka-go v0.4.47 ConsumerGroup/Generation](https://pkg.go.dev/github.com/segmentio/kafka-go@v0.4.47#Generation) 负责 broker group protocol、assignment、heartbeat 和 generation fencing；每个分区独立 Reader（无 GroupID）从 assignment.Offset 读取，显式 Generation.CommitOffsets 提交 next offset，绝不调用自动确认的 group Reader.ReadMessage。
- [固定版本源码](https://github.com/segmentio/kafka-go/blob/v0.4.47/consumergroup.go#L362-L459) 确认 Start 回调退出会结束整个 generation，CommitOffsets 携带 group/member/generation ID；[coordinator timeout](https://github.com/segmentio/kafka-go/blob/v0.4.47/consumergroup.go#L573-L635) 有网络期限，但 CommitOffsets 不接受 context。不能承诺任意瞬间取消。开发前须检查分区 Reader 的 offset 越界行为、单条 fetch/批次内存、并行提交及 coordinator deadline；通过真实组代次和超时测试。若证据证明该版本不能满足硬约束，再提出独立选型修订（franz-go 为备选），不得静默引入并行 SDK、手写 group protocol 或放宽测试。
- go-zero 负责配置解析、应用生命周期、logc/logx；复用现有 Prometheus/OTel；Kafka 专有功能由窄适配器承担。保留 goctl 和已有资源初始化模式。

## 3. 所有权、接口及接入

foundation/kafka 拥有 transport、offset、运行控制；foundation/resources 承担具名配置、验证和资源所有权；apps composition root 显式绑定 Handler、启动及停止。业务 application 拥有消费动作、事务与幂等；Domain 不依赖 Kafka SDK。禁止 foundation 导入 platform/apps/business；禁止消费另一模块的私有表。Kafka broker 中已确认 offset 是消费位置权威，业务数据库是业务结果权威，内存仅持有在途状态。

建议文件（按职责划分，不强制机械拆分）：consumer.go（公开合同、运行/停止），consumer_config.go（校验及认证），consumer_group.go（代次及分区循环），deadletter.go（可选同步 writer），consumer_metrics.go（与现有 metrics 集成）；测试按职责就近放置。

目标公开合同（实现命名可以小幅调整，但语义不得降低）：

~~~go
type Header struct { Key string; Value []byte }
type Message struct {
    Topic string
    Partition int
    Offset int64
    Key, Value []byte
    Headers []Header
    Time time.Time
}
type Handler func(context.Context, Message) error
func OpenConsumer(ctx context.Context, cfg ConsumerConfig) (*Consumer, error)
func (c *Consumer) Run(ctx context.Context, handler Handler) error
func (c *Consumer) Stop(ctx context.Context) error
func (c *Consumer) Ping(ctx context.Context) error
func (c *Consumer) Status() ConsumerStatus
~~~

Run 阻塞，单次启动，不支持同对象 restart；Stop 并发/重复调用安全，停止接收并等待已进入 Handler 的工作，在预算内关闭客户端；停止前未启动也可释放资源。Run 的正常停止与永久失败可区分；Stop 从 Handler 内调用属于禁止的自等待模式。Handler 返回 nil 表示其所有必要持久化已成功；失败绝不能通过异步后台任务伪装成功。调用期间只读使用 Message；若需要异步保留须显式深复制，业务不得在 Handler 返回后继续未完成写入。SDK 类型不泄漏至应用接口。暴露稳定、低基数错误类别，不暴露原始 SDK/业务错误文本。

资源新增 Resources.KafkaConsumers map[string]kafka.ConsumerConfig，与原 Resources.Kafka map 完全独立；Resources.Configured/Prepare 同步纳入新 map，沿用名称规则、排序初始化、独立配置副本、required/optional、环境秘密解析和 reverse close。缺省或空 map 不创建任何 consumer。每个资源只允许一个 Handler；显式类型化绑定，禁止配置中的函数名、反射自动注册。未绑定的已配置资源在应用启动检查中报错，不启动空 Handler。应用拥有 Run/Stop 顺序，先停止消费者，再关闭 Handler 依赖的 DB/Redis/producer；Resources 负责最终兜底释放，不能在 Run 活跃时直接关闭其依赖。无真实业务 Handler 时只提供 test/example，不能虚构业务自动消费。

## 4. 配置合同

示意 YAML（目标字段；在现有 named mode 下补充，原平台 MySQL/Redis bindings 仍需配置）：

~~~yaml
Resources:
  KafkaConsumers:
    orders:
      Brokers: ["kafka:9093"]
      Topic: order-events
      Group: order-service-v1
      Optional: false
      OffsetReset: earliest
      NetworkTimeout: 5s
      HandlerTimeout: 10s
      ShutdownTimeout: 30s
      SessionTimeout: 30s
      HeartbeatInterval: 3s
      RebalanceTimeout: 30s
      MaxAssignedPartitions: 32
      MaxConcurrentHandlers: 8
      ReaderQueueCapacity: 1
      FetchMaxBytes: 1048576
      Retry:
        MaxAttempts: 3
        InitialBackoff: 1s
        MaxBackoff: 5s
      DeadLetter:
        Enabled: false
        Topic: order-events-dlq
      Security:
        TLS: true
        CAFile: /run/secrets/kafka/ca.pem
        SASL: SCRAM-SHA-512
        UsernameEnv: KAFKA_ORDERS_USER
        PasswordEnv: KAFKA_ORDERS_PASSWORD
~~~

默认值：明文且无 SASL（仅兼容本地/现有测试环境）、earliest、其他如上示例；SASL PLAIN/SCRAM-SHA-256/SCRAM-SHA-512 可选，但要求 TLS，不允许关闭证书/主机名校验；TLS 默认系统根，指定 CA 时严格验证文件内容，支持成对客户端证书和私钥文件（如有实际 mTLS 需求则完成真实验证，不可凭配置宣称支持）。不同实例独立 dialer/transport。仅环境变量/挂载文件供秘密；不输出值、原始错误或完整配置。使用同一认证路径做 group、reader、metadata、DLQ writer；不允许明文探针绕过认证。

校验在连接前完成：name/broker host:port/topic/group 非空且格式合法；禁止重复 broker、自身 DLQ 主题、未知枚举、无 TLS 的 SASL、缺少秘密、冲突证书参数；正数期限/资源上限，heartbeat <= session/3，shutdown >= handler+必要网络预算（不保证 join/leave 任意故障都可在预算内完成），backoff 初值 <= 最大值，MaxConcurrentHandlers <= MaxAssignedPartitions；MaxAttempts 包含首次尝试，默认 3，设合理硬上限（建议 10）。单资源固定 topic/group；多 topic 由独立资源表达。同一进程相同 broker 集合+topic+group 的重复配置应拒绝，跨实例共享 group 是合法扩容。连接/凭据/消费策略变化需重启；不支持热替换、运行中 seek 或 reset group。OffsetReset 仅初始无提交位置时选择 earliest/latest；已有提交不得被重置覆盖。保留期导致已提交 offset 越界时必须可观察且拒绝静默跳过，实施前验证 Reader 行为；不满足则停止并修订适配方案。

## 5. 消费算法与 Offset 不变量

默认且唯一 v1 消费模式：At-Least-Once，分区内严格串行（包含 retry/DLQ/commit），跨分区并发。不承诺跨分区顺序、Exactly-Once 或业务副作用恰好一次。

每个 group generation 使用一个受 SDK Generation.Start 管理的 supervisor；为每个 assignment 建立独立 reader/worker，等待全部 worker 退出后才离开 supervisor。空 assignment 时 supervisor 等待代次取消，不立即退出导致 rebalance 风暴。任何 goroutine 在进入 Handler 前验证 generation 未撤销且运行未停止；各分区从 broker assignment offset 初始化，绝不从旧代次内存续读。分区数超过限制时 fail closed、报告资源容量错误，不静默遗弃 assignment。共享有界 semaphore 仅限制 Handler 并发，重试等待和空闲 reader 不长期占用；使用 context-aware acquire。单分区最多一个 Handler 在途；reader 内部队列有界，默认 1，无额外全局消息队列。拉取后若停止/失去所有权，则丢弃未开始的本地消息而不提交。

~~~text
Fetch next record
  -> acquire handler slot (cancelable)
  -> Handler(ctx with deadline)
     success -> release slot -> commit next offset
     error   -> release slot -> bounded retry same record
       exhausted + DLQ on -> synchronous durable DLQ write -> commit
       exhausted + DLQ off / DLQ failure -> park this partition
  -> confirmed commit -> fetch next record
  -> commit failure -> bounded same-offset retry or park; no further record
~~~

提交位置为已完成消息 offset+1；Kafka 可有 offset 空洞，不能强制要求物理 offset 连续，必须保证所读取顺序中没有未完成记录被跨过。例：收到 100、101、103，100 成功提交 101；101 失败时不能处理/提交 103；101 成功才提交 102 并允许处理 103。CommitOffsets 返回错误包括结果未知；只能在仍有效的同一代次重试同一目标，不重新执行已成功 Handler，也不能提交更高位置。永久失败停驻；代次变化后从 broker 实际提交恢复，允许重复 Handler/DLQ。并行分区的提交经单一可取消 commit gate 串行进入 SDK，避免自身 deadline/顺序竞争；每次只提交本分区、有效代次的 next offset，绝不带其他分区未确认数据。实测 heartbeat/commit 共享连接的 deadline 竞争与最大耗时。v1 不做异步 commit/batch commit；性能测量证明需要再单独设计连续完成水位。

幂等：业务优先使用事件 ID 或 (逻辑集群标识, topic, partition, offset) 与消费者业务身份去重，在业务事务中持久化处理结果；相同 offset 重投不可重复扣款、写入等。无通用 Redis 去重或跨 Kafka/DB 原子承诺。Handler timeout 是协作式 context 取消；不能用遗弃 goroutine 实现伪超时，必须等待返回或报告真实不配合。成功但超时/取消竞态保守不提交，接受重放。

## 6. 失败处理、DLQ 与背压

Retry 采用有上限的指数退避及 jitter，可取消等待；业务可用类型化永久错误跳过剩余重试，但不跳过确认规则。panic 作为受控 Handler 失败（不记录原始 panic 文本），不能吞掉后继续提交。取消与代次撤销不是 poison message，不计普通业务重试、不写 DLQ。broker/commit/handler/DLQ 错误分别分类。网络瞬时错误按有界退避恢复；认证/配置永久失败进入明确 Failed，不进行高频死循环。

DLQ 关闭时，失败分区 park，保留未提交位置并告警，其他分区继续；不退出 Generation.Start 子回调触发全组反复重平衡。运维排障后滚动重启恢复，重分配也可能重试该记录，v1 不提供越过 poison 的 API。DLQ 开启时使用同集群预建独立 topic，独立同步 kafka-go Writer，RequireAll、Async=false、禁止自动创建 topic。写入保留原始 key/value、原始 headers（明确限制和大小）、受控元数据 source-topic/partition/offset/group、失败类别/attempts 和稳定来源 ID；不包含原始业务异常、密码等。保留策略、访问控制由 topic owner 决定；不能写入与业务 topic 同名。确认 DLQ 成功之后才允许确认 source；DLQ 成功但 source commit 未知可产生重复 DLQ，按来源 ID 去重；不承诺事务式一次性投递。DLQ 失败或超限必须 park，禁止静默丢弃。DLQ 中业务数据按原主题敏感级别管理。

背压：分区 worker 同步处理与提交，停驻不再向业务投递；限制 reader queue、分区数、并发数、fetch bytes。SDK 内部预取、解压、broker 首批超限和协议开销不能简单等同于 FetchMaxBytes；测试真实大消息并定义 broker/topic 上限、进程资源预算与超限拒绝行为。不得截断数据或把未接收数据算作已确认。默认预算是初始假设而非生产 SLO；至少测量 1/4/16 分区、1/4/8 handler、1KiB 与较大消息、慢分区和重试，记录吞吐、commit/handler P95/P99、heap、goroutine、lag 和 RSS，持续运行后无无界增长。

## 7. 生命周期、Rebalance 与健康

状态：Created -> Joining -> Running（可合法零 assignment） -> Draining -> Stopped，永久错误 Failed。分区独立 Running/Retrying/Parked/Revoked；状态通过不可变快照或简短锁发布，禁止锁内调用 Handler/SDK/用户回调。Required readiness 依据已启动、近期成功组会话、必需 topic/认证及无停驻/永久故障；正常零 assignment 不是失败。Optional 不拖累全局 readiness，但自身 status/metrics 必须真实；Optional 不能容忍配置错误。Ping 是有界认证元数据探针，不等于组健康；无消息不是不健康。Liveness 不能因 poison 或 broker 短暂离线触发无休止重启。探针采用缓存/有界周期，避免每次 HTTP readiness 请求无限累加网络操作。

Rebalance：SDK generation context 取消即停止派发、取消未完成 Handler/退避/fetch；旧代次不得启动新 Handler 或 commit，已发出的 commit 由 broker generation fencing 和返回结果决定。supervisor 等待全部 worker/reader 清理，再接受新 generation；不得将旧代次 completion 应用到新代次。跨实例已经执行的业务副作用无法通过本地 fence 撤回，必须幂等。若 handler 不响应取消，则报告卡住，不伪造停止/重新派发。正常 shutdown 先停止入站/新 fetch，保留当前有效代次完成已在途 Handler 和成功确认（不启动新 retry）；之后关闭 group 离组及 reader/writer/transport；若发生 rebalance 或超时，则取消并不提交不确定记录。Stop(ctx) 返回 deadline 时必须明确清理尚未完成，不能宣称资源已关闭；保留一个真实完成信号，禁止重复创建关停 goroutine。应用层超时策略必须保持依赖不被活跃 Handler 使用后关闭，最终进程终止由运行环境处理。核查 join/sync/leave 的 SDK 组合期限，实测网络黑洞与 rebalance 中 shutdown，不能靠无界 Close 或假成功满足验收。

## 8. 可观测性

沿用现有 Prometheus 注册/OTel provider 和 go-zero 结构化日志，不建立额外全局 provider。每个 resource 静态名为主要 label，结果/阶段使用固定枚举；topic/group 仅在配置规模可控时使用；不以 offset、key、payload、用户 ID、原始错误、动态 URL、trace ID 作 label。指标：received/processed/failed/retry/dlq/commit 计数，handler/commit duration histogram，assigned/inflight/parked/ready gauges，rebalance 次数/耗时，last-success 与 lag。Lag 必须定义为 broker log-end 与 group committed next offset 的差，在无 offset/无权限/采集过期时标记 unavailable，不能填 0；独立有界采样、禁止每条消息查 broker；说明 read isolation 与 log-end 语义。分区细节放在有界诊断快照而非无限 series。日志不含消息体、key、headers、秘密或原始错误；可记录 resource、partition/offset（按部署隐私约束）、stage/error class。Trace 从 Kafka headers 提取 W3C context，绑定真实 generation/handler cancellation，每条处理与重试建立有限 span；DLQ 写入传播 context，不复制任意不可信追踪 baggage 到日志；验证实际跨 producer/consumer trace。重复启动/关闭不能重复注册指标或泄漏 worker。

## 9. 实施顺序与可交付检查点

A. 核对 pinned 源码：验证组代次/reader offset 越界/取消/timeout/transport；明确安全模式和配置校验；先写确定性 contract 测试。
B. 实现 generation supervisor + 分区 worker + commit gate；Retry、park、DLQ；保持最简单串行分区逻辑。
C. Named resource prepare/bind/rollback、app lifecycle、readiness/status、metrics/trace；更新外部 client YAML 示例和 named-resources 文档。
D. 扩展 disposable Kafka fixture（至少 3 分区、唯一 topic/group、预建 DLQ、真实 SASL/TLS listener 或独立认证 fixture），真实故障与重启测试；不改生产环境。
E. gofmt、go mod tidy parity、unit/race/build、全量 ci/full、真实 external_integration、性能/资源记录；完成文档及自审后冻结 SHA 交 Codex 独立验收。若本地不可用依 AGENTS 使用 GitHub API + CI，不伪造 go.sum、测试或部署证据。

## 10. 验收矩阵（所有目标均待实现/验证）

| ID | 必须验证的行为 |
|---|---|
| C01 | 无消费者配置时原 Producer/应用行为不变；多资源隔离、非法配置、secret redaction、重复组/handler、部分初始化失败逆序回收 |
| C02 | 真实 3+ 分区、同组两实例各自 assignment、同分区有序、不同分区并行；空 assignment 稳定 |
| C03 | 同分区中间记录失败，后续记录不被确认；其他分区继续；直接读取 broker committed offset，而非只查内存或 mock |
| C04 | 有限 retry、永久错误、panic、取消；DLQ off park；DLQ on 真实消息和 offset 校验、写失败不确认、提交失败可能重复 DLQ |
| C05 | Handler 持久化前/后进程停止、commit 前/后停止、commit 响应丢失；重启按 broker 位置重投，业务幂等 fixture 结果一致 |
| C06 | 扩缩容、组代次撤销时旧 callback 晚返回、旧提交失败、无旧状态覆盖；真实 broker 验证而非只模拟 generation |
| C07 | 首次 earliest/latest、已有 committed offset 优先、保留期越界、offset 空洞、topic 分区增长与上限 |
| C08 | broker 断开/恢复、错误密码、SASL PLAIN/SCRAM 两种哈希、真实 TLS 可信/不可信 CA 和 hostname；DLQ/metadata 同认证；未执行能力标 BLOCKED |
| C09 | Stop 重复/并发/未启动、空闲/重试/commit/rebalance/慢 handler、deadline 与不合作 handler；资源清理及依赖关闭顺序，race 无泄漏 |
| C10 | slow/poison 分区不阻塞其他分区，queue/handler/partition 上限，超限大消息，持续压测 heap/RSS/goroutine 与 lag |
| C11 | required/optional 健康分离、零 assignment 正常、broker outage/park/恢复反映 readiness，禁止 liveness 重启风暴 |
| C12 | 实际 Prometheus 指标与 lag unavailable、OTel trace 传播、重复注册/关闭、安全日志；既有 SQL/Redis/Nacos/HTTP/Admin 全量回归 |

执行建议（server 目录，Go 1.25.8）：go test -count=1 -p 1 ./foundation/kafka ./foundation/resources；go test -race -count=1 -p 1 ./foundation/kafka ./foundation/resources；PC_EXTERNAL_TESTS=1 PC_KAFKA_BROKER=... go test -count=1 -p 1 -parallel 1 -timeout 4m -run '^TestExternal.*Real$' ./foundation/kafka（扩展 CI budget 时须依据实际耗时）；已有 ci/full 全部 jobs。用隔离 fixture，记录准确 SHA、broker 版本/配置、测试命令、实际断言/offset、资源指标、错误及清理结果。真实认证、网络故障、进程恢复不得以 Mock 替代；开发未通过不交付验收。Codex 独立 PASS 后才标阶段完成；PC-0001 仍有其他阶段，不归档。

## 11. 兼容与回退

新配置缺省关闭（map 不存在）。不修改原 producer API、topic/ACL 或数据库；不自动创建主题、修改已存在 group offsets、重置数据或开启线上消费。部署时先准备 ACL、主题、业务幂等、资源预算和隔离测试 group；回退先正常停止新 Consumer，再删除新配置并回退代码。已提交 offset/业务副作用不会随代码回退自动撤销，任何重放或重置需要单独业务授权。阶段 01 仅设计，未运行测试、未改生产代码、未发布镜像；后续以实际 CI 和独立验收为准。

## 12. Implementation checkpoint adjustment (2026-12-15)

Pinned reader.go lines 1380–1406 and 1455–1479 confirm both runtime and initialization paths can silently skip an expired absolute offset even with OffsetOutOfRangeError enabled. Therefore use the existing kafka-go Conn.ReadBatchWith and explicit absolute cursor instead of high-level Reader. One synchronous fetch/processing loop per assigned partition, no additional prefetch queue (ReaderQueueCapacity must be 1). A successful EOF can move only the local cursor across compacted tail records; only successful handler or confirmed DLQ plus explicit generation commit changes broker position. Network I/O uses bounded deadlines; the legacy SASL handshake gets a fallback socket deadline where SDK has none. The SDK still owns group protocol and fencing. Initial latest is resolved on assignment without a committed offset; if no message is ever confirmed, a subsequent assignment can resolve a newer log end, consistent with Kafka offset-reset semantics. Configure earliest if that is unacceptable. No new Kafka SDK. SCRAM activates existing kafka-go transitive modules; exact tidy parity remains a CI gate.

This is a source candidate, not verified implementation. Remaining resource wiring, tests and full evidence are separate incremental checkpoints; all C01–C12 gates remain required.

## 13. Implementation use and evidence boundaries

Candidate usage: define a real Handler in the owning application module, and explicitly return a map keyed by KafkaConsumers resource name in bootstrap.NewWithKafkaHandlers(configFile, bind). The binder receives the assembled ServiceContext and returns (map[string]kafka.Handler, error). Resource owner validates all bindings, attaches metrics to the existing application registry and starts each consumer. The stock app-api has no business subscriptions and rejects unbound consumer configuration. For a standalone process use OpenConsumer, attach metrics if needed, Run, Stop with a deadline, and wait Done before releasing Handler dependencies. Use the YAML example in external-clients-example.yaml; no consumption is enabled by default.

CI builds ephemeral localhost Kafka 3.9.1 TLS/SASL listener and registers disposable PLAIN/SCRAM users; source topics/groups are unique per test and Compose volumes are destroyed. Tests query actual broker offsets. C01–C12 are not all proven by these tests alone: crash and unknown commit replay, actual retention deletion, network interruption, forced shutdown, large-record/soak budgets, and actual cross-process trace evidence remain pending until executed. mTLS configuration support is not mTLS qualification. Record exact source SHA and actual CI results, not claimed success from source alone.


### Stage 01 acceptance repair: lifecycle and idle fetch semantics

- Commit admission is serialized by the existing commit gate and checked under the lifecycle lock against the original force-stop and SDK generation signals, including after Handler/DLQ and before every attempt. Force-stop closes admission under the same lock. A previously admitted SDK call is synchronous and not cancellable by the application; its actual broker result remains authoritative. Normal drain permits already-admitted successful Handler work to confirm while the generation is valid, but does not admit new Handler attempts. No claim of interrupting an already admitted network operation.
- Status and lag freshness synchronously require the original SDK generation to remain valid. Cached health does not override a revoked generation. A valid empty fetch at the known high-water mark is normal polling in kafka-go v0.4.47, including its synthetic RequestTimedOut and matching Batch.Close error. No cursor movement, reconnect or fetch_error is attributed to that case. Other protocol, transport, offset and decoding errors retain the existing recovery/park rules.
- The fixed `rebalance` outcome counts observed SDK generation revocations during ongoing operation (not initial membership or owner shutdown). The `rebalance` histogram stage measures from locally observed revocation to installation of the next valid assignment, including worker cleanup and group rejoin; an incomplete rebalance has a count but no completed duration. This is not a broker-wide measurement or a readiness-probe duration. The existing `generation` outcome still includes initial membership.
- An owner stop before scheduled Run is classified separately from real run failure, preserving the single-use Run contract. Real-broker tests wait for partition leaders using bounded read-only probes and retry only explicit broker leader rejections, never a write with unknown outcome.
