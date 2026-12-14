# PC-0001 Round 5 独立工程质量验收报告

日期：2026-12-14；执行者：Codex；总体结论：**FAIL**。

**R4-01 原始回归 PASS**，上一轮完整断言原样在真实 MySQL/Redis + Race 下重复三次通过。新创建/新保存的规范账号与策略在本轮等价输入矩阵中通过。发现 **R5-01（P2，条件性历史策略兼容性回归）**：仅规范化调用参数，未同步处理已加载的旧 UUID principal；此前公开入口接受的大写 UUID 策略，在新 Coordinator 下授权/查询/撤销行为改变。真实数据库观察和确定性 Race 三次失败共同支持该结论。

**不建议将候选无条件确立为兼容现有策略库的稳定开发基线。** 干净库与规范存量数据的通过证据不扩大为任意旧策略库升级通过。本报告不要求实现历史数据迁移，不开发修复；将实际兼容性问题交给 ChatGPT 决定兼容合同及后续处理。PC-0001 保持 `in_progress`，没有改 Goal、历史报告、生产源码、现有测试或 CI。

## 1. 候选、环境与范围

- 仓库 `oublie6/awesome-zero-platform`，分支 `platform-core`。
- 唯一受验候选：`9768fa9d262809c3bce34f8e57fb4a12a6412d63`；tree：`c39a7bbe4407ae14a4fda70d3d3c6c64dbf9765b`。
- 对比 parent / Round 4 报告提交 `420853991ee933c509a330ab5723506368573d04`：1 个实现提交，完整检查 **8 文件，131 additions、11 deletions**：Goal checkpoint、Admin Service、角色集成测试、Admin invariant 测试、Coordinator、Coordinator 新单测、authz.go、authz_test.go。没有依赖、schema、seed、CI、基础资源变更。
- 阅读候选 AGENTS、current Goal、强制简单性原则、Round 4 报告及其复用证据；检查 Goal 引用的 overview、secure-envelope、#19/#20 和本轮相关调用链。只读参考本地 main 的 Identity UUID 规范化实现，没有切换、修改或发布 main。
- 原工作区在旧 `platform-core` / `51db3a2`，有既有未跟踪目录及上一轮报告副本，均保留。通过 `git fetch origin <精确候选 SHA>` 获取对象，未更新工作区；`git archive <SHA>` 到 `/tmp/pc0001-r5-review` 做隔离本地编译/测试。该副本全部 **294 个 tracked 文件逐字节核对 PASS**；新增临时验收测试不属于候选 tracked 文件。
- 工具链复用 `/opt/goal0042-toolchain/go/bin/go`，`go1.25.8 linux/amd64`；复用 Go 依赖/build cache。重型测试按包顺序运行，`GOMAXPROCS=2 -p 1 -parallel 1`。
- Round 4 容器已在上一轮清理；复用缓存镜像建立本轮独立 `pc0001-r5-mysql`（MySQL 5.7.44、256 MiB、utf8mb4_unicode_ci、临时数据卷）和 `pc0001-r5-redis`（Redis 8.8.0-alpine3.23、128 MiB）。Redis 共享 MySQL 网络 namespace；本地测试使用 `nsenter -t 1633163 -n`。
- 仅应用候选完整 schema/seed，使用项目开发测试凭证、合成 UUID/账号/角色/session。没有访问游戏、第三方或生产数据。测试后 `docker rm -fv pc0001-r5-redis pc0001-r5-mysql`；标签 `codex.acceptance=pc0001-round5` 查询无残留，临时 MySQL volume 已清理。

## 2. 精确 SHA 的 CI 证据

