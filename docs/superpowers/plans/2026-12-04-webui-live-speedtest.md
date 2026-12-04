# WebUI Full Live Speedtest Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 让用户独立选择运营商与地区、测完所有匹配候选，并在测速过程中实时看到进度和逐条结果。

**Architecture:** 在现有 WebUI 测速代码上改造候选筛选、后台任务和页面；复用固定 IP 测速引擎与按版本应用配置的路径。后台按候选发送开始/结束事件，浏览器沿现有同源 API 每秒增量读取，不新增传输机制或监听器。

**Tech Stack:** Go、`net/http`、`context`、现有 `speedtest`/`ipdata`、原生 HTML/CSS/JS。

**Spec:** [WebUI 全量实时测速设计](../specs/2026-12-04-webui-live-speedtest-design.md)。以当前目录已有的 WebUI 测速实现为基线，不重做[原计划](2026-12-04-webui-speedtest.md)。

## Global Constraints

- 运营商、地区独立筛选并取交集；未标注运营商的条目只在「全部」时参与。不匹配时不回退全库。
- 每个符合条件的去重公网 IPv4 都测一次；不抽测、不截断候选列表，不接收浏览器给出的目标 IP 或 URL。
- 同一进程仅一轮，并发数 1–4（默认 2），单 IP 超时 1–30 秒（默认 6 秒），每个 IP 最多读取 2 MiB 响应体，不跟随重定向、不自动重试。移除原来的 45 秒整轮截断；每轮参数开始前设定，运行中固定。
- 只保留最近一轮在内存；正常完成整轮后才可手动应用任一成功结果，保留原同源、版本校验与原子应用。XboxApp 仍暂不可测速。
- 不新增监听、依赖、前端构建或数据库；Go 1.23+、Linux amd64/arm64、无 cgo。不改 CLI 输出和 DNS/HTTP 302 内核；自动化和浏览器验收使用本地测试服务。
- Git 提交仅在用户明确授权时创建；摘要用中文，提交前运行 `go vet ./...` 和 `go test ./...`。

## Review Focus

1. 地区和运营商都指定、只有单项命中或候选无运营商标注时，筛选结果不被错误放宽（Task 1）。
2. 合格列表超过 24 条或运行超过 45 秒时，最后一条仍会测到；确认后名单数量变了则明确重新确认（Task 1、2）。
3. 一条已测完而另一条仍在跑时，第一条已可见；轮询重试、错序响应与换轮不能重复、漏掉或混入旧结果（Task 2、3）。
4. 单 IP 超时只失败该候选、不计排队时间；取消保留已完成数据，旧拨号完全退出前拒绝新一轮（Task 2）。
5. 结果最终排序或并发更新后，选择某行仍应用该行 IP；运行中与已取消轮次不能应用（Task 2、3）。

---

### Task 1: 双筛选与全量候选确认

**Files:** 修改 `internal/speedtest/{web_candidates.go,web_candidates_test.go}`、`internal/webui/{services.go,services_test.go,speedtest.go,speedtest_jobs.go,speedtest_test.go,static/index.html,static/app.js}`。

**Interfaces:** `speedtest.CandidateFilters{Carrier, Region string}`；`speedtest.WebCandidates(list *ipdata.List, filters CandidateFilters) ([]ipdata.Entry, error)`。`GET /api/v1/services` 分别返回 `carriers` 和 `regions`；`GET /api/v1/speedtests/candidates?service=XboxCn1&carrier=telecom&region=hk` 返回 `{"count":30,"max_body_bytes":62914560}`；`POST /api/v1/speedtests` 接收 `service`、`carrier`、`region`、`expected_count`、`concurrency` 和 `timeout_seconds`。空筛选值代表全部；`expected_count` 必须为正整数。并发和超时必须分别是 1–4、1–30 的整数；省略时分别默认 2 和 6，传入 `null`、非整数或越界值时返回 `400 invalid_request`，不偷偷截断。job 响应回显生效的 `concurrency` 和 `timeout_seconds`。

