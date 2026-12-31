## 2026-12-31 审批异常提示复审
- cmd/bpm.go 和 bpm_verify.go 只对确实为空的列表提示排查步骤。更新草稿后回读不一致时，明确按草稿版本核对。
- cmd/bpm_test.go 和 bpm_write_test.go 补充旧响应未给 total、同时有发布版与草稿时的用例。

## 2026-12-31 审批异常提示与恢复复测
- cmd/bpm.go、bpm_write.go、bpm_verify.go 补充空列表提示、只读查看、版本冲突和写后核对步骤。保留原诊断与重试策略。
- cmd/bpm_test.go、bpm_write_test.go 覆盖提示、冲突和 503 回读。全量测试、vet、lint、BPM 竞态测试通过。

## 2026-12-31 审批模板飞书接入状态
- internal/api/bpm.go、cmd/bpm.go 仅向列表和详情透传是否启用飞书与接入状态，保留 false 和未返回的区别，不写入草稿。
- cmd/bpm_test.go 覆盖新旧响应与草稿隔离。通过全量测试、vet、lint、BPM 竞态测试及 Dev 已接入与未接入对照。

## 2026-12-31 审批草稿保存异常核对
- internal/api/bpm.go 识别 HTTP 200 中的 503，保留业务码，与 502、504 共用原有写后回读逻辑，不影响其他客户端。
- cmd/bpm_write_test.go 覆盖回读确认与旧草稿两种结果，断言不重发。通过全量测试、vet、lint 和 BPM 竞态测试。

## 2026-12-31 审批 Dev 联调修正
- internal/api/bpm.go 保留 502、503、504 的 HTTP 状态，复用结果未知时的只读核对。限定 BPM 客户端。
- internal/api/bpm_test.go 覆盖纯文本及 JSON 网关错误，测试、竞态和 lint 通过。

## 2026-12-31 审批流程配置与版本复核
- `cmd/bpm*.go`、`internal/api/bpm*.go` 增加七个命令和 Console 模板协议测试，入口见 README 与各层 CLAUDE.md。
- 按实际应用和权限选择版本，编辑文件保留原 revision。预览比较本次修改，确认发布前展示草稿与已发布版的完整差异。
- 新建一次传完整定义，冲突不转更新。保存、发布与单独启停后核对详情。超时只读查证，新建无 key 时按绑定表单分页核实。
- 验证使用本地模拟服务、专项竞态测试、make vet、make test 与 golangci-lint。部署需先升级 Workflow 和 Console，真实账号跨端联调另验。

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
