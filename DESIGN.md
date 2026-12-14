# Clowder AI v2 — 终态架构设计

> 孤儿分支 `v2` 从零重写，面向「多 Agent × 多人 × 多项目」构建人 1 秒能懂的本地协作工作台：纯 **Go + SQLite（WAL）** 单二进制后端 + **React 19** 三栏左聊右看前端（参考小黑笔记视觉体系）。

---

## 1. 目标与边界

老仓 `main`（保留作只读黑盒参考）膨胀至 9,000+ 源码文件、36 个后端域与 60+ 文件的 `ball-custody` 外挂投影栈。v2 抛弃全部历史包袱与 Redis/Socket.IO 依赖，以极少深模块交付核心闭环：
- **核心三概念**：**项目**（M:N 多仓可挂）、**话题**（平等多主体对话，无主责包工头）、**待我回复**（跨项目红点入口）。
- **核心四状态 + 独立未读**：`空闲`（默认安静态，顶栏留白）/ `干活中` / `等你回复`（仅主动触发）/ `出错了`；普通猫回复只产生**未读消息**（阅读水位线独立于状态，看一眼即消），不误进「待我回复」。
- **刻意不做（v2 首版边界）**：不兼容 `main` 旧库与 Redis；不做桌面端外壳、IM 网关、游戏化周边域；`diff_hash` 代码指纹自动触发移作后续备选。

---

## 2. 界面布局（已定稿：布局 A · 三栏左聊右看）

- **左栏（暖灰底 `#f4f4f1`）**：顶置跨项目 `待我回复` 红点筛选 + 按项目/跨项目分组的话题列表（每行显示状态点与一句人话状态）+ 底部在线成员标签。
- **中栏（白纸主岛 `#ffffff`）**：46px 顶栏（左侧 `工作目录 / 话题标题` 面包屑与原地重命名、点击目录前缀弹窗管理参考仓 + 右侧可选 `主责` 切换胶囊 + 非空闲状态胶囊（`等你回复`/`出错了` 可一键标记已知晓）+ 文件面板开关）+ 安静对话流（工具步骤与同伴私聊原地折叠成一行、支持主动 `@你` 提示与透明路由说明）+ 底部输入框（快速 `@` 点名、成员干活中自动切换为实时插话）。
- **可选「主责」上下文注入（ADR 005）**：不在界面新增硬编撮合按钮或固定阶段状态机；人类设置主责后，系统自动将角色与协作规则注入所有成员的 L0 上下文及 Decision API 输入，使团队在方案设计、多成员协同等场景下自然收敛为唯一方案并保留同伴异议权。
- **右栏（可折叠「文件」面板）**：展示主工作目录（`主 · cwd`）与附挂参考目录的本地文件树，支持一键引用文件/目录路径到输入框，底部可随时附挂或卸载参考目录。
- **视觉基线**：浅色纸面默认、无卡片粗描边、无左侧高亮竖条、无斑马纹、Noto Sans SC Variable。

---

## 3. 两层统一触发内核（`DecideNext`）

彻底分离「给人看的话」与「给系统执行的控制指令」，所有事件（人类发言 / 拍板 / Agent 结束一轮）经过单一优先级管道，命中即止：

1. **Layer 1 · 显式指令层（最高优先，0 延迟）**：
   - 人类显式 `@成员` 或点击系统保险丝快捷卡；
   - Agent 末尾显式协作动作：`handoff(to, goal)`、`parallel(tasks, then)`、`done`（未调任何动作默认 `done` 安静落回 `空闲` + 人类未读，零客套 ping-pong）；
   - Agent 真正需要人类拍板、选型或补充关键信息时，调用内置命令 `"$CLOWDER_BIN" ping "<简短原因>"` 主动 `@` 人类，将话题置顶进「待我回复」（看一眼不消，回复或点已知晓才消）。
2. **Layer 2 · Decision API 语义路由层（智能补位）**：
   - 未命中 Layer 1 时，调用可插拔 `Decider.Decide(ctx, input)`（兼容专用 Decision API / OpenAI-compatible 快速结构化输出端点，支持配置 `Base URL / API Key / Model`）；
   - 输入最近聊天记录、关联项目与成员职责画像，输出 `{ action: "wake"|"stop", targets, mode, confidence, reason }`；
   - **Fail-Closed 置信度闸门**：仅当 `confidence >= 阈值` 时拉起目标 Agent 并在流中记录透明路由原因；低置信度或未配置时安静落为 `空闲`。
3. **运行中实时插话（`Steer`）与同伴私聊（`dm` 通道）**：
   - `internal/runtime` 的 `RunHandle` 暴露 `Steer(ctx, text)`：Claude 通过双向 `stream-json`、Codex 通过 `codex app-server --stdio`（`turn/steer`）原生支持运行中途注入消息，不支持的适配器自动降级为轮末排队；
   - 人类在成员干活中途发消息优先走 `Steer` 实时纠偏；
   - 并行成员可通过内置 `clowder peer send <to> "<msg>"` 在同表 `dm` 通道私聊对齐细节（忙时实时 `Steer`、闲时静默 `dm` 回合、前端主对话流原地折叠成一行），单轮设 8 条私聊保险丝防烧 token。
4. **全局统一保险丝**：
   - 每次人类发言重置 **自动接力预算（默认 6 步）**，归零自动停下请人确认是否继续；
   - 任意 Agent 进程崩溃或超时立刻释放槽位，话题标 `出错了` 冒泡进入「待我回复」；
   - 同 `(topic_id, agent_id)` 槽位串行排队，不同 Agent 并行执行。

---

## 4. 模块划分与数据模型

```text
cmd/clowder/main.go          # 单一入口：参数解析、初始化与优雅停机
internal/
  store/                     # 唯一 SQLite 读写层（WAL + 纯 Go modernc.org/sqlite）
  runtime/                   # 统一 CLI Runner（claude / codex / gemini / mock）与进程组中断
  engine/                    # 编排状态机：Layer 1 显式动作 + Layer 2 Decider + 槽位队列 + SSE Broker
  server/                    # Go net/http REST + SSE + go:embed 前端静态资源
web/                         # React 19 + Vite + TypeScript + 原生语义 CSS Token
```

同一实例的所有可信成员共享 `<data>.commons/workspace.db`。本机 `clowder db` 直接操作该文件。共享库初始为空，成员自行维护表结构。引擎不向共享库写入聊天。成员可通过 `context(content, keywords)` 视图显式发布资料。引擎在每轮调用和实时插话前只读该视图，附上常驻资料和与当前消息或交接目标匹配的资料。读取失败时保留原输入。参考资料不写入消息记录，也不传给 Decision API。

业务 SQLite 核心表：`agents`、`topics`（及 `topic_projects` M:N 关联）、`messages`（单调 `seq` + `channel`（`public`/`dm`）+ `recipient_agent_id` + 折叠步骤 + 拍板卡 + 路由追踪）、`agent_sessions`（`cli_session_id` + 跨成员增量上下文水位线 `last_seen_seq`）、`settings`。

---

## 5. 推进与协作真源

- 事项推进唯一真源：小黑笔记项目 **Clowder AI（猫咖 v2）** → `工作台`（首个主线条目 `001`）。
- 架构决策与红线：仓库 [AGENTS.md](AGENTS.md)（ADR 001–007）。