- [ ] **写红测。** `TestWebCandidatesFiltersAllMatches` 构造 30 个「香港 电信」、另加「香港 联通」「日本 电信」「香港（未标注运营商）」、重复和非公网 IP；`{Carrier:"telecom",Region:"hk"}` 返回按库顺序的全部 30 项（断言末尾项在内），`{Region:"hk"}` 还包含另两条香港记录；`{Carrier:"hk"}` 返回 `ErrInvalidCarrier`，`{Region:"telecom"}` 返回 `ErrInvalidRegion`。`TestSpeedtestCandidateConfirmation`：计数接口不拨号、30 条的上限为 `30*(2<<20)` 字节（即 62,914,560）；库改为 31 条时旧确认返回 `409 candidates_changed` 且未启动；确认 31 后 worker 收到全部 31 条，且服务上下文无期限时 worker 不额外带 45 秒期限。零候选时返回计数 0，开始仍返回 `422 no_candidates`。`TestSpeedtestExecutionOptions`：省略参数得到 2/6，显式请求 1/15 时 job 与 worker 均收到 1 并发、15 秒；并发为 0 或 5、超时为 0 或 31、传小数 / 字符串 / `null` 都返回 400 且不启动任务。
- [ ] **验证红测。** `go test ./internal/speedtest ./internal/webui -run 'Test(WebCandidates|ServiceCatalog|SpeedtestCandidateConfirmation|SpeedtestExecutionOptions)'`；期望不支持新筛选和确认协议。
- [ ] **改造候选和启动。** 用现有关键词分别校验、按记录做 AND 匹配，再用现有公网 IPv4 检查和标准化去重；删除抽样上限及索引公式。预览与启动共用按服务加载的候选逻辑；启动以加载后的长度核对确认。任务继承服务取消上下文，不再用 45 秒总期限。校验参数后保存本轮不可变设置，传给 `Runner.Concurrency` 和 `Runner.Timeout`，再由 Task 2 将超时覆盖整个候选。
- [ ] **接入选择框和确认。** 拆分「运营商」与「地区」，同时选定后刷新当前候选数和响应体上限；过时的预览响应不能改写当前选择。页面显示「全量测速」，启动前确认实际数量、并发与单 IP 超时；加整数输入框和上述范围/默认值，运行或取消中锁定选项，展示服务器回显的参数。收到 `candidates_changed` 刷新预览，不自动开始。用 `total` 替代 job 和 UI 中的 `sampled/eligible`。
- [ ] **验证绿测。** 重跑红测命令和 `go test ./...`；浏览器检查交集、无匹配及变动后重新确认，设置 1 并发 / 15 秒并验证运行期间选项锁定、页面回显 1 / 15。经授权可提交 `feat: 支持按运营商和地区进行全量测速`。

### Task 2: 逐候选事件和可恢复的结果流

**Files:** 修改 `internal/speedtest/{runner.go,transport_test.go}`、`internal/webui/{speedtest_jobs.go,speedtest.go,speedtest_test.go}`。

**Interfaces:** 消费 Task 1 全量列表；新增 `speedtest.ProbeEvent{Index int, Result *Result}`（开始时 Result 为 nil，结束时为结果）、`(*speedtest.Runner).RunLimitedProgress(ctx context.Context, maxBytes int64, emit func(ProbeEvent))`。`GET /api/v1/speedtests/current` 的 job 增加 `queued`、`active:[{id,ip}]`、`completed`、`succeeded`、`failed`、`untested`、`next_cursor`；`results` 为按完成顺序的列表。`?job_id=<id>&after=<cursor>` 返回对应轮次该游标之后的行；缺游标、ID 已换或游标超出当前行数时返回全量及新游标。结果 ID 是候选库顺序的 1-based 序号，游标是已写入结果数，两者不混用。

