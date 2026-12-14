# Clowder AI v2

极简重写的本地多 Agent 协作工作台：**Go + SQLite（WAL）** 单机后端 + **React 19** 清爽前端（参考小黑笔记设计体系）。

## 核心能力

- **多 Agent CLI 运行时**：统一抽象 `claude`、`codex`、`gemini`（及离线 `mock`）CLI 的流式调用、会话续传（`--resume`）与进程组中断。
- **对话 / Thread & 实时流**：单调消息序列 + 原生 SSE 事件流，无 Redis、无 Socket.IO。
- **`@mention` & A2A 接力**：支持 `@成员`、`@all`、`@thread`、`#ideate`（并行）/ `#execute`（串行）与严格行首 `@` A2A 接力，内置深度上限与 ping-pong 断路器。
- **共享协作空间**：同一实例的成员可跨项目、跨话题使用独立的 SQLite 库，自主建表和查阅成果。话题上下文仍按成员增量传递。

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

## 共享协作空间

同一猫咖实例的所有成员都能读写整个共享库。首次使用时库里没有表。猫咖不自动收录聊天、私聊或查询结果。只在互相信任的成员和项目之间共用，不要存放凭证、私聊或敏感信息。

```sh
./bin/clowder db 'SELECT name, sql FROM sqlite_schema'
./bin/clowder db - <<'SQL'
CREATE TABLE IF NOT EXISTS notes(body TEXT);
INSERT INTO notes VALUES ('测试结果见项目目录下的 report.txt');
SELECT * FROM notes;
SQL
./bin/clowder db --snapshot
```

- Agent 在任意项目目录使用 `"$CLOWDER_BIN" db 'SQL'`。手动运行时，如服务指定了 `--data`，请给 `db` 传入相同的业务库路径，例如 `./bin/clowder db --data /tmp/cafe.db 'SELECT 1'`。
- 每次调用在一个事务里执行，失败时回滚。无需自行开启或提交事务。命令禁止挂接其他数据库。查询以 JSON 数组逐行输出，首行是列名。多条语句建议把唯一的查询放在最后。以退出码确认提交成功。
- 默认文件为 `~/.clowder-v2/clowder.db.commons/workspace.db`。每天首次对非空库执行 SQL 前，猫咖在同目录按星期轮换快照，最多保留七份。手动快照单独保存，命令输出完整路径。
- 恢复时先停止该实例和所有共享库读写进程。将原 `workspace.db` 连同现有的 `-wal`、`-shm` 文件移到备份目录，再把所选快照复制为 `workspace.db`。用 `clowder db 'PRAGMA integrity_check'` 检查并核对数据后再启动。
