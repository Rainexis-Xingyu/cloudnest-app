# 照片分页遇到临时缩略图不可用

## 失败与诊断

2026-12-16 UTC，提交 `8edc6cd` 的 [PR Xcode 27 作业](https://github.com/Rainhouse-Xingyu/cloudnest-app/actions/runs/49699842952/job/153094191668)在 02:24:53 报告 `realBackendSearchPages` 第 36 行失败。第二页页码及 50 个文件 ID 顺序断言成立，缩略图数量断言失败。02:24:48 有一次缩略图 GET 返回 503，耗时 2046.065458 ms，响应体 57 字节。同一提交的 push 两个原生作业及 PR 的 macOS 26 作业通过。

服务端 `writeThumbnailError` 在图片处理繁忙、解码器不可用及上下文超时等情况下返回 503 和 `Retry-After: 1`。访问日志没有包含该次响应头或具体内部错误。下面验证的是能够复现相同故障的资源占用路径，无法据此区分当时 CI 的具体繁忙原因。

## 修复范围

仅在缩略图 GET 同时收到 503 及明确的一秒重试提示时，释放本次响应流、保持原并发槽位、等待一秒，再以原会话重取一次。取消和会话变更会中止等待或阻止重发，包含同一账户重新登录。持续繁忙仍向页面返回不可用。403、缺少提示或更长的等待要求不走此分支。每次成功响应都经过原有长度、类型和 SHA-256 校验。

服务器处理时限、进程预算、缓存、鉴权和全局状态码映射不变。没有对写操作增加自动重试。

## 复现与验证

- 在 `cloudnest_macos` 运行 `swift test --filter PhotoTests`。新增的恢复、重试边界和取消/重新登录三项测试在修复前共报告四个失败，修复后筛选范围 15 项通过。完整 `swift test` 注册 130 项，100 项执行通过，30 项依赖环境的条件测试跳过。
- 在仓库根目录配置一次性 MySQL、Redis 和 Go 运行环境后，执行 `GOFLAGS=-race python3 scripts/test-macos-backend.py --filter '^TestMacOSClientSearchPages$'`。仅在测试中通过公开的资源申请接口占满进程图片预算，真实 HTTP 处理器首次返回 503 及一秒提示后释放。未生成替代响应，未改分页断言。
- 修复前，首轮冷缓存出现一次真实 503，首屏缩略图数量断言失败。修复后，独立环境返回三次 503，随后整个测试记录 278 次成功的缩略图读取，含前后翻页及重复访问。照片 50/50/27、候选 50/5、名称筛选和旧锚点拒绝均通过，Go 包耗时 27.350 秒。候选列表仅验证分页，动态影像播放单独验收。
- 不带筛选器再次执行相同脚本，12 项原生与后端联调均通过，包耗时 186.878 秒，分页用例 21.17 秒。Go 1.26.12 的 `go vet -tags=integration ./integration` 以及 `go test -count=1 -race ./internal/auth ./internal/imageprep` 均通过。以上结果属于本地验证，远端作业按新提交另查。

## 远端复核

提交 `c45594a0cf838e70e45486db831a051c47544d6c` 的四次工作流成功。[PR 原生作业](https://github.com/Rainexis-Xingyu/cloudnest-app/actions/runs/49702537035)中，Xcode 27 的一秒退避用例、实际后端分页和 Go 分页外层分别用时 1.109、7.253、37.27 秒，macOS 26 对应为 1.021、7.537、38.39 秒。两项原生作业都完成了完整联调和非 UTC 联调。[PR 后端作业](https://github.com/Rainexis-Xingyu/cloudnest-app/actions/runs/49702537079)的十项任务均成功，包括自定义权限下的当前会话、同用户独立登录、客户端只读及管理边界回归，以及漏洞检查。[分支原生](https://github.com/Rainexis-Xingyu/cloudnest-app/actions/runs/49702531328)及[分支后端](https://github.com/Rainexis-Xingyu/cloudnest-app/actions/runs/49702531336)也通过。这些结果仅对应上述提交。
