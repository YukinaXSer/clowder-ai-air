# Clowder AI v2 — 极简核心架构设计

> 孤儿分支 `v2` 从零重写，目标是用极少、极深的模块实现多 Agent 协作的最小核心闭环：多 Agent CLI 调度、对话/Thread、`@mention` 与 A2A 接力、持久身份与极简记忆、参考小黑笔记风格的清爽 React Web UI。

---

## 1. 问题与重写动机

老仓 `main`（保留作只读黑盒参考）在长期演化后仅 `src/` 即膨胀至 9,000+ 文件、36 个后端 domain，存在三处结构性病灶：
1. **多头状态与双存储**：Redis + SQLite + JSON 目录 + 内存表 + Socket.IO 房间并存，状态漂移后叠出大量清理与补偿补丁。
2. **浅模块与长调用链**：一次发言要穿过路由、排队、锁槽、CLI 进程、回调接口与 WS 广播等十余个文件。
3. **过度基础设施**：本地单机多 Agent 工作台被迫依赖 Redis 与双工 Socket.IO 协议。

v2 放弃全部历史包袱：单机 **Go + 纯 Go SQLite（WAL）** 后端、**React + 原生语义 CSS Token** 前端、**REST + SSE** 单一通信模型，最终可编译为单二进制（内置前端静态资源）。

---

## 2. 调用方视角（规格）

### 终端启动与单机使用
```bash
# 开发模式（Go 后端 :3030 + Vite 前端 :5173 代理）
make dev

# 生产单二进制（内嵌 web/dist）
make build && ./bin/clowder --addr :3030 --data ~/.clowder/clowder.db
```

### HTTP 与流式接口（唯一外部契约）
- **Agent（猫）管理**：`GET/POST /api/v1/agents`、`PATCH/DELETE /api/v1/agents/{id}`
- **对话（Thread）**：`GET/POST /api/v1/threads`、`PATCH/DELETE /api/v1/threads/{id}`
- **消息与路由**：
  - `GET /api/v1/threads/{id}/messages` — 拉取完整时间线（含活跃流状态与已落盘块）
  - `POST /api/v1/threads/{id}/messages` — 发送用户消息（返回已落盘消息与目标 Agent 路由预览）
  - `POST /api/v1/threads/{id}/cancel` — 取消指定 Agent 或整帖运行中任务
- **实时事件流（SSE）**：`GET /api/v1/threads/{id}/events` — 单向推送 `message_created`、`delta`、`tool_event`、`message_done`、`a2a_handoff`、`agent_status`、`error`
- **极简记忆**：`GET/PUT/DELETE /api/v1/memories?scope=global|agent:<id>|thread:<id>`
- **工作目录校验**：`GET /api/v1/fs/dirs?path=...` — 供新建对话挑选本机目录

### Go 内部调用（引擎边界）
```go
// 唯一入口：发一条用户消息，异步触发路由、CLI 执行、SSE 推送与 A2A 接力
res, err := eng.PostUserMessage(ctx, engine.PostInput{
    ThreadID: threadID,
    Content:  "@claude 帮我看下这个接口，写完叫 @codex 审一下",
})

// 取消整帖或单个 Agent
eng.Cancel(threadID, agentID)
```

---

## 3. 架构形状

### 目录与模块边界（4 个深模块，`internal/` 禁止外部导入）

```text
cmd/clowder/main.go          # 单一入口：参数解析、初始化 Store/Runtime/Engine/Server
internal/
  store/                     # 唯一 SQLite 读写层（WAL + 纯 Go modernc.org/sqlite，6 张表）
  runtime/                   # 统一 CLI 执行器（claude / codex / gemini + mock）与进程生命周期
  engine/                    # 编排状态机：@mention 路由、槽位并发、上下文拼装、A2A 防环、SSE Broker
  server/                    # Go net/http (1.22+ 路由) REST + SSE + embed 静态资源托管
web/                         # React 19 + Vite + TypeScript + 小黑笔记语义 CSS Token（零重型 UI 库）
```

