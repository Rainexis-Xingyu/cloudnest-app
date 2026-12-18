# G02 与 G01 独立审查整改报告

2026 年 12 月 17 日，G00–G11 在 `25de2f7` 完成提交和验收后，依次读取 [PR #3 的 Review 5794472586](https://github.com/Rainexis-Xingyu/cloudnest-app/pull/3#pullrequestreview-5794472586) 和 [PR #2 的 Review 5794472324](https://github.com/Rainexis-Xingyu/cloudnest-app/pull/2#pullrequestreview-5794472324)。两份均为 COMMENTED。修复基于包含后续实现的 PR #12，保留 #2、#3 原分支供对照。请按最新累积版本复审，单独合并旧分支不会带入这些修复。

## G02 P1 共享目录

**复现成功。** 在 MySQL 8.4.13 和 Redis 中，Alice 把个人目录以 write 授予 Bob。Bob 新建子目录、上传、复制成功。修复前 Alice 的普通列表与游标列表均返回空集合，期望 ID 为 2、3、5。Bob 移入未授权的私有原件还会得到 200。

**本次选择创建者持有、按对象显式授权。** 沿用已有文件、历史和计费主体，避免隐式转移产权或让协作者消耗目录主人的容量。该选择及下表行为请一并复审。

| 场景 | 现行行为与回归 |
| --- | --- |
| 新建、上传和复制 | 个人目录中的新对象归创建者，目标目录所有者获得显式 write。文件、授权、审计同一事务，注入授权失败后无残留。复制树的全部新节点均授权，原件和原件历史不扩权。 |
| 可见性 | Alice 和 Bob 在两种列表中都看到三项，Alice 能改名、修改版本和移入回收站。第三人列目录或下载均为 403。其他协作者不因父目录授权自动获得子项权限。托管空间继续按角色统一授权。 |
| 移动、恢复与撤权 | 已有对象不自动新增授权。移入前目标目录所有者须已拥有该项或有 write，否则 403。恢复同样复查目标。撤销或降级直接上级所有者的 write 先返回 409 和 `move_before_revoke`，移出后可撤权。即使 Bob 已失去父目录权限，仍能把自己的项目移回个人根。父目录不可写时不擅自改为其他恢复位置。 |
| 新版本、容量 | Bob 原有 11 字节，Alice 为 Bob 的文件上传 5 字节新版本，Bob 预留 5，提交后两人均可读当前与历史。Alice 用量和预留均为零。上限 16 时再复制返回 507。 |
| 回收站、永久删除与 GC | 个人对象仅出现在其所有者回收站，Alice 无权恢复或永久删除 Bob 的文件。Bob 可恢复，永久删除后余 8 字节。保留对象和历史继续计费。物理回收另查全部引用和读取租约。 |
| 历史记录 | 不批量授予历史混合所有权目录权限。旧对象需双方核实后逐项授权或由所有者移出。复制并发回归先断言新授权存在，再仅在测试库移除授权模拟旧数据，仍要求递归复制拒绝且不产生半棵树。 |

实现见 [存储事务](../../cloudnest_go/internal/storage/mysql/file_repo.go)、[发布规则](../../cloudnest_go/internal/storage/mysql/workspace_access.go)、[撤权保护](../../cloudnest_go/internal/storage/mysql/collaboration_repo.go)。[专项测试](../../cloudnest_go/integration/shared_destination_test.go)包含四轮并发，移动、删除、恢复每轮各八个请求，逐轮核对双方字节、授权数量和账本。macOS 文件页和目标选择器提示计费及读写范围，测试覆盖个人、他人、未知所有者和返回根目录。新增提示通过状态测试与 Release 构建，未另做窗口截图验收。

## G02 P1 部署验证

1. **数据库备份副本。** 在专属临时数据库运行 `cbad48b` 的真实 21 表初始化器，写入合成用户、授权、版本与文件，导出 20,986 字节 SQL。实际还原后加入重复文件名，迁移被拒且两个冲突行保留。重新恢复、执行模型计划、文件名唯一约束与存储引用迁移，检查结构、旧版本和下载内容，最后再恢复原库并比对结构、账户及版本。另用 `6e2c879` 的真实服务和接口生成 62,405 字节 SQL 与 5 个文件，校验损坏备份拒绝、升级、离线恢复、旧程序读取、再升级，前后结构摘要一致。详见[原始库](../../cloudnest_go/integration/original_model_upgrade_test.go)和[工作空间](../../cloudnest_go/integration/legacy_workspace_upgrade_test.go)。
2. **并发及配额。** 复跑重名、并发提交、跨目录移动、同基线版本竞争、删除恢复、取消与完成竞争、预留释放、引用和读取租约。没有将单机结果外推到多实例压力上限。
3. **GC。** [已有 16 项 GC 测试](../../cloudnest_go/integration/storage_gc_test.go)复跑通过。覆盖移动后事务未提交、unlink 后日志未完成的再次执行、新引用恢复隔离对象、读租约、回收站和未知历史保留、路径越界、符号链接、硬链接及错误根。没有在生产目录运行 GC。

**上线边界。** 两套都是实际 MySQL 备份，内容来自隔离环境。未取得经授权的目标部署备份，未核对真实存量冲突、真实多卷吞吐、现场密钥和业务停写窗口。正式切换前仍需在目标部署的独立备份副本上按[部署指南](../delivery/11-deployment-guide.md)核对，不能用本次结果宣告生产放行。

## G02 P2 后续实现核对

| 审查项 | 结果 |
| --- | --- |
| 重复 complete | 后续已提供[持久回执与真实丢响应回归](../../cloudnest_go/integration/upload_receipt_test.go)。原任务、当前身份和合同一致时重放原回执，不能借回执恢复已删除文件。旧完成记录缺回执时不得猜测成功结果。 |
| 候选对象与临时盘 | [传输登记](TRANSFER-REGISTRY.md)已有预算、租约和崩溃对账，核对提交、取消、到期、进程中止、路径替换及失败恢复。未知对象保留供审核。 |
| 大文件与 ZIP 压力 | [校验准入](VERIFICATION-IO.md)、[归档](ARCHIVE-TRANSFERS.md)和[传输实测](../delivery/08-transfer-report.md)已有证据。复跑限额、拒绝、取消及租约释放。低配冷盘、多实例 CPU、磁盘和数据库联合压测登记为 FILE-REVIEW-01，未宣称完成。 |
| 空文件、超大目录、重试 | [空文件](EMPTY-UPLOADS.md)与限额回归通过。新增 10,001 节点含根目录，直接 ZIP 和批量下载均为小型 JSON 409，无部分内容或私有子名。应拆分请求，临时资源争用才按 Retry-After 重试。 |

## G01 P1 与 P2

| 审查项 | 整改与验证 |
| --- | --- |
| P1 反向代理和 FRP | [真实 TLS 代理回归](../../cloudnest_go/integration/login_rate_test.go)复现同一代理第二位用户首次请求收到 429。修复后首位用户第 31 次 429，第二位错误凭据正常返回 401。伪造头不绕过限流，可信代理多值输入返回 400。具体配置见下。 |
| P1 旧账户及秘密轮换 | 现有 [reset-password 和全端撤销](ACCOUNT-RECOVERY.md)复跑通过，包含明文账户、身份精确匹配、审计回滚和禁用状态。补充通知、轮换与回退步骤。未发送通知或更换任何实际秘密。 |
| P1 升级和多端 | 在已升级的 SQL 备份副本上保留旧 Redis 条目，轮换测试签名密钥后旧 JWT 及旧格式会话均为 401。新建两个不同会话，logout-all 使两者失效，另一账户仍有效。禁用后原会话 401，重新登录 403。首轮把重新登录错写成 401，核对接口后更正断言并重跑。恢复后原账户、结构及版本一致。 |
| P2 初始化密码 | 新增 `bootstrap-admin --stdin`，专用管道或仅所有者可读写的文件。空输入拒绝，无环境变量回退，验证 bcrypt 与输入一致、无明文输出、重复初始化拒绝。旧命令保留原注入方式。 |
| P2 结构漂移及 Redis | 后续已有[版本化迁移](MODEL-MIGRATIONS.md)、[只读审计](SCHEMA-AUDIT.md)、[就绪监测](RUNTIME-METRICS.md)。复跑重名/结构漂移拒绝、Redis 不可用、黑洞与恢复、SQL 池耗尽。登录保护不可用返回 503，不放开限流。 |

### 可信入口配置

默认留空 `CLOUDNEST_LOGIN_PROXY_IPS`。只填写能隔离访问、会**覆盖**客户端转发头的直连 HTTP 网关的精确 IP，以逗号分隔。拒绝主机名、网段、通配和无效项。网关必须将 X-Forwarded-For 重写为一个经过核实的客户端 IP。禁止追加原头。名单内的连接未给出有效单值时登录返回 400。普通直连继续忽略转发头。仅登录限流采用此策略，分享和设备接口不变。

裸 TCP、TLS 透传、FRP 客户端和可被其他进程共用的回环出口不具备上述保证，禁止仅因其是转发端就加入名单。这些路径默认仍共用对端预算。需要分开时在 CloudNest 前部署满足条件的专用 HTTP 网关，隔离其到后端的连接并做逐来源限流。未在用户公网服务器切换代理。

## 验证范围与复现

[测试清单、耗时及备份摘要](G02-G01-REVIEW-VERIFICATION.json)绑定代码树。Go 1.26.12 开启 race，23 个有测试的包通过，vet、build、模块校验通过。179 项数据库与故障专项通过，另 5 项边界专项通过，两组重叠 3 项。原始初始化器及工作空间恢复各单独运行。Swift 138 项注册，108 项执行通过、30 项条件跳过。两份 Review 的已解决项未重写。

另在干净的 `ea8ebfa` 上执行正式空库迁移并重新导出。40 表、310 列、107 个索引、3 个物理外键与原结构一致，111 个路由清单逐字节相同。

在隔离环境中运行下列命令。前两条会构建真实新旧程序，要求生产源码已提交。第三条使用一次性容器。请勿指向生产数据库。

```bash
./scripts/test-original-model-upgrade.sh
CLOUDNEST_TEST_UPGRADE_REPORT="$(mktemp -d)/upgrade.json" ./scripts/test-workspace-upgrade.sh
./scripts/test-integration.sh -run '^Test(SharedDestination|ArchiveOverTree|LoginRateLimit|StorageGC|LegacyPlaintext|OperatorPassword|LogoutAll)'
(cd cloudnest_macos && swift test -j 3)
```
