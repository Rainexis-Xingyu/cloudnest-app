# 版本上传结果提示

2026-12-13 真实双账户 GUI 验收中，Bob 对 Alice 文件的只读授权允许查看历史，但追加版本被服务器拒绝。历史行、选择和写入口已正确清空/禁用；错误旁却仍显示“新版本已加入传输队列”。任务确实曾入队，这条提示在任务失败后继续保留会使当前结果难以判断。

`FileVersionState.observeUpload` 的失败分支只更新 error，未清除先前 notice；取消分支也未清除旧 error。修复只在这两种终态替换提示，不改变授权、传输任务、取消协议、版本基线或失败后的历史清理。实际发布成功但刷新失败的提示仍明确保留，避免把已提交的版本误说成未提交。

## 回归

扩展现有 `realBackendVersionUpload`：通过真实 Go HTTPS/MySQL/Redis 创建并暂停版本上传，由另一请求推进当前版本，再恢复原任务触发真实旧基线拒绝。检查失败后只有当前错误、没有排队提示，历史和当前版本已清空；取消同一任务后只有取消提示、没有旧错误。随后原测试继续验证重新确认基线后的版本发布、历史/当前字节、错误绑定回执和取消。

| 验证 | 结果 |
|---|---|
| 修复前真实联调 | 12.622s，两个新增断言失败：`history.notice == nil`、`history.error == nil` |
| 修复后同用例 | 12.770s，通过；Go 外层 29.85s，default-permissions 子项 23.50s |
| 新构建 GUI 的只读拒绝 | 新私有 TLS/内存会话中实际 403；只显示当前权限错误，排队提示消失，历史/选择/写入口清空禁用；API 复核当前版本仍为 1；App 正常退出 |
| 取消后的旧错误清理 | 真实联调断言通过；未在 GUI 重复，不扩大上述 GUI 范围 |
| 新提交 CI | 待提交后单独核验，不复用父提交绿灯 |

专项命令使用 `scripts/test-macos-backend.py --filter '^TestMacOSClientSession/default-permissions$'`，并设置 `CLOUDNEST_SWIFT_TEST_FILTER=realBackendVersionUpload`。只连接该脚本新建的隔离数据库和 Redis；范围是一条真实联调用例，不称完整 Swift 测试集或全部权限矩阵。

[机器收据](../delivery/data/version-feedback-validation.json)记录实际源码摘要、签名后 App 二进制摘要和范围。人工夹具通过 stop 标记正常结束，源码在运行期间未变；正式 App/Core 视图与网络契约保持一致，私有验收入口不被称为生产 Keychain 联合登录。
