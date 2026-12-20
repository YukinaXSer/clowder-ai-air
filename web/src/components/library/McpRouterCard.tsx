import { ChevronRight, Plus, Router } from "lucide-react";
import {
  api,
  type LibraryDiscoveredMCP,
  type LibraryMCPServer,
} from "../../lib/api";
import { useI18n } from "../../lib/i18n";
import { AgentBrandIcon, type TargetGroup } from "../LibraryAgentIcons";
import type { RunLibraryMutation } from "./helpers";

interface McpRouterCardProps {
  routerEnabled: boolean;
  routedServers: LibraryMCPServer[];
  directServers: LibraryMCPServer[];
  cachedRoutedTools: number;
  onDemandGroupCount: number;
  mcpTargetGroups: TargetGroup[];
  routerAgents: Record<string, string>;
  nativeLazy: Record<string, boolean>;
  busy: boolean;
  onOpenSubpage: () => void;
  onCloseSubpage: () => void;
  runMutation: RunLibraryMutation;
}

function McpRouterAgentControls({
  mcpTargetGroups,
  routerAgents,
  nativeLazy,
  onOpenSubpage,
}: Pick<McpRouterCardProps, "mcpTargetGroups" | "routerAgents" | "nativeLazy" | "onOpenSubpage">) {
  const { L } = useI18n();
  return (
    <>
      <div
        className="lib-router-dots"
        title={L("点亮图标为走聚合路由的端，灰显为全部直连", "Lit icons use MCP Router; dimmed icons stay direct")}
      >
        {mcpTargetGroups.map((g) => {
          const agMode = routerAgents[g.primary.id] ?? (nativeLazy[g.primary.id] ? "passthrough" : "ondemand");
          return (
            <span
              key={g.key}
              className={`lib-router-dot${agMode === "direct" ? " is-direct" : ""}`}
              title={`${g.label}: ${agMode}`}
            >
              <AgentBrandIcon
                id={g.primary.id}
                name={g.primary.name}
                iconUrl={g.primary.iconUrl}
                size={14}
              />
            </span>
          );
        })}
      </div>
      <button type="button" className="btn btn-sm" onClick={onOpenSubpage}>
        <span>{L("按端配置", "Per-agent")}</span>
        <ChevronRight size={13} />
      </button>
    </>
  );
}

export function McpRouterCard({
  routerEnabled,
  routedServers,
  directServers,
  cachedRoutedTools,
  onDemandGroupCount,
  mcpTargetGroups,
  routerAgents,
  nativeLazy,
  busy,
  onOpenSubpage,
  onCloseSubpage,
  runMutation,
}: McpRouterCardProps) {
  const { L } = useI18n();
  return (
    <div className="lib-card">
      <div className="lib-router-row">
        <span className={`lib-glyph${routerEnabled ? " is-router-on" : ""}`}>
          <Router size={14} />
        </span>
        <div className="lib-who">
          <div className="lib-name-line">
            <span className="lib-name">{L("MCP 聚合路由", "MCP Router")}</span>
            {routerEnabled ? (
              <span className="lib-tag is-green">
                {cachedRoutedTools > 0
                  ? L(
                      `已收拢 ${routedServers.length} 服务 · ${cachedRoutedTools} 工具`,
                      `${routedServers.length} routed · ${cachedRoutedTools} tools`,
                    )
                  : L(`已收拢 ${routedServers.length} 服务`, `${routedServers.length} routed`)}
              </span>
            ) : (
              <span className="lib-tag">{L("已关闭 · 全员直连", "Off · All direct")}</span>
            )}
          </div>
          <div className="lib-sub">
            {routerEnabled
              ? L(
                  `共享进程池按需拉起；${onDemandGroupCount} 个端按需检索（find_tools），${directServers.length} 个服务保持直连`,
                  `Shared process pool on demand; ${onDemandGroupCount} agent(s) search via find_tools, ${directServers.length} server(s) kept direct`,
                )
              : L(
                  "开启后将多个 MCP 收进单入口并支持按需检索，避免无懒加载端上下文膨胀",
                  "Collapse multiple MCP servers behind one router with on-demand tool search to save context",
                )}
          </div>
        </div>
        <div className="lib-row-end">
          {routerEnabled && (
            <McpRouterAgentControls
              mcpTargetGroups={mcpTargetGroups}
              routerAgents={routerAgents}
              nativeLazy={nativeLazy}
              onOpenSubpage={onOpenSubpage}
            />
          )}
          <button
            type="button"
            role="switch"
            aria-checked={routerEnabled}
            aria-label={L("开关 MCP 聚合路由", "Toggle MCP Router")}
            className={`lib-switch${routerEnabled ? " is-on" : ""}`}
            disabled={busy}
            onClick={() => {
              const next = !routerEnabled;
              if (!next) onCloseSubpage();
              void runMutation(
                () => api.setLibraryMCPRouter(next),
                next
                  ? L("已开启 MCP 聚合路由并同步至本机端", "Enabled MCP Router and synced")
                  : L("已关闭 MCP 聚合路由并恢复直连配置", "Disabled MCP Router and restored direct entries"),
              );
            }}
          />
        </div>
      </div>
    </div>
  );
}

interface DiscoveredMcpSectionProps {
  discovered: LibraryDiscoveredMCP[];
  onImport: (d: LibraryDiscoveredMCP) => void;
}

export function DiscoveredMcpSection({ discovered, onImport }: DiscoveredMcpSectionProps) {
  const { L } = useI18n();
  if (discovered.length === 0) return null;

  return (
    <>
      <div className="lib-group-head">
        <span className="lib-group-label">{L("在本机 Agent 中发现", "Discovered in Local Agents")}</span>
        <span className="lib-group-right">{L("未入库 · 猫咖绝不主动修改", "Not in library · untouched by Clowder")}</span>
      </div>
      <div className="lib-card">
        {discovered.map((d) => (
          <div key={`${d.agentId}-${d.name}`} className="lib-row">
            <AgentBrandIcon id={d.agentId} name={d.agentName} size={18} className="lib-row-brand" />
            <div className="lib-who">
              <div className="lib-name-line">
                <span className="lib-name is-mono-name">{d.name}</span>
                <span className="lib-tag">{d.agentName}</span>
                <span className="lib-tag">{d.transport}</span>
              </div>
              <div className="lib-sub is-mono">
                {d.url || [d.command, ...(d.args ?? [])].filter(Boolean).join(" ")}
              </div>
            </div>
            <button type="button" className="btn btn-sm" onClick={() => onImport(d)}>
              <Plus size={12} />
              <span>{L("收入库中", "Add to library")}</span>
            </button>
          </div>
        ))}
      </div>
    </>
  );
}
