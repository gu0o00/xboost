# WebUI Speedtest Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 在 WebUI 中提供服务域名说明、按服务测速，以及将任一有效测量结果应用到该服务的操作。

**Architecture:** 从 `rules.Services` 生成服务目录；CLI 与 WebUI 共享测速 profile，WebUI 使用限量采样入口。Web 服务持有最近一轮任务，应用结果通过 `app.ReadMappingConfig` / `app.UpdateMappingConfig` 的版本校验与原子保存，不开子进程。

**Tech Stack:** Go、`net/http`、`context`、现有 `speedtest`/`ipdata`、原生 HTML/CSS/JS。

**Spec:** [WebUI 测速与服务域名说明](../specs/2026-12-04-webui-speedtest-design.md)。

> 后续改动：以[全量实时测速实施计划](2026-12-04-webui-live-speedtest.md)为准，取消抽测并增加运营商独立筛选和逐条实时结果。本文保留为现有实现的基线。

## Global Constraints

- 显式启用、仅 HTTP、单密码 Bearer、Host 与写请求的精确同源校验；不新增监听，不接受任意目标地址。
- 不改 DNS/HTTP 302 内核、现有 CLI 参数与输出、服务优先级或 Host.json 语义。
- Go 1.23+、Linux amd64/arm64、无 cgo；无新增依赖、前端构建或数据库；自动化和浏览器验收只用本地测试服务。
- 单轮最多 24 个公网 IPv4 候选，4 并发、每候选 6 秒、最多读取 2 MiB，单轮最多 45 秒；不跟随重定向。
- 只保留最近一轮于内存，不自动开始、重试或应用；手动应用只写对应的 `service_ips.<服务>`。
- 提交步骤需用户明确授权；提交摘要用中文，提交前运行 `go vet ./...` 与 `go test ./...`。

## Review Focus

1. 规则变更后两个页面仍显示完整域名，跳转别名不被误写成固定直连域名（Task 1）。
2. 上游忽略 Range、发来重定向，或 IP 库混入非公网地址时，不扩大 Web 测速流量或触达范围（Task 2）。
3. 启动请求返回或浏览器断开不取消任务；显式取消和服务退出会停止网络工作，取消尚未完成时不能重启（Task 2、3）。
4. 选中第二条、旧轮次、失败条目或伪造目标时，只能应用服务端核准的那条成功测量；两标签配置冲突不覆盖（Task 3、4）。
5. XboxApp 无已验证资源、IP 筛选无候选，或仅 ICMP 不可用时，三者分别显示不可测速、空结果和缺延迟，而不是误报成功/失效（Task 1–4）。

---

### Task 1: 共享测速目录与服务域名说明

**Files:** 创建 `internal/speedtest/profiles.go`、`internal/speedtest/profiles_test.go`、`internal/webui/services.go`、`internal/webui/services_test.go`；修改 `internal/cli/speedtest.go:19-62`，`internal/cli/run.go:104-108`，`internal/webui/static/{index.html,app.js,style.css}`。

**Interfaces:** 输出 `speedtest.Profile{ID, List, URL string}`、`speedtest.LookupProfile(id string) (Profile, bool)`，以及 `(*Server).RegisterServices()`、内部 `benchmarkProfile(service string) (speedtest.Profile, bool)`。`GET /api/v1/services` 返回 `{"services":[{"key","label","description","hosts","redirect_hosts","blocked_hosts","profile"}],"regions":["telecom",…]}`；三个域名字段总是数组，`profile` 为字符串或 `null`。地区键来自 `ipdata.RegionFilters`；服务顺序来自 `rules.Services`。

- [ ] **写红测。** `TestLookupProfile`：Akamai 的 `List == "AkamaiV2"`，其余三个 profile 的 List 与 ID 一致，4 条 URL 原样保留；`LookupProfile("XboxGlobal")` 不造新测速地址。`TestServiceCatalog`：未认证 `401`，四组顺序等于 `rules.Keys()`；每组域名数组与 `rules.ByKey(key)` 一致（空切片编码为 `[]`）；`XboxGlobal.profile == "Akamai"`、`XboxApp.profile == null`，不出现 `Akamai` 伪服务或测速 URL。浏览器测试：展开 `XboxGlobal` 可分别找到 `assets1.xboxlive.com` 与 `5.xb.delivery.microsoft.com`，第二个在「跳转别名（依配置）」下。
- [ ] **验证红测。** 运行 `go test ./internal/speedtest ./internal/webui -run 'Test(LookupProfile|ServiceCatalog)$'`；期望缺少目录接口或返回不符。
- [ ] **提取共享 profile。** 原样移动既有 URL/List 到 `LookupProfile`；CLI 改用该函数，不改 `--service`、`--apply`、输出文本或默认值。
- [ ] **接上目录。** `benchmarkProfile` 只接受 `XboxGlobal → Akamai`、`XboxCn1 → XboxCn1`、`XboxCn2 → XboxCn2`；`XboxApp` 在验证微软正式资源前返回 false，不用其它组替代。目录组合用户可读的中文用途与 `rules.Services` 域名；配置页显示可展开的说明，按映射/跳转别名/屏蔽分类，只用文本节点插入；说明内置规则与 Host.json 的边界。
- [ ] **验证绿测。** 重跑红测命令；`go test ./...`；用浏览器验证域名展开、不覆盖原来的配置表单。若授权提交，使用 `feat: 在 WebUI 展示服务组与实际域名`。

