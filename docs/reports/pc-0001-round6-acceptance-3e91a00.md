# PC-0001 Round 6 独立工程质量验收

2026-12-14 · Codex · **总体 PASS，R5-01 复验 PASS**

建议 ChatGPT 将 `3e91a00470504dc8b7ec7ae9334e6a4bce9844cd` 确立为约定范围内的稳定开发基线。Round 5 原始失败断言连续三次通过。真实 MySQL 中，10 条历史记录对应 8 条逻辑规则，读取和等价写入均保持物理记录与版本不变。删除一项成员关系后，剩余 7 条按标准表示落库，版本只加一，重启加载结果一致。本轮未发现阻塞缺陷。

PC-0001 仍为 `in_progress`。本次只交付报告，不归档、不部署。实际上线前应核查非规范历史主体及合并后的有效权限，并统一升级授权实例。未验证混合版本运行。

## 1. 候选和证据来源

- 仓库 `oublie6/awesome-zero-platform`，分支 `platform-core`，受验 tree `8e4423ebdbad804d2eb1c60f0172f8475d9d0168`，直接父提交为 Round 5 报告 `0b4a599247f1aaf6023e4f7ce898e6b3f64982c2`。
- 原工作区在 `51db3a2`，已有未跟踪文件，全部保留。单独克隆 platform-core 至 `/tmp/pc6-clean`，执行 `git pull --ff-only origin platform-core`，核对 HEAD、父提交、tree 和干净状态。测试后 296 个跟踪文件无差异。
- 已读候选 AGENTS、current Goal、原则 05、Round 5 报告、Admin 架构及关联 overview、secure-envelope-v1，查阅 #19/#20 范围。逐项审阅 `git diff 0b4a599 3e91a00` 的全部 8 文件，新增 271 行、删除 35 行，`git diff --check HEAD^ HEAD` PASS。
- 两份文档为 `docs/architecture/admin-platform.md` 和 `docs/goals/current.md`，分别说明存量合同和修复检查点。另六个文件都位于 `server/platform/authz/adapter/casbinmysql/`，下文使用相对文件名。未变更 schema、seed、依赖或 CI。
- 本地 Linux amd64，复用 `/opt/goal0042-toolchain/go/bin/go` 1.25.8、Go 模块与构建缓存、MySQL 5.7.44 和 Redis 8.8.0-alpine3.23 缓存镜像。临时 MySQL 使用 utf8mb4_unicode_ci、384 MiB 和无外网的独立网络命名空间，Redis 128 MiB 共享该命名空间。仅导入候选 `server/database/schema/current.sql` 和 `seed/development.sql`，使用合成数据。两批临时容器均执行 `docker rm -fv pc6-cache pc6-db`，最终按标签 acceptance=pc6 查询无残留。

### CI 核对

