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

### 自动带入共同记忆（可选）

成员可以创建 `context(content, keywords)` 视图，只发布适合所有项目、成员及其模型看到的资料。猫咖不会创建这个视图，也不会读取同名表。以下示例用于空白共享库，已有资料时可以直接从现有表建立视图。

```sh
./bin/clowder db - <<'SQL'
CREATE TABLE shared_notes(id INTEGER PRIMARY KEY, content TEXT NOT NULL, keywords TEXT);
INSERT INTO shared_notes(content, keywords) VALUES
  ('用户偏好中文，先给结论。', NULL),
  ('界面采用浅色纸面，避免粗描边。', '前端、UI、侧边栏');
CREATE VIEW context AS SELECT content, keywords FROM shared_notes ORDER BY id;
SELECT * FROM context;
SQL
```

- `keywords` 为 NULL、空串或纯空白时，每轮带入该条资料。其余条目按英文逗号、中文逗号、顿号或换行分词。任一词出现在当前消息或交接目标中即可匹配，忽略大小写。比如「调整侧边栏」会带入两条，「继续」只带入第一条。
- 新会话、续聊和实时插话都重新读取视图。只检查前 512 行，每列最多 512 个字符。常驻和匹配资料各有 1024 个字符的额度（含引用格式），放不下的整条跳过。可在视图中优先排列重要条目。查询超时（150 毫秒）或视图无效时跳过本次读取。
- 用 `./bin/clowder db 'SELECT * FROM context'` 检查发布内容。修改或删除源记录可更新资料。`./bin/clowder db 'DROP VIEW context'` 停止后续注入并保留源表。已送入 CLI 会话的内容可能仍在历史中。