### Task 2: 可取消的限量测速

**Files:** 创建 `internal/speedtest/web_candidates.go`、`internal/speedtest/web_candidates_test.go`；修改 `internal/speedtest/{runner.go,ping.go,transport_test.go}`。

**Interfaces:** 消费 `ipdata.Load(dataDir, profile.List)` 和 `(*ipdata.List).FilterByRegion(keys ...string)`；提供 `speedtest.WebCandidates(list *ipdata.List, region string) (entries []ipdata.Entry, eligible int, err error)`、`speedtest.ErrInvalidRegion`、`(*speedtest.Runner).RunLimited(ctx context.Context, maxBytes int64) []speedtest.Result`。现有 `Runner.Run(ctx)` 和 `Ping(ip, timeout)` 签名不变。

- [ ] **写红测。** `TestWebCandidates`：30 条不重复的合格 IP 加重复项、回环、RFC1918、链路本地、CGNAT 与 IPv6，返回 `eligible==30`、`len(entries)==24`、首尾有效候选均被取到；不存在的地区键返回 `ErrInvalidRegion`；合法筛选但不命中返回空且不回退全库。`TestRunnerLimitedDownload`：本地 HTTP 200 忽略 Range 返回 3 MiB，结果 `Bytes==2<<20`；302 后重定向端点请求数是 0，原结果失败；无 ICMP 也可有正常下载结果。`TestRunnerLimitedCancellation`：并发数 1 时阻塞本地首个请求，取消后返回，剩余候选没有发出 HTTP 请求。
- [ ] **验证红测。** `go test ./internal/speedtest -run 'Test(WebCandidates|RunnerLimited)'`；期望缺少新接口或断言失败。
- [ ] **实现 `WebCandidates`。** 校验地区键后筛选；过滤非公网 IPv4（含共享、文档、测试保留网段），按标准化 IP 去重并保留首次出现。超过 24 条时从过滤后顺序中取 `i*(eligible-1)/23` 索引（`i=0..23`）；样本量和合格总量分别返回。
- [ ] **实现 `RunLimited`。** 保持普通 `Run` 的 CLI 下载策略；限量入口不跟随重定向，用 `io.LimitReader` 限制响应读取，实际读到 0 字节的条目不可应用。取消后不调度剩余候选，拨号/读取及 ICMP 等待响应任务上下文；保留 `Ping` 兼容入口。测试服务注入在测试代码中，不允许用户提交探测地址。
- [ ] **验证绿测。** `go test -race ./internal/speedtest`，包括既有固定 IP 和速度计算测试。若授权提交，使用 `feat: 为 Web 测速限制候选和下载流量`。

### Task 3: 后台测速 API 与选定结果应用

**Files:** 创建 `internal/webui/speedtest_jobs.go`、`internal/webui/speedtest.go`、`internal/webui/speedtest_test.go`；修改 `internal/cli/run.go:104-108`。

**Interfaces:** 消费 Tasks 1–2 的目录及限量测速，以及 `(*app.App).ReadMappingConfig() (app.MappingConfig, string, error)`、`(*app.App).UpdateMappingConfig(app.MappingConfig, string) (string, error)`。提供 `(*Server).RegisterSpeedtests(ctx context.Context, dataDir string)`；测试注入本地候选加载和测量函数至内部 `newSpeedtestJobs`，生产使用 `ipdata.Load` 和 `Runner.RunLimited`。路由在开始监听前注册，`ctx` 取 `runWithWeb` 内的共享取消上下文。每次启动读取当前库文件（目录取启动配置）。

| 请求 | 行为 |
| --- | --- |
| `POST /api/v1/speedtests` | JSON `{"service":"XboxGlobal","region":""}`，成功 `202` 返回 `{job}`；`409 job_busy`（包含取消中），`422 no_candidates`，`422 benchmark_unavailable`（XboxApp），`400 invalid_request`（未知服务/地区/字段）。 |
| `GET /api/v1/speedtests/current` | `{job:null}` 或 `{job:{id,service,state,sampled,eligible,results}}`；`state` 为 `running`、`cancelling`、`completed`、`cancelled` 或 `failed`。结果 ID 从 1 开始，包括 `id,ip,location,speed_mibps,rtt_ms,ttl,bytes,error`，未测得的 RTT/TTL 用 `null`，`error` 为简短错误码或 `null`。 |
| `DELETE /api/v1/speedtests/{id}` | 最近运行轮次请求取消返回 `202`；未知/被替换轮次 `404 job_not_found`，已结束 `409 job_not_running`。 |
| `POST /api/v1/speedtests/{id}/apply` | JSON `{"result_id":2}` 和强 `If-Match`；成功 `204` 带新 `ETag`。旧轮次 `404 job_not_found`；不可用结果 `422 result_unusable`；缺版本 `428 missing_revision`；版本变化 `409 config_conflict`；配置或快照不可用 `503 config_unavailable`。 |

