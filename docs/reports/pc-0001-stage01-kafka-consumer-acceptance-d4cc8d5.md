# PC-0001 阶段 01 Kafka Consumer 独立验收

2026-12-15 · Codex · **FAIL，不建议将 d4cc8d5 确立为阶段 01 稳定基线。**

强制停止超时后，尚未完成的 Handler 仍有机会发起新提交。另一个独立问题是健康的空闲分区会周期性重连，导致必需消费者的就绪探针反复失败。两者均已在隔离 Kafka 3.9.1 上复现。建议优先修复停止时的提交边界，再处理空闲读取及就绪状态。PC-0001 保持 `in_progress`，留给 ChatGPT 处理，不开展下一阶段。

## 1. 基线、流程和环境

- `oublie6/awesome-zero-platform` · `platform-core`。设计基线 `66b8d698e6e5849995a0d7f1498f69ab78914c66`，受验提交 `d4cc8d5d475a584209bab95750b8b12c9304bc1b`，tree `0a5570f2f1cbc0fb12e74be5836fecc53257f95d`。原工作区有未跟踪内容，保留原状。独立单分支克隆至 `/tmp/k01`，执行 `git pull --ff-only origin platform-core`，核对远端和干净 HEAD。
- 按 AGENTS、current、原则 05、[详细设计](../architecture/kafka-consumer-design.md)、[具名资源](../architecture/named-resources.md)和 [YAML 示例](../architecture/external-clients-example.yaml) 检查。比对全部 6 个提交的最终差异，24 文件，+2475 / −40，`git diff --check 66b8d69 HEAD` 通过。覆盖 workflow、忽略规则、Compose、证书脚本、四份文档、bootstrap、Kafka 的六个实现和四个测试文件、resources 四文件与 go.mod。go.sum、Producer、schema、业务模块及生产部署清单无变更。
- [CI #1707 / Run 49507115050](https://github.com/oublie6/awesome-zero-platform/actions/runs/49507115050) 按完整 SHA 和 push 事件检索，completed/success，8/8 成功，另查同 SHA 的 `ci/full` 为 success。核对 unit、integration、external_integration 和 runtime 日志中的完整 SHA。unit 日志含 Go 1.25.8、goctl v1.10.1，external 的 Kafka 包 46.178s，integration 启用真实依赖。其他 Job 采用结果记录。Node 配置为 22，未认定具体补丁版本。

| Job | ID | Job | ID |
|---|---:|---|---:|
| unit | 152412000830 | integration | 152412001392 |
| secure_envelope | 152412001443 | log_integration | 152412001512 |
| admin_web | 152412001527 | external_integration | 152415679405 |
| runtime | 152417594373 | report | 152419192953 |

Linux amd64，8 个可见 CPU、约 7.75 GiB 内存，复用 Go 1.25.8 和模块缓存，补取 go.mod 中的 xdg-go 间接模块。Docker 29.7.2、Compose v5.5.0，单节点 KRaft `apache/kafka:3.9.1`（镜像摘要前缀 `4ceccc577f03`），副本数 1，临时项目 pcstage01。本地使用仓库的基础与安全 Compose 配置及临时覆盖，JVM 256–640 MiB，offsets 内部主题 4 分区，保留期检查与 cleaner backoff 均 1s。仅本机回环端口、临时证书与合成测试数据。首次提取初始化命令时多选了 CI 的全套服务启动行，在拉取阶段中止，后续只启动本项目临时 Kafka。无生产或外部目标测试。

## 2. 发现与复验标准

以下 Kafka 路径相对 `server/foundation/kafka/`。位置均指受验提交。各项按同一根因归并。

### K01 · P1 · 强制停止超时后仍可能启动新的 offset 提交

**证据。** 原有 `consumer_recovery_test.go:153–203` 的 forced 分支在本地报 `condition not satisfied: broker drain boundary`。补充 `TestStageForced` 将 GOMAXPROCS 暂设为 1，在同一分区写两条，第一次 Handler 已进入但阻塞。调用 BeginStop 和带 100ms 期限的 Stop。确认 Stop 返回 DeadlineExceeded、force 已取消且 Done 未关闭。随后立刻放行 Handler 返回 nil，等待停止完成，直接 OffsetFetch。四个独立新组结果相同。

```text
deadline -> release -> broker 1 calls 1 local confirmed true    (4/4)
expected broker -1, no confirmed commit
```

**原因与影响。** `consumer.go:178–211` 在外部期限或内部定时器触发时取消 c.force。`consumer_group.go:30–37` 通过 context.AfterFunc 异步转发到 active。Handler 释放后，`:275,295,311–316` 只检查派生上下文。调度器尚未执行回调时，已经超时的任务仍可穿过提交门。实验中超时时 Handler 尚未返回，排除了已发出 commit 只是在等待响应的情况。Done 保持未关闭和拒绝第二条派发都正确，但重启会从 1 开始，失去了合同要求的保守重放。未据此推断业务写入已经丢失。内部超时和重试提交共用此路径，未分别量化发生概率。

**建议。** 让强制取消和提交准入有明确先后，检查真实停止信号与代次，覆盖 Handler 返回、DLQ 返回、等待 commit gate 后及每次重试，保留正常 drain 对在途成功任务的确认。使用上述单线程调度、原 forced/graceful、真实 broker 和重启断言复验。已经发出的提交仍按不确定结果处理。

### K02 · P2 · 正常空闲轮询被计为故障并触发重连

**证据。** `TestStageIdle` 仅配置 Brokers、Topic、Group。一个空分区，首次就绪后每 60ms 采样 100 次，无网络故障、无重平衡。实测 `idle dials 8 ready samples 34 unready 66 map[fetch_error:5 generation:1]`，随后写入第一条可正常提交到 1。另一个真实追踪测试仅处理一条消息，等待 lag 刷新期间出现 8 次 fetch_error。前者是默认退避参数，后者使用仓库集成配置。

**原因与影响。** kafka-go v0.4.47 的 `conn.go:855–865` 在高水位等于当前位置时构造空集，`message_reader.go:125–128` 返回 RequestTimedOut。SDK 自身 `reader.go:1371–1379` 将它作为可继续轮询的情况。候选 `consumer_group.go:196–213` 把非 EOF 当成放弃连接的错误，`:105–134` 置 Recovering、递增 fetch_error 并退避重拨。`consumer.go:156–172` 因此判为未就绪，`resources/resources.go:215–228` 将 required 消费者纳入全局探针。空闲时产生误报、额外连接和投递等待。可选资源不会拖累全局 readiness。未观察到 liveness 主动重启。

**建议。** 区分正常空批次与真实网络超时，按 SDK 合同关闭批次、保留正确位置、继续轮询。真实失联、越界、解码失败仍须如实报告。复验应跨多个 MaxWait、退避与心跳周期，检查连接数、错误计数、就绪、第一条投递及真实断网恢复。

### K03 · P3 · 缺少设计要求的重平衡耗时

`consumer_group.go:50` 记录 generation，`consumer_metrics.go:26–57` 与全部 observe 调用只产生 handler 和 commit 耗时。实际 registry 的 generation 计数和处理直方图可见，缺少重平衡耗时，首次加入也计入 generation。设计第 8 节要求单独观察重平衡次数和耗时，当前无法从指标判定重新分配耗时。建议明确从撤销到下一代可用的口径，复用固定枚举，避免以代次 ID 作标签。以两个实例加入、退出前后的 Gather 差值回归。

### K04 · P3 · 新主题尚未就绪时集成 fixture 偶发失败

`consumer_integration_test.go:23–44,55–75` 在 CreateTopics 成功后立即发送，首写失败统一为 produce fixture failed。原套件 Offset、Crash、Drain 在不同轮次分别于 `:217`、`consumer_recovery_test.go:81,161` 中止，尚未进入消费断言。独立 `TestStageFixtureProbe` 连续 15 个新主题首写有 9 次成功、6 次明确返回 Kafka 码 6（Not Leader For Partition），后者等待后再写成功。16 分区预装数据也两次返回码 6。原始通用错误未保留错误码，不能断言每次都同因。此项影响回归稳定性，与 K01 分开。建议在发送前有界等待全部目标分区 leader 就绪，保留安全的错误分类。未知写入结果不能盲目补写造成 fixture 重复，更不能放宽消费断言。

### K05 · P3 · 启动后立即正常停止时产生错误日志

`resources/kafka_consumers.go:50–59` 异步调度 Run 后直接返回。若 `StopConsumers:66–87` 先调用 BeginStop，未启动对象先完成关闭，`consumer.go:242–251` 的 Run 随后按已关闭拒绝启动。资源层对所有 Run 错误统一记录 error。`TestStageBinding` 在正确绑定返回后立即 Stop 两次，两次独立执行都关闭成功且捕获 `resources/kafka_consumers.go:55 Kafka consumer stopped with an error`。这会误报正常关停，未发现依赖提前释放。建议区分由资源所有者先行关闭导致的未启动与真正的运行失败，保留后者告警。

### K06 · P3 · 代次取消与就绪快照之间有短暂窗口

`consumer_group.go:30–37,76–84` 先派生 active 和 intake，监督协程收到 intake.Done 后再清 LastGroupOK。`consumer.go:155–164` 的 Status 只看缓存。原独立 `TestStageRebalance` 在 Handler 收到撤销的瞬间要求未就绪且 offset=-1，组合断言失败。另设 `TestStageGeneration` 逐项记录，普通运行看到 Ready=true，约 1.21ms 后为 false，此时旧 Handler 仍阻塞，offset=-1。Race 运行首次观察便为 false。说明存在调度相关的短暂陈旧窗口，未观察到旧状态覆盖新提交。建议让就绪判定同步感知当前代次失效，并在可控的撤销屏障两侧验证。该项与 K02 持续的空闲误报方向相反。

## 3. C01—C12 证据矩阵

表中的 PASS 只针对所列行为。FAIL 以独立行为证据为准，不抵消同一行已验证的部分。

| ID | 结论 | 核验结果 |
|---|---|---|
| C01 | PASS，另见 K05 | 未配置时原 bootstrap 和真实同步生产者通过。重复订阅、缺失绑定、重复启动、无效配置与环境引用被拒；配置切片独立。TestStageOwner 在第二个 Consumer 主题不存在时验证已打开依赖逆序关闭；冲突注册全部回滚后再启动成功。TestStageBinding 经真实 YAML 加载验证 stock New 拒绝未绑定配置、显式绑定与重复 Stop。 |
| C02 | PASS | 仓库真实三分区双成员，重分配后投递受控。TestStageGeneration 观察 1+0 分配持续 7s，零分配成员保持就绪。TestStageCap 对 16 分区各发两条，阻塞前 8 个 Handler 1.2s，全部 Broker offset 仍 -1，放行后各为 2，实测峰值 8、调用 32、顺序错误 0。 |
| C03 | PASS | 原 GroupReal 在中间记录失败时三分区分别提交 1、1、1，失败分区后续消息未处理。TestStageLagSlow 将 panic、慢 Handler 和正常分区并置，panic 两次后停驻，慢分区未放行时为 -1，另一分区已为 3，放行后为 1、1、3。 |
| C04 | PASS | 永久错误一次，普通失败与 panic 有界重试，等待中停止无第二次调用。删除专用 DLQ 后 TestStageDLQFail 两次处理，源 -1、独立分区 1。TestStageDLQReplay 在 DLQ 已可读时让第一次源提交未送达，源仍 -1，重启后到 1；两条 DLQ 的 key、value、普通头、来源 topic/group/partition/offset、尝试数及 64 字符来源 ID 符合，来源 ID 相同。 |
| C05 | PASS，强制停止另见 C09 | TestStageEarlyCrash 子进程在产生副作用前退出 34，重启从 -1 到 1。原 CrashReal 的两个子项分次跑通，已落盘未确认时重复第一条，已确认时不重投第一条，O_EXCL 幂等结果一致，最终 2。TestStageLost 在真实提交响应送达 SDK 前丢弃响应，Broker=1、本地 LastSuccess 为空，重启后第一条 0 次、第二条 1 次，最终 2。 |
| C06 | PASS，状态窗口见 K06 | 实例加入、离组、撤销与 BeginStop 并发均有真实证据。TestStageFence 让旧 Handler 迟于新成员提交 2 才返回，最终 2，旧实例无成功提交。TestStageSDK 单独用固定 SDK 验证旧代次尝试提交 1，Broker 返回 25 Unknown Member ID，位置保持 2。长测期间心跳与逐条提交共存，未见错误推进。 |
| C07 | PASS | 原 OffsetReal 复跑通过，首次 latest 不读旧消息，重启 earliest 尊重已有提交。retention.ms=3500 后 log start/end 均为 6，历史提交 1，追加新消息后启动停驻、调用 0 次、提交仍 1。真实压缩后批次 [1,2,3] 处理 [1,2] 停在提交 2；另一次 [0,2,3] 处理 [0,2] 停在提交 1。扩分区 1→2 消费新增分区，2→3 超过配置上限 2 后 Failed、Assigned=0。 |
| C08 | PASS，mTLS 未验证 | CI 与本地三种 SASL 均通过 TLS 上的 metadata、group、fetch、DLQ 及源确认，错误测试密码、无可信根均被拒。TestStageHostname 以 localhost 连接仅有 127.0.0.1 IP SAN 的证书，命中主机名错误。TestStageOutage 暂停独立 Broker，观察未就绪，恢复后可提交 1→2。 |
| C09 | **FAIL** | K01。原 graceful 单测选择器在真实 Broker 通过，forced 两轮未满足 Broker 断言。独立普通运行 4/4、Race 2/4 失败，均无 DATA RACE 报告。启动前、重复及 12 路并发 Stop 正常，重试等待可取消。黑洞下 100ms Stop 明确返回 deadline，约 5.08s 后 Done。Owner 超时保留实际生产者及借用句柄，释放后重试 Close 成功。 |
| C10 | PASS，见性能表 | 队列只允许 1，分区与 Handler 容量有硬限制。每分区同步读取，128 KiB 值遇 4 KiB 上限时停驻，两个分区位置分别 -1、2，未截断提交。慢、停驻及健康分区并存仍能推进。 |
| C11 | **FAIL** | K02、K06。真实必需 Consumer 加入全局探针，离线 optional 不阻塞 required，未启动、停驻、真实中断与关闭均能报告异常。零 assignment 稳定，非零 assignment 正常空闲时不稳定。 |
| C12 | **FAIL** | K02、K03、K05。真实注册表记录 received=1、handler_error=2、retry=1、dlq=1、committed=1。无提交时 unavailable/NaN，三分区末端 3、1、3 减提交 1、1、3 得 lag 2，追平后 0。独立子进程通过 kq.PushWithKey 注入 W3C，父进程真实 Handler 两次和 DLQ span 共 3 个，导出的 TraceID 和父 SpanID 匹配。已检查指标回滚、重复注销与未改路径的 CI。 |

## 4. 架构与简单性

- 复查模块缓存中 go-queue v1.2.2 的 `kq/queue.go:205–291`、`pusher.go:128–144`。原 kq.Pusher 同步路径和 OTel 注入保留。共享队列处理失败后继续处理更高位置的风险与本设计冲突。Consumer 复用现有 kafka-go v0.4.47，未引入第二个 SDK。
- `consumergroup.go:344–459,464–546,776–873,1146–1203` 对应代次、分配、心跳、分区变化、负值初始位置和显式 next offset。复查 `conn.go:449–471`，SDK 会返回分区提交错误。join/sync 的期限包含 rebalance 或 session，不能将 NetworkTimeout 误作总关停上界。TestStageSDK 在第一次真实成功提交后于调用返回处注入一次不确定错误，同代次同目标提交两次，Handler 一次，Broker 为 1。这与 TestStageLost 的真实连接响应丢失分别验证。
- `reader.go:1380–1406,1455–1479` 会把过期绝对位置移到 log start。改用 Conn 有直接依据。`consumer_group.go:140–244` 校验边界、按本地 next 重新定位，仅成功处理并确认后更新逐条位置，正常批尾允许跨过压缩空洞。放弃批次关闭 Conn 与 Batch，重连再定位。未见跳过中间失败记录的证据，空闲错误分类见 K02。
- 公开 Handler 不泄漏 SDK 类型。foundation 负责协议、重试和资源，apps 显式绑定，platform 无变更。单 supervisor、分区协程、处理槽和提交门各有用途，未发现引入通用总线、重复组协议或额外持久状态。主要可读性负担是多层 context 的取消顺序，K01 和 K06 给出了具体时序证据。建议局部简化停止条件和信号来源。
- `consumer_config.go` 复用环境引用与 X.509，Dialer、Transport、内部 writer 共享配置。检查错误路径及样本日志，未见合成业务错误文本、秘密或消息内容出现在消费日志。指标仅用资源和固定 outcome/stage，未见按 offset 动态建标签。受检样本不等于覆盖任意 SDK 错误和所有日志出口。
- 所有消费者先关闭准入，依赖随后按栈逆序释放。消费者之间 BeginStop 遍历 map，等待及注销按名称升序，不保证消费者逐个逆序完成。未观察到消费者相互借用依赖。App.Stop 超时后按现有实现保留依赖至进程退出；资源所有者可重试 Close，不将此能力扩大为 App.Stop 会自动补做关闭。

## 5. 性能和资源边界

预装合成数据后启动 Consumer，从启动前到所有分区 OffsetFetch 确认计时，含入组与检查开销。每个分区按预期序号逐条比对，验证 Value 长度及结束时 committed 计数。短测 Handler 请求睡眠 300µs，长测 5ms。仅临时性能用例在 Run 前给现有 observe 调用接入更细的 Prometheus 指数桶（1µs 起、倍率 1.25），不改变处理、同步提交或重试。下列 P95/P99 是累计桶首次达到分位数的上边界，单位 ms，四舍五入。独立注册、注销和 trace 验证使用候选原始指标。

| 分区 / 并发上限 | Value | 总条数 | 条/s | Handler P95/P99 | Commit P95/P99 | 实际并发峰值 |
|---|---:|---:|---:|---:|---:|---:|
| 1 / 1 | 1 KiB | 1,200 | 92.4 | 7.52 / 22.96 | 28.70 / 70.07 | 1 |
| 4 / 4 | 1 KiB | 4,000 | 296.6 | 3.08 / 7.52 | 9.40 / 22.96 | 4 |
| 16 / 8 | 1 KiB | 8,000 | 207.1 | 3.85 / 14.69 | 18.37 / 44.84 | 4 |
| 4 / 4 | 256 KiB | 128 | 155.1 | 6.02 / 11.76 | 18.37 / 44.84 | 2 |
| 4 / 4 慢处理 | 1 KiB | 40,000 | 152.7 | 18.37 / 56.05 | 28.70 / 70.07 | 4 |

16 分区短测自然峰值 4，另用阻塞屏障实测 8 路上限。首次长测 155 秒到 35,725 条，160 秒触及临时观测上限，未计通过。16 分区首写当时也未稳定。保留全部条数和断言，临时预装等待由 400ms 调至 5s、长测观测上限调至 420s 后重跑两项，均通过。

长测用时 261.97s，分区最终均提交到 10,000。received、processed、committed 均 40,000，generation=1。fetch_error=201，不能将其全部归于空闲轮询或真实断网。每约 5 秒采样共 52 次，HeapAlloc 2.0–3.8 MiB、RSS 22,728–24,380 KiB、goroutine 23–26。第 5 秒 lag 不可用，第 10 秒缓存值 39,216，最后周期样本 487；最终由 Broker 位置确认追平。短时间内没有观察到持续单向增长。Stop 后等待 250ms 并 GC，HeapAlloc 1.8 MiB、RSS 23,312 KiB、goroutine 9。另以 Race 重复 6 轮 Open、注册、Run、Stop、注销，每轮登记表为空，8 个文件描述符、8 个 goroutine；最后栈检查无残留 partitionLoop、sampleLoop、serveGeneration、group.run、heartbeatLoop 或 partitionWatcher。该结果不证明任意运行时长或任意压缩比下的内存上限。

已用同项目 Compose 参数执行 `down -v`，检查项目容器、数据卷为空并清理临时证书。未更改其他项目。

## 6. 命令与结果索引

下列从干净检出根目录开始。TLS 环境由候选脚本生成，另按 `.github/workflows/ci.yml:249–251` 分别初始化两种 SCRAM 与 producer 测试主题，替换为相同的本地项目和 Compose 文件参数。省略临时凭据。Go overlay 均映射到新增的临时测试名，未替换候选文件。

```bash
export PATH=/opt/goal0042-toolchain/go/bin:$PATH GOMAXPROCS=2
bash scripts/ci-kafka-tls.sh
docker compose -p pcstage01 -f deploy/integration-external/compose.yml \
  -f deploy/integration-external/compose.kafka-secure.yml -f /tmp/kstage/limits.yml \
  up -d --wait --wait-timeout 150 kafka
cd server
go test -v -count=1 -p 1 -parallel 1 ./foundation/kafka ./foundation/resources ./apps/app-api/internal/bootstrap
go test -race -v -count=1 -p 1 -parallel 1 ./foundation/kafka ./foundation/resources ./apps/app-api/internal/bootstrap
export PC_EXTERNAL_TESTS=1 PC_KAFKA_BROKER=127.0.0.1:19092 PC_KAFKA_SECURE_BROKER=127.0.0.1:19094
export PC_KAFKA_CA_FILE=/tmp/k01/deploy/integration-external/kafka-tls/ca.pem
go test -count=1 -p 1 -parallel 1 -v -timeout 10m -run '^TestExternal.*Real$' ./foundation/kafka
go test -count=1 -p 1 -parallel 1 -timeout 10m -v -run '^TestExternalKafkaConsumer(Offset|Crash|Drain)Real$' ./foundation/kafka
go test -count=1 -p 1 -parallel 1 -timeout 2m -v -run '^TestExternalKafkaConsumerDrainReal$/^graceful$' ./foundation/kafka
```

原有三包普通测试分别 0.071、0.065、0.308s，Race 分别 1.170、1.225、2.014s，均 PASS。未开启外部环境时跳过的测试及跳过子项不计入集成通过。外部套件整体 **FAIL** 41.515s，Group、Auth、Producer 通过；Offset、Crash/after-commit、Drain/graceful 首写失败，Drain/forced 位置错误。第二组 **FAIL** 24.428s，Offset、Crash/after-commit 通过，Crash/before-commit（首轮通过）和 graceful 首写失败，forced 仍失败。最后单跑 graceful **PASS** 0.381s。没有把不同执行的通过子项拼成全绿结果。

以下将相同的执行参数合并成函数。除 owner 外均在 `./foundation/kafka`。日志名对应本机 `/tmp/kstage/`，不依赖临时日志长期可用。

```bash
stage_test() {
  local overlay="$1" limit="$2" pattern="$3"
  shift 3
  go test -overlay="/tmp/kstage/$overlay.json" -timeout="$limit" -v -count=1 -p 1 -parallel 1 "$@" -run "$pattern" ./foundation/kafka
}
stage_test overlay 9m '^TestStage(Retention|Gap|Growth|DLQFail|Oversize|Rebalance|TraceMetrics|Hostname)$'
stage_test overlay 9m '^TestStage(Forced|RetryStop|Lost|Outage|EarlyCrash)$'
stage_test overlay 9m '^TestStage(Idle|Perf)$'
stage_test overlay 9m '^TestStage(Generation|LagSlow|Blackhole|FixtureProbe)$'
go test -count=1 -p 1 -parallel 1 -timeout 2m -v -overlay=/tmp/kstage/res.json -run '^TestStage' ./foundation/resources ./apps/app-api/internal/bootstrap
stage_test overlay 9m '^TestStagePerf$/16_8'
stage_test overlay 9m '^TestStage(Idle|Forced|Lost|RetryStop|TraceMetrics|Generation)$' -race
stage_test last 2m '^TestStage(DLQReplay|Fence)$'
stage_test extended 10m '^TestStagePerf$/(16_8|4_4_1024_10000)'
stage_test sdk 2m '^TestStageSDK$'
stage_test cap 2m '^TestStage(Cap|Clean)$' -race
stage_test middle 2m '^TestStageMiddle$'
stage_test repro 2m '^TestStage(Forced|Idle)$'
```

| 日志 | 进程结果与必要证据 |
|---|---|
| first | FAIL。7 项通过，Rebalance 首个瞬时组合断言失败，分项诊断见 K06。 |
| second | FAIL。Forced 4 次不符。RetryStop、Lost、Outage、EarlyCrash 通过。 |
| perf、large | FAIL。K02、首次长测超出临时观测窗口、16 分区预装失败。其余实际结果见第 5 节。 |
| extra | PASS 36.259s。含故障与 fixture 观测用例；观测成功不表示 K04 或 K06 已消除。 |
| owner、owner2 | 初次独立代码误用 Producer 接口不存在的 Ping，resources 编译失败。仅修正临时测试为调用已注册的生产者探针，保留关闭前后检查。重跑两个包 PASS，5.499s、0.216s。 |
| checkrace | FAIL 44.989s。复现 K01 两次，K02 仍 66/100 未就绪，8 次拨号、4 次 fetch_error。其余选择项通过。无 DATA RACE 输出。 |
| last、sdk、cap、middle | PASS，各为 9.733、9.419、14.870、3.150s。真实 DLQ 重投、代次迟到、同位置重试、过期提交拒绝、并发上限、清理及中间空洞见矩阵。 |
| extended | PASS 313.718s。含预装和停止的两项重跑，参数及采样见第 5 节。 |
| repro、repro2 | 首次合并临时代码有未使用 import，移除该 import 后附录独立运行 FAIL，K01 4/4、K02 64/100 未就绪。 |

## 7. 证据边界及交接

未验证 mTLS，临时 Broker 关闭客户端证书要求，不能从客户端证书配置推断双向握手通过。未做多节点副本故障、跨集群、生产负载、任意时长泄漏证明或真实部署。单 Broker 测试覆盖所述消费组、位置和连接行为，不能证明副本切换高可用。失联用暂停独立容器验证；响应丢失在本地客户端连接边界注入，未修改线上网络。具名依赖关闭以真实 Kafka 生产者及可计数 MySQL/Redis 测试句柄验证，真实数据库回归依赖当前 CI。未修改的 SQL、Redis、Nacos、HTTP、Admin、HPKE、日志及 runtime 复用本次 CI 和 [Round 6](pc-0001-round6-acceptance-3e91a00.md) 已验范围，未重复历史矩阵。开发机临时性能测量存在共享 CPU、Go 编译和其他独立组测试的干扰。

总体结论由实测缺陷决定。未发现可据实定为 P0 的数据丢失。未验证项不计为 PASS；设计将实际 mTLS 验证列为有对应使用需求时的条件项，本轮无该要求。按候选合同，未因环境原因留下必须用 Mock 代替真实 Broker 的强制门禁。建议 ChatGPT 修复后在新 SHA 重跑 CI 与独立验收。仅提交本报告，保留历次证据及 Goal 状态。

## 附录　K01 和 K02 最小独立复验代码

以下取自本轮临时测试，合并所需 import 和辅助函数。通过 Go overlay 在候选 `server/foundation/kafka` 下加入虚拟文件 `repro_test.go`，复用候选的 externalFixture、startRealConsumer 等，不改生产代码。仅在隔离的临时 Kafka 环境运行。

```go
package kafka

import (
	"context"
	"errors"
	"fmt"
	"github.com/prometheus/client_golang/prometheus"
	"math"
	"net"
	"runtime"
	"sync/atomic"
	"testing"
	"time"
)

var bg = context.Background()

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
func ck(t *testing.T, v bool) {
	t.Helper()
	if !v {
		t.Fatal("contract mismatch")
	}
}
func wait(t *testing.T, n string, fn func() bool) { t.Helper(); eventually(t, n, 30*time.Second, fn) }
func okH(context.Context, Message) error          { return nil }
func TestStageForced(t *testing.T) {
	prev := runtime.GOMAXPROCS(1)
	defer runtime.GOMAXPROCS(prev)
	for i := 0; i < 4; i++ {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			f := externalFixture(t, 1)
			time.Sleep(350 * time.Millisecond)
			f.produce(t, 0, "first", "second")
			entered, release := make(chan struct{}), make(chan struct{})
			var calls atomic.Int32
			c := startRealConsumer(t, f.config(), func(ctx context.Context, m Message) error {
				if calls.Add(1) == 1 {
					close(entered)
					<-release
				}
				return nil
			})
			select {
			case <-entered:
			case <-time.After(10 * time.Second):
				t.Fatal("entry")
			}
			c.BeginStop()
			ctx, cancel := context.WithTimeout(bg, 100*time.Millisecond)
			defer cancel()
			err := c.Stop(ctx)
			ck(t, errors.Is(err, context.DeadlineExceeded) && c.force.Err() != nil)
			select {
			case <-c.Done():
				t.Fatal("false done")
			default:
			}
			close(release)
			stopRealConsumer(t, c)
			offset := f.offset(0)
			t.Log("deadline -> release -> broker", offset, "calls", calls.Load(), "local confirmed", !c.Status().LastSuccess.IsZero())
			ck(t, offset == -1 && calls.Load() == 1)
		})
	}
}
func metrics(t *testing.T, reg *prometheus.Registry) map[string]int {
	fs, e := reg.Gather()
	must(t, e)
	counts := map[string]int{}
	for _, fam := range fs {
		for _, m := range fam.Metric {
			for _, l := range m.Label {
				if l.GetName() == "outcome" {
					counts[l.GetValue()] = int(m.Counter.GetValue())
				}
				if l.GetName() == "stage" {
					h := m.Histogram
					for _, q := range []int{95, 99} {
						for _, b := range h.Bucket {
							if float64(b.GetCumulativeCount()) >= float64(h.GetSampleCount())*float64(q)/100 {
								counts[fmt.Sprintf("%s-%d-us", l.GetValue(), q)] = int(math.Round(b.GetUpperBound() * 1e6))
								break
							}
						}
					}
					counts[l.GetValue()+"-mean-us"] = int(h.GetSampleSum() * 1e6 / float64(h.GetSampleCount()))
				}
			}
		}
	}
	return counts
}
func TestStageIdle(t *testing.T) {
	f := externalFixture(t, 1)
	time.Sleep(350 * time.Millisecond)
	cfg := ConsumerConfig{Brokers: []string{f.broker}, Topic: f.topic, Group: f.group}
	c, e := OpenConsumer(bg, cfg)
	must(t, e)
	reg := prometheus.NewRegistry()
	must(t, c.AttachMetrics(reg, "pc", "idle"))
	defer c.DetachMetrics()
	defer stopRealConsumer(t, c)
	var dials atomic.Int32
	orig := c.dialer.DialFunc
	c.dialer.DialFunc = func(ctx context.Context, network, addr string) (net.Conn, error) {
		dials.Add(1)
		return orig(ctx, network, addr)
	}
	go c.Run(bg, okH)
	wait(t, "ready", func() bool { return c.Status().Ready })
	n := dials.Load()
	down, up := 0, 0
	for i := 0; i < 100; i++ {
		time.Sleep(60 * time.Millisecond)
		if c.Status().Ready {
			up++
		} else {
			down++
		}
	}
	t.Log("idle dials", dials.Load()-n, "ready samples", up, "unready", down, metrics(t, reg))
	f.produce(t, 0, "one")
	wait(t, "first", func() bool { return f.offset(0) == 1 })
	ck(t, down == 0)
}
```