追一条完整数据流不超过 3 个核心模块：
`server (边界校验) → engine (路由/上下文/A2A/SSE) → store (持久化) + runtime (子进程 NDJSON)`。

### 核心数据模型（SQLite 唯一事实源，5 张主表）

| 表 | 职责 | 关键字段 |
|---|---|---|
| `agents` | 持久身份与运行时绑定 | `id, name, display_name, color, adapter(claude\|codex\|gemini), model, role, persona, restrictions_json, aliases_json, available` |
| `threads` | 工作区对话 | `id, title, project_path, preferred_agent_ids_json, pinned, created_at, updated_at` |
| `messages` | 不可变时间线 + 因果链 | `id, thread_id, seq, sender_type(user\|agent\|system), agent_id, content, thinking, tool_events_json, status(streaming\|complete\|error\|interrupted), trigger_message_id, a2a_depth, usage_json, created_at` |
| `agent_sessions` | 跨轮 CLI 续传 + 跨猫水位线 | `(thread_id, agent_id) PK, cli_session_id, last_seen_seq, updated_at` |
| `memories` | 统一三作用域 KV 记忆 | `(scope, key) PK, content, updated_by, updated_at`（`scope`: `global` / `agent:<id>` / `thread:<id>`） |

### 关键设计决策

1. **按 `(thread_id, agent_id)` 槽位调度**：同一 Thread 内**不同 Agent 可并行**（如 `#ideate` 或多 `@mention`），**同一 Agent 串行排队**（FIFO 内存队列，深度上限 5）。重启时将残留 `streaming` 消息一次性标为 `interrupted`，彻底消灭僵死锁与清理守护进程。
2. **跨猫增量上下文水位线（`last_seen_seq`）**：每个 CLI 只记得自己的会话。每次唤醒某只猫时，引擎只把 `seq > last_seen_seq` 且非该猫自己发出的消息打包为 `[对话历史]` 喂入（首次或无 `cli_session_id` 时按 token 上限取近期全量），成功后推进 `last_seen_seq`。
3. **严格 A2A 规则与防环硬闸**（沿用经实战验证的黑盒规则）：
   - 仅在 Agent 回复结束后，剥离代码块，严格匹配**行首** `@mention`（忽略正文行内提及与自提及）。
   - 单条消息最多扇出 **2** 个 A2A 目标；因果深度上限 **12**（`a2a_depth` 落盘，重启不丢）。
   - **Ping-Pong 断路器**：连续 `(A ↔ B)` 往返若未执行实质工具且回复 ≤ 200 字，第 2 次注入提醒，第 4 次硬截断并广播系统提示；新用户消息重置计数。
4. **CLI 协议全封闭在 `internal/runtime`**：
   - `Runner` 仅暴露 `Run(ctx, RunRequest) (<-chan Event, error)`，统一吐出 `SessionInit / TextDelta / ThinkingDelta / ToolUse / ToolResult / Usage / Error / Done`。
   - 全部 Prompt 走 **stdin** 传递（防 `ENAMETOOLONG` 与进程参数泄露）；取消时按 `SIGTERM → 3s → SIGKILL` 清理进程组。
   - **Claude**：`claude -p --output-format stream-json --include-partial-messages --verbose --permission-mode bypassPermissions [--resume <id>] --system-prompt-file <tmp>`（清 `CLAUDECODE` / `CLAUDE_CODE_ENTRYPOINT`）。
   - **Codex**：`codex exec [resume <id>] --json --config developer_instructions=... -- -`。
   - **Gemini**：支持标准 `gemini --acp` 或流式 CLI 扩展点（统一实现 `Runner` 接口）。