按完整候选 SHA 和 push 事件查询 GitHub Actions，返回 [CI #1699 / 49227760166](https://github.com/oublie6/awesome-zero-platform/actions/runs/49227760166)，completed / success。逐项核对 **8/8 SUCCESS**。另检查 unit 与 integration 日志，均含完整候选 SHA 和 Go 1.25.8。unit 包含 goctl v1.10.1 和 casbinmysql Race 1.037s，integration 包含 APP_API_INTEGRATION=1 和 casbinmysql 0.219s。其余 Job 使用结果记录。workflow 指定 Node 22，未核实具体补丁版。

| Job | Job ID | Job | Job ID |
|---|---:|---|---:|
| unit | 151444123585 | integration | 151444123545 |
| secure_envelope | 151444123248 | admin_web | 151444123503 |
| log_integration | 151444123486 | external_integration | 151446454399 |
| runtime | 151447478836 | report | 151448515930 |

## 2. R5-01 与存量合同

**原始回归 PASS。** 从 [Round 5 附录](pc-0001-round5-acceptance-9768fa9.md) 提取 Go 代码，与原临时文件 SHA-256 同为 `6d7fef74c233118f23e703b05bb21092beef0afa2b678c881f56a5fd1f292a6d`。通过 Go overlay 原样运行 `TestRound5LegacyLoadedSnapshotKeepsPrincipalIdentity`，Race 3/3 PASS。仅有大写 UUID 成员记录时，Engine 和 Coordinator 均返回 true。旧观察用例 `TestRound5LegacyPrincipalCompatibilityObservation` 明确要求重现旧错误，且其 Engine 写入已会规范化，未作为通过断言执行。真实旧值通过数据库直接构造。

| 检查 | 结论与证据 |
|---|---|
| 校验和主体边界 | PASS。`admin.go:59–97` 校验类型、字段数、非空、动作正则和重复。`cluster.go:519–560` 先校验原行，再深复制并仅转换 Values[0]，复用 `authz.go:125` 的 TrimSpace、google/uuid.Parse 和 String。g 的目标角色保留大小写。完全相同的原始重复行仍按既有非法数据拒绝，合法 UUID 别名形成的逻辑重复才合并。 |
| 确定性与严格导入 | PASS。按类型和值排序，相邻完整规则相等才合并。逆序输入得到相同集合。`coordinator_test.go:11–108` 覆盖调用方副本、不同动作、管理员去重及非法行。`coordinator.go:109–135` 在角色检查前严格校验新输入。独立 p/g 重复替换均失败，调用方切片、数据库和版本均不变。 |
| 快照和权威读取 | PASS。`engine.go:76–81,257–283`、`admin.go:105–110,207 起`、`coordinator.go:184–222` 对齐主体。独立用例用大写、标准、紧凑、URN、花括号、带空白六种输入检查 Explain 与隐式角色。UsersForRole 只返回两个不同账号，错误大小写查询为空。 |
| 无副作用和版本 | PASS。附录用例对启动前后、查询后、重复 AddRoleForUser、等价整集替换及失败导入逐次比较规则 ID、哈希、全部字段、创建时间、版本和更新时间。三次实际删除分别观察到 2→3、5→6、8→9。相邻轮次还含独立 fixture 写入和恢复。 |
| 修改、删除与重载 | PASS。`stored_principal_integration_test.go:28–127` 真实写入旧行，覆盖重复添加、替换成员、撤销成员、删除直接权限、重载与查询残留。附录另测仅撤销一个成员，直接 GET/POST、另一角色 PUT 和另一个账号经父角色获得的 PATCH 均保留，已撤销账号失去该继承权限。逐行比对整个数据库集合和新 Engine 快照。 |
| 事务与发布 | PASS。`cluster.go:182–252,324–392` 锁定版本，规范化当前集合后执行变换，严格校验和原管理员保护先于比较。相等时不执行替换与版本更新。有变化时同一事务替换并递增，提交后通知，独立可重复读快照经最新版本确认后发布。启动版本变化、未确认拒绝、通知遗漏轮询、独立写入和失败回滚测试均通过。 |

## 3. 关联回归与简单性审查

- **R4-01 / Admin PASS**。原 `TestRound4LastAdminCanonicalReadContract` 和六种输入矩阵通过。覆盖账号读写、状态、密码、会话、角色分配、最后管理员状态与角色保护。Admin Raw 保存未改变传入数据。已有 bootstrap 并发、会话撤销失败和重试单测通过。
- **角色管理 PASS**。`TestRoleDeleteAndRecreateWithUnavailableCache` 在单连接池下三次通过，覆盖删除、重建、孤儿清理和已删除角色校验。`TestRound4RoleContractAndContention` 在池大小 1、2 通过，覆盖角色层级、大小写及并发写入。角色元数据仍归 Admin 的 RoleCatalog 管理。
- **错误路径 PASS**。`TestPolicyMutationFailureSpanIncludesRollback` 使用 sqlmock 覆盖 begin、lock、read、transform，另有 snapshot 清理测试。未把模拟结果扩大为真实网络中断或提交结果不确定的故障注入。
- **可读性通过，有一项低优先级观察**。存量合并与新导入校验边界清楚，复用既有 UUID 库、深复制、校验器、版本事务及锁。没有新增依赖、常驻状态、兼容开关或迁移流程。`coordinator.go:196–222` 两个成员查询先由 ListRawRules 调用 canonicalStoredRules，随后 buildSnapshot 又执行一次同一函数，重复校验、复制、排序和去重。附录中的两条查询及逆序比较验证结果一致。未测得性能影响，不定为功能缺陷，不要求本轮重构。未发现其他需追踪的新问题。

## 4. 实际命令与复验记录

工作目录 `/tmp/pc6-clean/server`。以下函数等价展开临时脚本 `/tmp/pc6-run`。overlay 只在编译时加入临时验收文件，候选源码与现有测试均原样保留。

```bash
export PATH=/opt/goal0042-toolchain/go/bin:$PATH GOMAXPROCS=2
run_acceptance() {
  nsenter -t "$(docker inspect -f '{{.State.Pid}}' pc6-db)" -n env APP_API_INTEGRATION=1 \
    go test -race -v -p 1 -parallel 1 -timeout=3m "$@"
}
go test -count=1 -p 1 -parallel 1 ./platform/authz/... ./platform/admin/...
run_acceptance -count=3 -overlay=/tmp/pc6.json ./platform/authz/... ./platform/admin/...
run_acceptance -count=3 -tags=integration ./platform/authz/adapter/casbinmysql ./platform/admin/mysqlstore
run_acceptance -count=1 -tags=integration -overlay=/tmp/pc6-more.json -run '^TestRound(4RoleContractAndContention|4LastAdminCanonicalReadContract|5EquivalentAccountAndPolicyContracts|5AdminRawAndRoleLifecycle)$' ./platform/admin/mysqlstore
APP_MYSQL_DATABASE=r6_clean run_acceptance -count=3 -tags=integration -overlay=/tmp/pc6-extra.json -run '^TestR6Durable$' ./platform/authz/adapter/casbinmysql
```

| 顺序 | 最终结果 | 本机日志 |
|---|---|---|
| 1 | PASS，authz 0.019s、casbinmysql 0.026s、Admin 0.015s，mysqlstore 无非集成测试 | pc6-unit.log |
| 2 | PASS，69 次顶层测试，三个包分别 1.024s、1.225s、1.078s | pc6-race.log |
| 3 | PASS，45 次顶层测试，casbinmysql 3.843s、mysqlstore 7.480s | pc6-real.log |
| 4 | PASS，干净库串行 4 项 10.451s，含六种输入和两种连接池大小 | pc6-serial.log |
| 5 | PASS，独立库 3 次 1.581s，MaxOpenConns=1 | pc6-isolated.log |

最终四组 Race 日志无 SKIP、FAIL 或 DATA RACE。日志位于本机 /tmp，非永久 CI artifact。pc6.json 映射 Round 5 隔离副本的六个 round*_test.go，pc6-more.json 另加 Round 4 的 round4_acceptance_test.go，pc6-extra.json 仅映射附录文件至 casbinmysql 包。

**首次失败记录。** 第 3 组初次配置临时 Redis 时输入多了换行，连接返回 WRONGPASS（pc6-initial.log）。重启临时 Redis 并按项目测试配置无换行设置后原命令通过。第 4 组尚未结束时我启动了第 5 组，首次未设独立库，两者共用策略表。Admin Raw 返回 admin resource not found，补充测试观测到期望 138 实为 139，随后出现无活跃管理员及集合不符（pc6-old.log、pc6-extra.log）。这些运行不具备隔离条件，未计作通过。第 5 组使用新建 r6_clean 库，第 4 组重新创建整套临时依赖后单独串行执行，原断言全部通过。未修改测试或放宽校验。

## 5. 复用与限制

复用 [Round 4](pc-0001-round4-acceptance-70029d4.md) 的 Nacos、锁、连接取消及回收证据和 [Round 5](pc-0001-round5-acceptance-9768fa9.md) 引用的快照、Singleflight、缓存、客户端及日志历史证据，结合本候选 CI。历史报告总体 FAIL 保留，本轮只沿用已通过且未改变的子项。

未在本地重跑全量矩阵、前端、HPKE、外部依赖、日志或 runtime。达梦正式驱动、Kafka Consumer、Spring Cloud 互操作、真实 Kubernetes 集群不在本轮门槛。未盘点生产数据、执行迁移、验证滚动混部或部署。结论限于上述开发基线及已验证合同。

## 附录　独立持久化断言

仅在全新临时测试库运行。下列代码通过 overlay 加入候选 casbinmysql 包，复用项目集成连接与写入函数。fixture 在直接写入前不经过新版 Engine 的主体转换。

```go
//go:build integration

package casbinmysql

import (
	"context"
	"github.com/google/uuid"
	"github.com/oublie6/awesome-zero-platform/server/platform/authz"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestR6Durable(t *testing.T) {
	db, _ := openClusterIntegrationDependencies(t)
	db.SetMaxOpenConns(1)
	ctx := context.Background()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	eq := func(x, y any) {
		t.Helper()
		if !reflect.DeepEqual(x, y) {
			t.Fatal("unexpected state", x, y)
		}
	}
	a, b := uuid.NewString(), uuid.NewString()
	u := strings.ToUpper(a)
	compact := strings.ReplaceAll(a, "-", "")
	urn := "urn:uuid:" + a
	role, parent, side := "Mixed"+a, "Parent"+a, "Side"+a
	g := func(x, y string) authz.RawRule { return authz.RawRule{PType: "g", Values: []string{x, y}} }
	p := func(x, y string) authz.RawRule { return authz.RawRule{PType: "p", Values: []string{x, "/r6", y}} }
	old, err := loadRawRules(ctx, db)
	check(err)
	tx, err := db.BeginTx(ctx, nil)
	check(err)
	defer tx.Rollback()
	v, err := lockPolicyVersion(ctx, tx)
	check(err)
	v++
	rows := []authz.RawRule{g(u, role), g(compact, role), g(urn, side), g(role, parent), p(parent, "PATCH"), p(u, "GET"), p(urn, "GET"), p(compact, "POST"), g("{"+b+"}", role), p(side, "PUT")}
	check(replaceRawRulesTx(ctx, tx, append(copyRules(old), rows...)))
	_, err = tx.Exec("UPDATE authorization_policy_state SET version=? WHERE policy_key=?", v, globalPolicyKey)
	check(err)
	check(tx.Commit())
	physical := func() (uint64, string) {
		var n uint64
		var stamp, ids string
		check(db.QueryRow("SELECT version,CAST(updated_at AS CHAR) FROM authorization_policy_state WHERE policy_key=?", globalPolicyKey).Scan(&n, &stamp))
		rs, err := db.Query("SELECT rule_id,rule_hash,ptype,v0,v1,v2,v3,v4,v5,created_at FROM authorization_casbin_rules ORDER BY rule_id")
		check(err)
		defer rs.Close()
		for rs.Next() {
			var z [10]string
			args := make([]any, 10)
			for i := range z {
				args[i] = &z[i]
			}
			check(rs.Scan(args...))
			ids += strings.Join(z[:], "|") + "\n"
		}
		check(rs.Err())
		return n, stamp + ids
	}
	n, raw := physical()
	eq(n, v)
	e, err := New(db)
	check(err)
	defer e.Close()
	c, err := NewCoordinator(e, storedPrincipalCatalog{role: role})
	check(err)
	expected := normalizeRawRules(append(copyRules(old), g(a, role), g(a, side), g(role, parent), p(parent, "PATCH"), p(a, "GET"), p(a, "POST"), g(b, role), p(side, "PUT")))
	logical, err := c.ListRawRules(ctx)
	check(err)
	eq(logical, expected)
	slices.Reverse(rows)
	rev, err := canonicalStoredRules(append(copyRules(old), rows...))
	check(err)
	eq(rev, expected)
	for _, id := range []string{a, u, compact, urn, "{" + a + "}", " " + u + " "} {
		r, err := c.RolesForUser(ctx, id)
		check(err)
		eq(r, []string{role, parent, side})
		for _, action := range []string{"GET", "POST", "PUT", "PATCH"} {
			ex, err := c.Explain(ctx, id, "/r6", action)
			check(err)
			eq(ex.Subject, a)
			eq(ex.Allowed, true)
		}
	}
	members, err := c.UsersForRole(ctx, " "+role+" ")
	check(err)
	want := []string{a, b}
	slices.Sort(want)
	eq(members, want)
	wrong, err := c.UsersForRole(ctx, strings.ToLower(role))
	check(err)
	eq(len(wrong), 0)
	unchanged := func() {
		n2, s := physical()
		eq(n2, v)
		if s != raw {
			t.Fatal("physical rows changed")
		}
		eq(e.EngineInfo(ctx).LocalPolicyVersion, v)
	}
	unchanged()
	changed, err := c.AddRoleForUser(ctx, a, role)
	check(err)
	eq(changed, false)
	unchanged()
	check(e.ReplaceRawRules(ctx, rev))
	unchanged()
	for _, dup := range []authz.RawRule{g(u, role), p(urn, "POST")} {
		input := append(copyRules(logical), dup)
		original := copyRules(input)
		if c.ReplaceRawRules(ctx, input) == nil {
			t.Fatal("duplicate accepted")
		}
		eq(input, original)
		unchanged()
	}
	changed, err = c.DeleteRoleForUser(ctx, u, role)
	check(err)
	eq(changed, true)
	now, _ := physical()
	eq(now, v+1)
	eq(e.EngineInfo(ctx).LocalPolicyVersion, v+1)
	durable, err := loadRawRules(ctx, db)
	check(err)
	expected = removeExactRule(expected, g(a, role))
	eq(durable, expected)
	fresh, err := New(db)
	check(err)
	defer fresh.Close()
	actual, err := fresh.ListRawRules(ctx)
	check(err)
	eq(actual, expected)
	for _, engine := range []*Engine{e, fresh} {
		for _, x := range []struct {
			id, action string
			ok         bool
		}{{a, "PATCH", false}, {b, "PATCH", true}, {u, "GET", true}, {a, "POST", true}, {a, "PUT", true}} {
			ok, err := engine.Enforce(ctx, x.id, "/r6", x.action)
			check(err)
			eq(ok, x.ok)
		}
	}
	t.Logf("fixture=10 logical=8 after=7 versions=%d -> %d", v, now)
	check(e.ReplaceRawRules(ctx, old))
}
```
