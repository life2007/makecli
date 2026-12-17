## 2026-12-17 自动化命令静态检查
- cmd/automation：执行时避免复制整份命令参数；重试与重新执行的测试显式检查 JSON 编解码错误。

## 2026-12-17 Skill 清单摘要兼容（V45）
- internal/skillsync：只比较有效的 Git 树 SHA-1，缺失或不可比时返回 unknown，不误报过期或改写锁文件。
- inventory_test、channel_test：覆盖 stable/beta 的 64 位摘要、缺失、非法及正常版本比较。

## 2026-12-16 自动化保存与恢复命令
- cmd/automation 与 internal/api：缺省创建停用，缺省更新不回写旧状态，显式启用需 --confirm。
- run retry / replay 使用原记录和当前配置两个接口，要求 --confirm 和可复用的 --request-id。
- 本地模拟接口验证环境、显式与缺省状态和命令路由。需先升级 Workflow 再发布本版 CLI。

## 2026-10-26：TC-013 初始化期间构建日志漏读回归
- 摘要：先保存构建起点，再扫描部署历史，防止期间新增构建失败被 tail=0 跳过。
- 涉及文件：logs_stages、logs_follow_start_test、帮助、README及模块地图；详见 ai-changes-app-build-logs.md。
- 决策：保持各流独立初始快照和既有部署历史过滤语义，后续按游标读取；不依赖任务阶段猜测历史。
- 验证：两例先红后绿，专项竞态20轮及全量竞态、vet/build、npm、lint通过；独立复审通过。

## 2026-10-26：TC-013 阶段跟随游标初始化
- 摘要：all + tail=0 + follow 在初始化阶段建立部署读取起点，阶段切换后不再过滤新事件。
- 涉及模块：logs_stages、HTTP 回归测试、命令帮助及文档；详细记录见 ai-changes-app-build-logs.md。
- 决策：复用现有分页与错误检查，只调整零历史组合跟随的初始化时机，兼容游标续读及其他模式。
- 验证：TDD、全量竞态、vet/build、npm、lint 与复审通过；真实任务 505 确认修复版完整展示原版遗漏的部署失败内容。

# AI 变更记录