5. **REST 写 + SSE 读（取代 Socket.IO）**：下行事件统一走浏览器原生 `EventSource`；断线重连后拉一次 `GET /api/v1/threads/{id}/messages` 即与实时流无缝对齐，零双工状态同步代码。
6. **前端视觉与交互参考小黑笔记**：
   - 沿用小黑笔记语义 Token（白纸 `#ffffff`、暖灰侧栏 `#f4f4f1`、墨色 `#37352f`、极细分割线 `rgba(55,53,47,0.09)`、主蓝 `#2383e2`、Noto Sans SC + 暗色模式），无 Tailwind、无多层嵌套重卡片。
   - 两栏安静布局（左侧按工作区聚合的对话列表 + 底部成员入口；右侧 44px 顶栏 + 760px 居中消息流 + 带 `@mention` 补全与路由预览的输入框；记忆与成员编辑采用轻量右侧抽屉/独立视图）。

---

## 4. 方案对比与选择过程

| 维度 | 方案 A（选定）：SQLite 单账本 + 内存按帖槽位 + REST/SSE | 方案 B（淘汰）：持久化 Jobs 队列 + Worker 池 + 双向 WS Hub |
|---|---|---|
| 状态源 | 持久化在 SQLite，活进程状态只在内存引擎；启动时一次归位 `interrupted` | `jobs` 表与 OS 子进程双头维护状态，崩溃必现僵死槽位，被迫增加 reaper |
| 调用链长度 | `server → engine → store/runtime`（≤ 3 层） | `ws/rest → dispatcher → job_table → worker_pool → ws_hub`（5–6 层） |
| 通信模型 | 写一律 REST，推一律 SSE（一件事一种做法） | REST 与 WS RPC 并存，易退化为双入口 |
| 红线筛查 | 无浅模块、无多头写、无纯转发层 | 踩「多头写状态」「按执行顺序拆分」「一件事两种做法」红线 |

**从方案 B 借用的好点子**：消息单调递增 `seq` 机制。落盘在 `messages.seq` 后，既支撑前端断线重拉对齐，又直接服务于每个 Agent 的跨猫增量上下文水位线（`last_seen_seq`），一石二鸟。

---

## 5. 接受的代价

- **我们接受**“进程重启时不自动恢复中断中的 CLI 子进程（标为 `interrupted`）”，**换来**零僵死锁、零持久化任务队列与零 reaper 复杂度。
- **我们接受**“第一版用纯 Go `modernc.org/sqlite` 替代 CGO SQLite”，**换来**零 C 编译器依赖与跨平台单二进制构建能力。
- **我们接受**“第一版不做向量检索/复杂知识图谱，只做三作用域 KV 记忆”，**换来**极低的存储与调试成本，且未来随时可在 `internal/store` 内透明升级 FTS5。
- **我们接受**“第一版砍掉桌面端、IM 网关、投票/游戏化等 30+ 周边域”，**换来**几天内跑通并打磨透真正高频自用的多 Agent 协作闭环。

---

## 6. 刻意不做什么（v2 边界）

- 不兼容 `main` 分支旧库、旧配置与 Redis。
- 不内置 Tauri 桌面外壳、飞书/Telegram 网关、GitHub 定时任务、游戏化成长/故事/视频工作室。
- 不在第一版引入用户多租户鉴权（默认绑定 `127.0.0.1` 本地单人工作台）。

---

## 7. 待定问题与后续演进

1. Gemini 侧是否主要走本机 `gemini --acp` 还是同时需要接入 `agy` 原生流式 CLI？
2. 默认预置哪几只猫作为开箱模板（如 `claude` 主程 + `codex` 审校 + `gemini` 设计）？
3. 后续是否需要给 Agent 暴露一个极简本地 MCP Server（读写 `memories` 与查群聊上下文）？

---

## 8. 交付里程碑

- **M0（当前）**：孤儿分支 `v2` + 本设计稿 + 可编译/可测试/可运行的 Go + React 最小骨架（含完整 SQLite 存储、路由/A2A 引擎、CLI Runner、REST+SSE 与小黑笔记风 UI）。
- **M1**：接通真实本机 `claude` / `codex` CLI 端到端实测（含 `--resume`、工具调用折叠显示、取消中断、A2A 双猫接力）。
- **M2**：打磨 React 交互体验（Markdown/代码高亮、多行 `@mention` 键盘导航、记忆面板与成员编辑体验、工作目录选择器）。
