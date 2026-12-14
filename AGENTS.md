# Clowder AI（v2）开发入口

- 本仓当前主开发分支为孤儿分支 `v2`（原 `main` 保留作只读黑盒参考）。
- 唯一工作台位于小黑笔记项目 **Clowder AI（猫咖 v2）**（项目页 `f44910ac-f1a2-46a5-88ee-3b7c510a156d`，工作台数据库 `28b1fb18-b3ea-49f0-a8d7-a525c5ecc6da`），遵循 `liu-workflow` 单线推进。
- 架构终态设计见 [DESIGN.md](DESIGN.md)。运行测试：`make test`（`go test -race ./...`）；单二进制构建：`make build`。

## 架构决策与红线

### 001：纯 Go + SQLite（WAL）单机架构，REST 写 + SSE 推
v2 彻底放弃老仓的 Node/TS 多服务、Redis 与 Socket.IO，以纯 Go（`modernc.org/sqlite` 零 CGO）单二进制内嵌 React 19 前端运行；所有写操作统一走 REST，实时推送统一走原生 SSE。
- **曾考虑的方案**：持久化 Jobs 队列表 + Worker 池 + 双向 WebSocket Hub。因状态双头写易产生僵死槽位（重演老仓 60 文件 `ball-custody` 清理债）而否决。
- **影响与约束**：进程重启时将残留 `streaming` 消息一次性标为 `interrupted`，不引入外部进程守护或 Redis 租约；严禁为同一写操作同时暴露 REST 与 WS 两套入口。

### 002：人 1 秒能懂的「布局 A · 三栏左聊右看」与多项目 M:N 话题
放弃外星仪表盘与「球权」黑话，交互回归「项目（M:N 多仓可挂）+ 话题（平等多主体对话）+ 待我回复（跨项目红点）」三概念；界面采用布局 A 三栏工作台（左按项目分组与待我回复、中安静对话含折叠步骤与拍板卡、右常驻文件面板：目录树与路径引用），视觉遵循小黑笔记浅色纸面、无粗描边、无斑马纹、Noto Sans SC。
- **曾考虑的方案**：平行现实树、跨项目活拓扑地图、塔台多轨雷达、活约束稳态场及两栏按需滑出（B）/紧迫度平铺（C）。因前四者人类理解成本过高、B/C 综合不如 A 直观而选定布局 A。
- **影响与约束**：话题仅暴露 4 个人话状态（`干活中` / `等你回复` / `出错了` / `已完成`）；严禁引入中心化「主责包工头 Agent」替代平等多主体协作。

### 003：两层统一触发链（显式动作协议 + Decision API）
彻底将「给人看的话」与「系统控制触发」解耦，废除老仓正则猜行首 `@` 与 60 文件投影栈：Layer 1 优先执行人类显式 `@`/拍板卡与 Agent 显式工具动作（`handoff` / `ask_human` / `parallel` / `done`，未调默认 `done` 收口）；未命中时走 Layer 2 Decision API 根据聊天记录与成员画像输出强类型路由与置信度，经 Fail-Closed 闸门拉起 Agent。
- **曾考虑的方案**：基于 `diff_hash` 代码指纹的自动审校触发器（原路线 2）。因首版偏重且必要性待日用验证，移出首版列为后续备选。
- **影响与约束**：单轮人类发言默认设 6 步自动接力硬预算，超步或任意 Agent 异常必须立刻停止并标为 `出错了` / 冒泡到「待我回复」，严禁静默假死或无上限自动重试。

### 004：CLI 协议全封闭在 `internal/runtime`，支持双向运行中 `Steer`
所有 Agent CLI（`claude` / `codex` / `gemini` / `mock`）统一藏在 `Runner.Run(ctx, req) (RunHandle, error)` 背后（`RunHandle` 仅暴露 `Events()` 与 `Steer(ctx, text)`），Prompt 经 stdin / JSON-RPC 传递，取消按进程组 `SIGTERM → 3s → SIGKILL` 清理。Claude 通过 `--input-format stream-json`、Codex 通过 `codex app-server --stdio`（`turn/steer`）原生支持运行中插话；不支持的适配器返回 `ErrSteerUnsupported`，由引擎自动降级排队。
- **影响与约束**：CLI 参数格式、双向 stream-json 与 JSON-RPC 细节不得泄漏至 `internal/engine`、`internal/server` 或前端。

### 005：话题级可选「主责」经上下文注入泛化，不硬编撮合按钮或固定工作流
允许人类在具体话题顶栏随时指定或取消该话题的主责成员（`lead_agent_id`）；系统自动将该角色与协作软规则注入所有 Agent 的 L0 上下文及 Decision API 输入（同伴平时平等讨论，出综合方案时汇交主责收口成唯一方案、可对主责方案提异议，真分歧走 `ask_human` 拍板卡）。
- **曾考虑的方案**：在前端新增「联合方案」「主猫撮合」按钮并硬编码「盲写 → 合稿 → 异议复核」三阶段状态机，或在全局成员设置页固定全局默认主责。因僵化、缺乏泛化能力且主责归属应随具体话题决定而否决。
- **影响与约束**：保持平等多主体对话底色，严禁将主责写死为唯一消息入口或硬编码多阶段审批流程。

### 006：同表 `dm` 私聊通道 + 双向 `Steer` 统一同伴实时私聊与人类中途插话
不另建独立私聊表或第二套聊天室，仅在 `messages` 表增加 `channel`（`public` / `dm`）与 `recipient_agent_id`；单二进制内置 `clowder peer send <to> "<msg>"` 子命令（通过 `runtime` 注入的本地环境变量调 `POST /api/v1/topics/{id}/dm`），零差异打通所有 CLI。目标成员运行中时优先走 `Steer` 实时注入（零阻塞死锁），不支持时降级为静默 `dm` 排队回合，空闲时唤醒静默 `dm` 回合；主对话流将连续 `dm` 消息原地折叠成安静摘要条。人类在成员干活中途发消息默认复用同一套 `Steer` 通道实时插话。
- **曾考虑的方案**：为三家 CLI 各自挂载独立 MCP Server 并在对方忙碌时起无状态只读侧槽代答。因三家 MCP 注入参数割裂且侧槽看不到主进程未落盘思路易导致「左右脑分裂」而否决。
- **影响与约束**：单轮人类发言内私聊设硬配额保险丝（默认 8 条）防后台无限扯皮；无关第三成员的上下文与 Decision API 输入均过滤他猫私聊，避免噪音泄露。