- [ ] **写红测。** `TestRunLimitedProgressBeforeCompletion`：用并发本地测试服务阻塞一个请求，另一个结束后先收到独立结果事件，不等待阻塞请求；每个 Index 只发一次结束事件。`TestRunLimitedProgressSerialTimeout`：并发=1 时阻塞本地候选 A，断言 B 不会提前开始；A 的单 IP 期限到达后收到超时结果并清理连接，B 随即开始且能在自己的完整时限内成功。`TestSpeedtestProgressCursor`：后台运行中已完成 1 条时 HTTP 返回 `completed==1` 和一行；带正确游标重读得到空，没有漏行或重复；第二条完成后从同游标能取得第二条；换轮恢复全量。`TestSpeedtestProgressCancelAndApply`：取消时保留已有一行，最终 `untested == total-completed`，未释放 worker 前重复开始 409，运行中/取消后应用 422；正常结束后以稳定 ID 应用排序前后的同一结果，版本冲突仍 409。
- [ ] **验证红测。** `go test ./internal/speedtest ./internal/webui -run 'Test(RunLimitedProgress|SpeedtestProgress)'`；期望未发送或发布逐候选事件。
- [ ] **接入事件和状态。** 在现有调度器里于实际开始与测完清理后调用 `emit`，保持 `Run`、`RunLimited` 入口与 CLI 输出原样；在候选取得并发名额后，为 Web 入口用 `Runner.Timeout` 派生候选上下文，覆盖拨号、下载与 ICMP。仅候选期限到达时发布 `error:"timeout"`，继续调度后续候选；整轮取消仍不把未完成条目记作超时。事件可能并发，任务层在锁内累加进度并快照结果，网络、配置写入不持状态锁。取消继续等待现有拨号/下载/ICMP 清理；在取消请求之后才终止的条目标为未完成，不作为失败测量。`GET` 返回活动 IP 与增量行；应用按稳定 ID 查找，不按表格或完成数组位置索引，保留现有轮次替换与应用串行保护。
- [ ] **验证绿测。** 重跑红测命令和 `go test -race ./internal/speedtest ./internal/webui ./internal/app`。经授权可提交 `feat: 逐条发布 Web 测速结果和任务进度`。

### Task 3: 实时显示与验收

**Files:** 修改 `internal/webui/static/{app.js,index.html,style.css}`、`README.md`、`deploy/README.md`，用本地测试服务做浏览器验收。

**Interfaces:** 消费 Task 2 增量 `job`；保留现有 `api` 登录检查、导航取消定时器及 `POST /api/v1/speedtests/{id}/apply` 的强 `If-Match`。

- [ ] **写并运行浏览器红测。** `BrowserShowsSpeedtestWhileRunning`：本地放行候选 A 阻塞 B，页面还显示「测速中」时已显示 A 的 IP 与速率，B 在进行中，应用不可点击；确认 A 不因连续轮询重复。`BrowserRestoresSpeedtestAndAppliesStableID`：刷新重新登录可恢复已出现的行，其他标签启动新轮后不混入旧行；任务结束排序改变时选择非第一名，真实回环 DNS 读到该选中 IP，且不丢弃配置页草稿。开始前先确认找不到实时 UI 或无法在 running 时看到行。
- [ ] **实现实时渲染。** 每秒最多一个状态请求；按轮次与游标去重、按完成顺序追加，对切页/退出及过期响应做屏蔽。显示 `completed / total`、排队、进行、成功和失败；单 IP 超时的行标为「超时」，刷新恢复时仍显示本轮并发和超时。取消后显示未完成数并保留已有行。正常完成才按成功优先和速率重排，并启用成功行的应用操作；确认框仍显示对应服务及旧/新 IP。
- [ ] **验证绿测和更新文档。** 重跑上述浏览器场景，覆盖窄屏、键盘、切页/退出停止轮询、取消后应用禁用。文档删掉「24 个」「抽测」「45 秒」旧描述，说明每轮全部候选、最坏响应体读取量、如何调低并发、单 IP 超时与取消。运行 `go vet ./...`、`go test ./...`、`go test -race ./internal/speedtest ./internal/webui ./internal/app ./internal/cli`、`go test ./internal/app -run '^TestEndToEndHighPorts$' -count=1` 及 Linux amd64/arm64 `CGO_ENABLED=0 go build ./...`。经授权可提交 `feat: 在测速页实时展示进度和逐条结果`。