- [ ] **写红测。** `TestSpeedtestJobLifecycle`：启动返回 202 后关闭原请求上下文仍能读取 running；重复开始 409，取消至 worker 退出前仍 409；父上下文取消会停止 worker；最近结果被新任务替换后旧 ID 404。`TestSpeedtestAccess`：无 Bearer 时 401，错 Origin 写请求 403；传 `ip` / `url` / `target`、未知地区、超 2 KiB 的 JSON 均拒绝；XboxApp `422 benchmark_unavailable`，合法无候选 `422 no_candidates`，这些情况均未发起探测。`TestApplySelectedSpeedtestResult`：两个成功结果 `192.0.2.40`、`192.0.2.41`，为 XboxGlobal 应用结果 2 只写 `service_ips.XboxGlobal=192.0.2.41`；原 `akamai_cdn_ip` 和 XboxApp 不变。失败、取消、伪造序号不写磁盘；另一标签先写配置后，旧 `ETag` 返回 409 且磁盘/快照不变。
- [ ] **验证红测。** `go test ./internal/webui -run 'Test(Speedtest|ApplySelectedSpeedtest)'`；期望路由或状态未实现。
- [ ] **实现任务与 HTTP 边界。** 写请求沿用精确单一 Origin；JSON 用 `http.MaxBytesReader` 限 2 KiB 和既有 `readJSONObject` 严格校验。一次只有一轮含准备阶段；作业使用进程上下文衍生的 45 秒期限，取消后等 worker 实际退出再释放名额。对 `Runner` 传 4 并发、6 秒、Range 2 MiB 与硬上限 2 MiB；完成前不发布结果，超时/取消不允许应用。状态读取按锁返回快照，不持锁测速或刷写配置；结果数组按成功优先、速率降序并使用稳定 ID。不得回传原始错误中的路径或 URL。
- [ ] **实现选定结果应用。** 锁内根据当前任务和结果 ID 验证并提取成功的 IP 与目标服务；然后读取当前映射及版本，只改该服务 IP，交现有 `UpdateMappingConfig(next, expectedRevision)` 预建、复查版本并保存。不要调用无版本保护的 `ApplyServiceIP`；不改共享 Akamai 字段。
- [ ] **验证绿测。** `go test -race ./internal/webui ./internal/app ./internal/cli`。若授权提交，使用 `feat: 增加 Web 测速任务与单结果热应用`。

### Task 4: 测速页与场景验收

**Files:** 修改 `internal/webui/static/{index.html,app.js,style.css}`、`README.md` 与 `deploy/README.md`；浏览器验收脚本可放临时目录，不引入构建依赖。

**Interfaces:** 消费 `GET /api/v1/services`、Task 3 四个测速路由和既有 `GET /api/v1/settings` 的 `ETag`；复用 `app.js` 的 `api`、`showPage`、`signOut` 登录与导航生命周期。

- [ ] **写并运行红测。** 使用本地受控任务结果和实际浏览器运行 `SpeedtestChooseSecondResult`：登录后可展开所有四组真实域名；选 XboxGlobal 后显示 Akamai 来源，启动返回 running 并随后显示两条有效及一条失败；第二行可按键盘选用并确认 `XboxGlobal / 旧 IP → 192.0.2.41`，失败行没有可用按钮；应用后 GET 配置只改此目标。`SpeedtestConflictKeepsDraft`：从另一标签更新后，旧确认返回 409，未保存输入不被覆盖。未实现时应找不到测速入口。
- [ ] **实现页面。** 增加「测速」导航与服务/地区选择；复用域名说明；显示抽测数/候选总数、运行中/取消中/已结束等状态。每秒读取已开始的任务状态，导航离开或退出即停浏览器轮询，明确按钮才启动/取消；在返回的行中选择任一可用结果。点「应用」先获取当前设置及版本、对照显示并确认；成功提示目标服务和 IP，旧配置表单标为需重新读取但不替换未保存输入；冲突不自动重试。显示 XboxApp 暂不可测速，ICMP 未测得时显示 `—`。
- [ ] **验证绿测。** 重跑两条浏览器验收；补查窄屏、键盘操作、页面刷新后恢复最近结果、取消后不可应用、切换页/退出不再轮询。真实 Go 集成用回环 DNS 高端口验证设置后 `assets1.xboxlive.com` 回答为选定 IP，选用的测试 HTTP 流量全部来自本地 fixture。
- [ ] **更新使用说明。** 写明服务器端测速、样本/流量上限、下一轮替换旧结果、ICMP 权限降级、XboxApp 地址限制与应用不会改共享 Akamai 字段；不改默认 systemd unit。
- [ ] **发布前验证。** `go vet ./...`、`go test ./...`、`go test -race ./internal/speedtest ./internal/webui ./internal/app ./internal/cli`、`go test ./internal/app -run '^TestEndToEndHighPorts$' -count=1`，再分别 `CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build ./...` 和 `GOARCH=arm64` 同命令；期望全部通过。若授权提交，使用 `feat: 在 WebUI 提供按服务测速和选用结果`。