[CI #1697 / Run 49202823524](https://github.com/oublie6/awesome-zero-platform/actions/runs/49202823524)：API 核实候选完整 head SHA、`completed/success`、8/8 Job 成功（7 个验证 Job、1 个汇总）。另读取 unit/integration 日志，核实 checkout、Go 1.25.8、goctl v1.10.1 及实际测试调用。

| Job | ID | 结果和证据用途 |
|---|---:|---|
| unit | 151364118418 | SUCCESS；boundary、tidy、生成代码、routes、format、unit/race/build、配置渲染；casbinmysql race 1.028s、Admin race 1.016s |
| integration | 151364118380 | SUCCESS；实际 `APP_API_INTEGRATION=1 go test -count=1 -p 1 -parallel 1 -tags=integration ./...`；mysqlstore 0.206s、casbinmysql 0.255s |
| external_integration | 151365882017 | SUCCESS；复用现有真实 PostgreSQL/Kafka/Nacos Job 与步骤结果 |
| secure_envelope | 151364118050 | SUCCESS；复用 HPKE/互通 Job 与步骤结果 |
| admin_web | 151364118401 | SUCCESS；复用前端 typecheck/build Job 与步骤结果 |
| log_integration | 151364118391 | SUCCESS；复用真实日志流水线 Job 与步骤结果 |
| runtime | 151366625534 | SUCCESS；复用容器 runtime Job 与步骤结果 |
| report | 151367661896 | SUCCESS；汇总 |

未读取的 Job 完整日志不描述为已逐行检查。候选 workflow 的 Node 仍为 major 22，未精确固定 patch；本轮没有改 workflow。CI 全绿没有覆盖下述历史非规范主体场景，独立结论不由 CI 推导。

## 3. R4-01 独立复验 — PASS

候选 `coordinator.go:205` 恢复角色查询 TrimSpace；`:219` 对账号/角色 principal 使用 `authz.NormalizePrincipal`。`admin.go:215`、`:247`、`:256`、`:296`、`:317`、`:322`、`:462`、`:467` 在账号查询/更新/状态/密码/会话/角色操作入口统一规范化。

从上一轮隔离副本原样复制 `TestRound4LastAdminCanonicalReadContract`，SHA-256 均为 `dac58af9bd186eb256673c745b066c7e6150f4e34800c108f0e71d0840b8e9a5`；没有修改原始期望、fixture 或断言。真实 MySQL/Redis、MaxOpenConns=1、Race 三次全部 PASS：

```text
Engine roles=[platform_super_admin] err=<nil>; Coordinator roles=[platform_super_admin] err=<nil>
--- PASS: TestRound4LastAdminCanonicalReadContract (1.76s)
--- PASS: TestRound4LastAdminCanonicalReadContract (0.86s)
--- PASS: TestRound4LastAdminCanonicalReadContract (1.12s)
```

规范与首尾空白账号现在都返回 ErrProtectedRole，数据库保留 active。候选自身新增 `TestAccountStatusUsesCanonicalPrincipal` 同时检查状态与移除最后管理员角色。补充 `TestRound5AllIdentityFormsPreserveLastAdmin` 在 canonical、首尾空白、大写、32 位无横线、URN、花括号六种表示下验证两项保护，Race 三次通过。真实 Admin Raw Policy 保存后，同样对六种表示复验最后管理员状态/角色保护通过。

## 4. 关联接口一致性

| 要求 | 结论、源码与独立证据 |
|---|---|
| NormalizePrincipal 适用范围 | `authz.go:125` 先 TrimSpace，UUID 使用现有 google/uuid.Parse→String；非 UUID 保留大小写。与 `identity/account.go:245` 的解析/规范字符串相同。不是账号存在性验证或输入授权 |
| 账号/角色边界 | UUID subject 由 Identity 命名空间解释；CreateRole 继续拒绝可解析 UUID，角色参数只去空白。RoleCatalog 精确 code 检查和 Casbin 字符串区分大小写保持。没有把普通角色名全部转小写 |
| 查询/创建/更新/删除 | 真实创建普通账号、角色；六种账号表示均可 Get/Update、替换/读取角色、disable/enable、ResetPassword、删除/新增成员；role 首尾空白 Create/Update/Get/Delete 均回到同一 code |
| 角色大小写 | 真实 mixed-case role，错误小写 AddPermission 返回 ErrNotFound；错误小写 Enforce=false、Permissions=[]，原样/首尾空白 Enforce=true。底层 metadata DB 仍保留原有大小写不敏感查询，不将它误说成改变了 MySQL collation |
| 会话标识一致 | 每种账号表示都创建一个使用 canonical ID 的真实 Redis session；Admin List 读取同一 session，Revoke 返回 1，后续 Get 为 ErrSessionNotFound。密码/状态调用成功，原有 pre/post revoke 与 Redis 失败保护单测继续通过 |
| Raw 校验与保存 | `coordinator.go:52`、`:111` 使用同一 canonicalPolicyRules，先副本规范化再现有 Engine 校验。真实直接 Coordinator 与 Admin Raw 路径都验证并保存非规范 UUID subject，保存后的 canonical principal 可查询/授权，受保护 wildcard/成员保持 |
| 不修改调用者数据 | `canonicalPolicyRules:226` 复用 `copyRules` 深复制外层规则及每个 Values slice。纯单测与真实 Validate/Replace 后 reflect.DeepEqual 验证 caller 原值保持；对返回副本的修改也不回写原数据 |
| 重复与非法数据 | 等价 UUID 的 p/g 重复在规范化后拒绝；缺字段、空字段、未知 ptype、非法正则拒绝。真实失败 ReplaceRawRules 后 durable rules 与之前完全相等。非 UUID 未知 principal 写入由 RoleCatalog 拒绝；非法账号 Get 由 Identity 拒绝；空 role 创建失败 |
| 正常业务/管理员约束 | 现有 Admin/Authz 单测、最后管理员状态/角色、并发 bootstrap、session failure/retry、真实角色生命周期均 PASS。没有修改那些既有测试以消除失败 |
| 存量数据兼容 | **规范 UUID 存量/新数据通过；非规范历史 UUID 主体不兼容，见 R5-01**。没有把新数据矩阵扩大为历史数据全面兼容 |

临时真实用例 `TestRound5EquivalentAccountAndPolicyContracts` 含六个子用例，6.37s PASS；`TestRound5AdminRawAndRoleLifecycle` 1.48s PASS。它们验证实际业务调用，不用只测 NormalizePrincipal 返回值代替完整调用链。

现有接口仍有不同责任：NormalizePrincipal 对未知非 UUID 字符串返回去空白值；Identity 拒绝非法账号 UUID，RoleCatalog 拒绝不存在的角色，session port 保留原有空值/字符串合同。本轮未引入统一严格账号校验器，因此不声称所有接口的错误类型完全相同。Admin Raw 还保留自身 wildcard/成员保护；结构校验成功不等于可以绕过这些业务约束保存。

## 5. 新发现 R5-01 — P2：旧 UUID 策略主体与新规范化查询/撤销不匹配

### 位置和根因

- 新调用规范化：`server/platform/authz/adapter/casbinmysql/coordinator.go:41`（Enforce）、`:61`（Explain）、`:78`（DeleteRoleForUser）、`:99`（DeleteUser）、`:154`（ReplaceRolesForUser）、`:219`（RolesForUser）。
- 原有加载：`cluster.go:277`—`:297` 保留 DB v0；`engine.go:257`—`:275` 构造 snapshot 时仅 TrimSpace；`coordinator.go:184`—`:193` 的 authoritative raw read 也只用原有 normalizeRawRules，没有 canonicalPolicyRules。
- 因此请求的 `UPPERCASE-UUID` 变成 canonical lowercase，而已经存储/加载的 grouping subject 仍为 uppercase；Casbin 精确字符串不匹配。写/撤销 transform 同样按 canonical 输入匹配旧原值，无法删除该旧成员。

### 为什么属于真实兼容性问题

父提交 `4208539` 的公开 Coordinator.AddRoleForUser 已校验 UUID/角色后，直接把 accountID 交给 Engine。Engine 只 TrimSpace，**会合法保存大写 UUID subject**；原 Raw Policy 入口也接受该值。因此这个 fixture 没有依赖新版本禁止的写入绕行来伪造一个新漏洞。临时使用未改 Engine 重建的是旧公开写合同，不把它称为当前公开入口仍允许绕开 Coordinator。

真实 MySQL 隔离 fixture：创建普通角色，用旧写语义保存大写合成 UUID 的 g 规则及角色 p 规则；不创建/登录真实用户，不调用外部目标。对同一个 uppercase 输入比较未改 Engine 与部署 Coordinator：

```text
legacy observation: oldAllowed=true deployedAllowed=false roles=[] removed=false
```

预期：对升级前已被公开入口接受的合法 policy，应有一致的查询/删除合同或明确可验证的兼容处置；不能把新请求查不到、撤不掉旧记录描述成已通过存量兼容。

实际：旧语义授权 true；新 Enforce false、RolesForUser 空、DeleteRoleForUser false/nil，旧记录仍在。真实诊断用例 `TestRound5LegacyPrincipalCompatibilityObservation` 0.11s，进程 PASS 表示**成功观测上述差异**，不是兼容性验收 PASS。

随后单独增加纯 snapshot 合同断言 `TestRound5LegacyLoadedSnapshotKeepsPrincipalIdentity`，加载同类历史规则，期望旧授权行为保持；Race 三次均 FAIL，无 DATA RACE：

```text
stored principal lookup changed: Engine=true Coordinator=false error=<nil>
--- FAIL: TestRound5LegacyLoadedSnapshotKeepsPrincipalIdentity (0.00s)
--- FAIL: TestRound5LegacyLoadedSnapshotKeepsPrincipalIdentity (0.00s)
--- FAIL: TestRound5LegacyLoadedSnapshotKeepsPrincipalIdentity (0.00s)
FAIL .../platform/authz/adapter/casbinmysql 0.080s
```

### 影响、范围与处置边界

P2：条件为策略库含旧公开入口接受的非规范 UUID subject，表现为读取/授权退化及成员撤销遗漏。没有证明项目现有真实环境含这种记录，没有证明新建 canonical 数据受影响；标准 Identity 登录本来返回 canonical ID，也不把 direct Engine 对 uppercase 的放行夸大成真实 HTTP 登录通过或远程越权。

这与本轮“检查现有持久化数据兼容性”直接相关。**缺少迁移程序本身不列为缺陷**；缺陷是调用侧与加载/匹配侧对同一旧合法 principal 使用不同表示。报告不要求或实现数据迁移，也不假定必须选某种修复方案。由 ChatGPT 明确存量合同、可验证兼容处理或部署前约束；仅给 NormalizePrincipal 增加更多新值单测不能证明旧 policy 读取/撤销已兼容。

R4-01 原始空白输入问题已 PASS，不与本问题合并成“旧问题未修”；也不将 p/g、查询/撤销分别拆成多个缺陷。

## 6. 简单性与可读性

- NormalizePrincipal 只使用项目已有 google/uuid 与标准 strings，职责窄、实现可直接阅读；没有新增依赖、反射、框架或通用 ORM。
- Admin 在八个公开账号入口调用同一函数，将 session/role/identity 接收到的 ID 对齐；每个入口负责自己的输入边界，未引入公共中间件式隐式变换。
- Coordinator 保留 role 与 account 命名空间边界；Raw 使用已有深复制和 Engine validator，避免平行校验器和 caller 数据修改。账号存在性、metadata ownership、session authority 没有挪到 NormalizePrincipal。
- 固定 Identity 源码仍保留其模块内私有 normalizeAccountID（包含 error 合同）；Authz 不导入 Identity 私有函数，避免为了消除数行重复引入反向模块依赖，属于合理边界。
- 本轮没有改变锁、事务、资源 ownership 或 snapshot publication。原有可读性较复杂部分复用历史证据，不因个人代码风格扩大重写要求。
- **R5-01 暴露单一规范表示没有贯穿存量加载/匹配路径**；这是具体行为缺口，既有测试集中新输入/新数据，没有覆盖旧入口曾可产生的存量主体。没有另确认应阻塞的过度抽象或风格问题。

## 7. 实际执行命令与结果

工作目录 `/tmp/pc0001-r5-review/server`；下列 `GO=/opt/goal0042-toolchain/go/bin/go`，每次 go test 都设置 `GOMAXPROCS=2`。真实依赖命令前缀为 `nsenter -t 1633163 -n env GOMAXPROCS=2 APP_API_INTEGRATION=1`。临时测试只新增到隔离副本，不提交。

| 命令 | 结果 |
|---|---|
| `$GO test -count=1 -p 1 -parallel 1 ./platform/authz/... ./platform/admin/...` | PASS；authz 0.028s、casbinmysql 0.025s、Admin 0.021s |
| `$GO test -race -v -count=3 -p 1 -parallel 1 -tags=integration -timeout=2m -run 'TestRound4LastAdminCanonicalReadContract\|TestRoleDeleteAndRecreateWithUnavailableCache' ./platform/admin/mysqlstore` | PASS 10.018s；两项各三次；真实 MySQL/Redis |
| `$GO test -race -v -count=1 -p 1 -parallel 1 -tags=integration -timeout=3m -run '^TestRound5' ./platform/admin/mysqlstore` | 进程 PASS 7.597s；新数据等价矩阵 PASS；旧数据观察结果按 R5-01 判断兼容性 FAIL |
| `$GO test -race -v -count=3 -p 1 -parallel 1 -timeout=2m ./platform/authz/... ./platform/admin/...` | 当时存在的原有+补充测试 PASS；authz 1.036s、casbinmysql 1.282s、Admin 1.169s。此命令在新增下面的独立失败断言前运行，不冒称最终所有临时测试全绿 |
| `$GO test -race -v -count=1 -p 1 -parallel 1 -tags=integration -timeout=2m -run '^TestRound5AdminRawAndRoleLifecycle$' ./platform/admin/mysqlstore` | PASS 2.576s；真实 Admin Raw 与角色 CRUD |
| `$GO test -race -v -count=3 -p 1 -parallel 1 -timeout=2m -run '^TestRound5LegacyLoadedSnapshotKeepsPrincipalIdentity$' ./platform/authz/adapter/casbinmysql` | **FAIL 三次** 0.080s；R5-01 |
| `git diff --check 4208539 9768fa9`（原仓库） | PASS |
| 候选全部 294 个 tracked 文件逐字节比较 | PASS；未改候选源码/原有测试 |

表中 `\|` 仅为 Markdown 表格转义；实际命令的单引号正则为普通 `|`。所有 Race 输出无 DATA RACE；没有在失败后改生产代码或原有测试。

本机日志：`/tmp/pc0001-r5-review/{r4-regression,equivalence-real,unit-race,admin-raw-real,legacy-regression}.log`。临时文件：Admin `round5_acceptance_test.go`、casbinmysql `round5_acceptance_test.go`/`round5_legacy_compatibility_test.go`、mysqlstore `round4_normalization_test.go`/`round5_acceptance_test.go`/`round5_admin_raw_test.go`。不将这些本机文件冒称永久 CI artifact。附录保留独立失败断言。

## 8. 历史复用、未执行事项与基线建议

复用 [Round 4 报告](pc-0001-round4-acceptance-70029d4.md) 的 R3-01 Nacos、R3-02 原始角色合同、R3-03 连接/锁/取消/资源清理结果，以及此前报告的 Casbin snapshot、Singleflight/cache、客户端/日志证据；与精确候选 CI 共同支持未变更路径。单连接角色用例本轮复跑是因为该文件也在当前 diff，未机械重跑所有历史压力矩阵。

未本地重启 Nacos/Kafka/PostgreSQL、重建 Admin Web/HPKE/日志/runtime、执行 Kubernetes 实际集群或生产部署；这些不在本轮变更范围。DM 正式驱动、Kafka Consumer、Spring Cloud 互通等后续工作不作为本轮阻塞项。未执行任意生产数据盘点/迁移，因此不声称已有真实部署受 R5-01 影响或不受影响。

**总体 FAIL 来自本轮直接相关的实际策略兼容性证据，不来自 CI、环境阻塞或要求新增迁移能力。** R4-01 和规范数据路径可作为已验证开发 checkpoint；兼容性处理/约束明确并获验证前，不建议无条件稳定基线。ChatGPT 负责后续设计、修复和 CI；Codex 仅交付报告并停止。仅新增本报告，发布前重查 platform-core 候选 HEAD，使用 expected SHA 的正常 fast-forward 更新并核对发布 diff。PC-0001 状态不变，不归档、不部署。

## 附录：确定性兼容性失败断言

以下是临时 `platform/authz/adapter/casbinmysql/round5_legacy_compatibility_test.go` 的完整内容，独立于 MySQL fixture，证明已加载历史规则与新请求规范化的冲突。真实持久化存在性证据见第 5 节。

```go
package casbinmysql

import (
	"context"
	"github.com/oublie6/awesome-zero-platform/server/platform/authz"
	"testing"
)

// Model a loaded snapshot whose principal was accepted by the previous
// deployed writer. Loading a stored policy must not change its lookup contract.
func TestRound5LegacyLoadedSnapshotKeepsPrincipalIdentity(t *testing.T) {
	const legacy = "1B2C3D4E-1234-4567-89AB-0123456789AB"
	e := &Engine{}
	snapshot, err := e.buildSnapshot([]authz.RawRule{
		{PType: "g", Values: []string{legacy, "legacy_role"}},
		{PType: "p", Values: []string{"legacy_role", "/r5/legacy", "GET"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	e.publishSnapshot(snapshot, 1)
	before, err := e.Enforce(context.Background(), legacy, "/r5/legacy", "GET")
	if err != nil || !before {
		t.Fatal("invalid legacy fixture", before, err)
	}
	c := &Coordinator{engine: e}
	after, err := c.Enforce(context.Background(), legacy, "/r5/legacy", "GET")
	if err != nil || after != before {
		t.Fatalf("stored principal lookup changed: Engine=%v Coordinator=%v error=%v", before, after, err)
	}
}
```
