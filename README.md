# Clowder AI v2

极简重写的本地多 Agent 协作工作台：**Go + SQLite（WAL）** 单机后端 + **React 19** 清爽前端（参考小黑笔记设计体系）。

## 核心能力

- **多 Agent CLI 运行时**：统一抽象 `claude`、`codex`、`gemini`（及离线 `mock`）CLI 的流式调用、会话续传（`--resume`）与进程组中断。
- **对话 / Thread & 实时流**：单调消息序列 + 原生 SSE 事件流，无 Redis、无 Socket.IO。
- **`@mention` & A2A 接力**：支持 `@成员`、`@all`、`@thread`、`#ideate`（并行）/ `#execute`（串行）与严格行首 `@` A2A 接力，内置深度上限与 ping-pong 断路器。
- **持久身份与极简记忆**：每只猫独立人设/约束/别名，跨猫增量上下文水位线（`last_seen_seq`）与三作用域 KV 记忆（`global` / `agent:<id>` / `thread:<id>`）。

## 快速启动

```bash
# 运行全部后端测试
make test

# 编译前端并打进单一 Go 二进制
make build
./bin/clowder --addr 127.0.0.1:3030
```

开发联调（前后端热重载）：

```bash
# 终端 1：Go 后端 (:3030)
make run

# 终端 2：Vite 前端 (:5173 -> 代理 /api 到 :3030)
cd web && pnpm install && pnpm dev
```

架构设计与方案选型见 [DESIGN.md](DESIGN.md)。
