# CloudNest 毕业设计交付材料

本目录面向评阅和答辩，按真实实现组织最终材料；`docs/remediation` 保留逐次整改、原始失败及测试来源。报告功能基准为 G10 的 `a2d60ec`，本分支为其上的独立 G11 交付与验收修复分支；后续产品补丁各有独立实录。G10/其他 PR 尚未合并，原 Goal 完成后已核对 G01/G02 两份 Review，见[逐项整改](../remediation/G02-G01-REVIEW.md)。

现有十二份交付材料：架构、技术选型、数据库、核心设计、REST API，以及AI、FRP、传输、安全报告、macOS 说明、部署指南和答辩演示流程。2026 年 12 月 17 日的[单轮十四步实录](../remediation/G11-NATIVE-ACCEPTANCE.md#12-月-17-日单轮十四步验收)和[收据](data/native-continuous-20261217.json)分别标注原生操作、API 校验和故障注入。[REST核对记录](data/api-validation.json)明确列出111操作检查和字段来源复核的范围。

[原始需求与证据核对](REQUIREMENTS-AUDIT.md)逐项覆盖架构/安全、文件、AI十四项、FRP、原生交互和十二份材料；明确推荐/条件项、历史证据及同一隔离环境下的演示证据。它是追踪审计，不将存在实现或历史绿灯等同于所有当前场景通过。

时间回执修复 `eac1822` 的[四条工作流及十二项PR原始日志](data/creation-receipt-ci-20261215.json)已核实成功：完整后端412项、网络2项、AI协议50项零失败/跳过，双平台原生/迁移/恢复/发布与实际归档/DMG通过。该收据绑定产品提交；本次需求审计及文档更正不改产品源码，仍按文档新提交检查。

[基础验证记录](data/foundation-validation.json)包含实际迁移导出、CLI race、图形渲染与当前GiB验收来源。CI另执行文档结构/源码锚点、实际路由一致性和新的隔离空库正式初始化导出；旧提交的绿灯不能代替新提交结果。

基础提交7fdbe204的[精确CI收据](data/foundation-ci.json)已核实12项PR任务与两条push成功。分支创建的父提交另有Go模块DNS失败，新head push首次取消后原样重跑；原记录保留。已[下载并核对正式迁移制品](data/ci-inventory-comparison.json)，没有把只看任务状态称为结构比较。后续文档提交仍单独核查CI。

报告提交a68d390的[12项PR与push收据](data/reports-ci.json)、REST提交01e13f4的[独立CI收据](data/api-ci.json)均已核实成功。[两轮原生实录](../remediation/G11-NATIVE-ACCEPTANCE.md)包括实际模型/三隧道、64 MiB+173字节跨进程恢复、授权/分享/设置/CSV及原始失败；当时未完成单轮演示。实测发现的[绑定时间响应](../remediation/LIVE-PHOTO-CREATE-TIME.md)已补充修复前失败与修复后真实数据库/原生回归；修复提交5d5cc80的[四条工作流和十二项PR任务](data/native-ci-5d5cc80.json)也已核实通过。本地人工夹具后续改动需独立验收。

| 序号 | 必需交付 | 当前状态 |
|---|---|---|
| 01 | [系统总体架构图与说明](01-architecture.md) | 可审阅稿；SVG已实际渲染检查 |
| 02 | [技术选型与架构设计](02-technology.md) | 可审阅稿；版本取自源码锁定值 |
| 03 | [数据库设计与ER](03-database.md)、[完整数据字典](DATABASE-DICTIONARY.md) | 正式初始化实测40表/310列/3物理外键 |
| 04 | [核心功能设计说明](04-core-design.md) | 可审阅稿；状态、事务、授权及恢复边界 |
| 05 | [REST API 文档](05-rest-api.md) | 可审阅稿；111操作请求/响应/错误、241项明确范围源码锚点；检查不代替行为测试 |
| 06 | [AI 检索原理与测试报告](06-ai-report.md) | 可审阅稿；固定质量评估、真实模型与失败例 |
| 07 | [FRP 功能设计与测试报告](07-frp-report.md) | 可审阅稿；隔离三隧道与独立历史公网证据 |
| 08 | [文件上传下载测试报告](08-transfer-report.md) | 可审阅稿；当前GiB跨进程恢复及资源观测 |
| 09 | [系统安全测试报告](09-security-report.md) | 可审阅稿；风险/反例矩阵，另附正式 Review 整改 |
| 10 | [macOS 客户端功能说明](10-macos-guide.md) | 可审阅稿；功能、键盘、实测与安装边界 |
| 11 | [系统部署、运行与备份恢复指南](11-deployment-guide.md) | 可审阅稿；正式初始化/升级、配置优先级和三类凭据隔离 |
| 12 | [毕业答辩演示流程与最终验收](12-defense-demo.md) | 单轮十四步已执行，83 项追踪与测试边界见需求核对 |

## 证据与使用方式

12 月 13 日的[追加原生验收](data/native-acceptance-20261213.json)验证旧窗口版本冲突、真实模型故障/重试/恢复、Agent 正常重启后三隧道及新的 64 MiB 跨进程字节。运行在中断期间超时，完整十四步继续开放。[版本提示修复](../remediation/MACOS-VERSION-FEEDBACK.md)已完成真实联调红绿与新构建 GUI 拒绝场景复验，新提交 CI 单独核对。

caf8c70 的新漏洞关口发现五项可达公告；[Go 1.26.12 安全更新](../remediation/GO-1.26.12-SECURITY.md)已完成本地模块校验、vet/build/race、原生会话和漏洞复扫。数据库机器清单由公开模块更新提交的干净检出重新执行正式迁移导出，结构指纹未变；新提交 CI 继续，不沿用旧源码的安全结论。

2026-12-14 UTC，安全更新 `28c76db` 的[独立 CI](data/go12612-ci-20261214.json)及后续图片修复 `81540b0` 的[独立 CI](data/imageprep-ci-20261214.json)均已核实四条工作流、十二项 PR 原始日志全部成功。[16 位 PNG 分配修复](../remediation/IMAGE-PREP-PIXELS.md)保持同输入处理输出摘要和资源限制，真实模型组合复验通过；按用户要求取得的 11 张主要功能论文截图保存于用户桌面。其后连续 GUI 轮次仍因长时间续接中断到期，失败与局限已归档，不能由 CI 或论文截图代替十四步连续演示。

2026-12-15 UTC，追加[连续 GUI 部分实录](data/native-acceptance-20261214.json)，保留其超时和未执行步骤。实测发现的目录、空间与版本新建零时间已补[四条数据库复现与修复](../remediation/CREATION-RECEIPT-TIMES.md)，权限/并发/回滚、非 UTC、原生版本联调与完整单元通过；新提交 CI 独立核对。

[数据库机器清单](data/database-catalog.json)来自一次性空库的正式版本二计划/执行、活动名称和存储引用迁移，不使用参考 AutoMigrate 初始化。实际得到40张表、310列、107个不同索引对象、3条物理外键、5个触发器和1个过程。原审计的140条索引元数据是多列索引的分量，不是140个不同索引。

[路由清单](data/routes.json)来自实际 `Container.NewRouter().Routes()`；注册前后结构指纹相同。它不描述所有请求体/响应体，也不代替资源授权或功能测试。路由一致性检查在仓库根目录执行：

```sh
cd cloudnest_go
go run ./cmd/contract-inventory --check ../docs/delivery/data/routes.json
```

命令不加载`.env`、不连接数据库/Redis、不运行HTTP处理器、不创建应用数据。新路由、遗漏、重复、额外JSON文档或超限输入均不能被静默接受。正式结构的复现必须使用 TESTING 中新建的一次性 MySQL/Redis 环境，再显式启用 `integration,delivery` 和 `TestDeliveryProductionInventory`；该用例会初始化自己的空库，绝不能指向已有项目库。导出文件通过 `CLOUDNEST_DELIVERY_INVENTORY` 指定新的绝对路径，已存在文件拒绝覆盖。

将原始导出转为本目录机器清单和数据字典：

```sh
python3 scripts/normalize-delivery-inventory.py /absolute/private-inventory.json docs/delivery
python3 scripts/render-delivery-diagrams.py docs/delivery/assets
python3 scripts/check-delivery.py
```

这些是仓库文档生成操作；不会把某台生产库自动认定为已审核、已迁移或已备份。所有性能数字须随测试报告给出源提交、硬件、数据、协议、规模和失败范围；历史成功不自动扩大到后续源码或所有部署环境。
