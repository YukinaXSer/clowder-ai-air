package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/liu-zhengdong/clowder-ai/internal/store"
)

type DecisionInput struct {
	Topic       store.Topic
	Agents      []store.Agent
	History     []store.Message
	Trigger     store.Message
	TriggerKind string // "user_message" | "agent_completed" | "external_event"
}

type DecisionOutput struct {
	Action     string      `json:"action"` // wake | stop
	Targets    []string    `json:"targets"`
	Mode       RoutingMode `json:"mode"` // serial | parallel (maps to execute | ideate)
	Confidence float64     `json:"confidence"`
	Reason     string      `json:"reason"`
}

// Decider is the pluggable Layer 2 Decision API interface (ADR 003).
type Decider interface {
	Decide(ctx context.Context, cfg store.DecisionAPIConfig, in DecisionInput) (DecisionOutput, error)
}

// OpenAICompatDecider calls an OpenAI-compatible Decision / Chat Completions endpoint
// with strict JSON output and calibrated confidence scoring.
type OpenAICompatDecider struct {
	Client     *http.Client
	RetryDelay time.Duration // optional backoff before 1 bounded retry on transient errors (default 1s)
}

func NewOpenAICompatDecider() *OpenAICompatDecider {
	return &OpenAICompatDecider{
		Client:     &http.Client{Timeout: 12 * time.Second},
		RetryDelay: 1 * time.Second,
	}
}

func (d *OpenAICompatDecider) Decide(ctx context.Context, cfg store.DecisionAPIConfig, in DecisionInput) (DecisionOutput, error) {
	base := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if base == "" {
		return DecisionOutput{}, errors.New("decision API baseUrl is empty")
	}
	endpoint := base
	if !strings.HasSuffix(endpoint, "/chat/completions") && !strings.HasSuffix(endpoint, "/decisions") {
		endpoint += "/chat/completions"
	}

	model := strings.TrimSpace(cfg.Model)
	if model == "" {
		model = "gpt-4o-mini"
	}

	var roster strings.Builder
	availIDs := map[string]bool{}
	for _, a := range in.Agents {
		if !a.Available {
			continue
		}
		availIDs[a.ID] = true
		fmt.Fprintf(&roster, "- id=%q name=%q\n", a.ID, a.DisplayName)
	}

	var projNames []string
	for _, p := range in.Topic.Projects {
		projNames = append(projNames, p.Name)
	}

	// Include last 8 public messages for fast, bounded routing context (skip internal peer DMs).
	var pubHistory []store.Message
	for _, m := range in.History {
		if m.Channel == store.ChannelDM {
			continue
		}
		pubHistory = append(pubHistory, m)
	}
	start := 0
	if len(pubHistory) > 8 {
		start = len(pubHistory) - 8
	}
	var conv strings.Builder
	for _, m := range pubHistory[start:] {
		who := "人类"
		if m.SenderType == store.SenderAgent {
			who = "Agent:" + m.AgentID
		} else if m.SenderType == store.SenderSystem {
			who = "系统"
		} else if m.SenderType == store.SenderEvent {
			who = formatExternalEventLabel(m)
		}
		body := truncateHeadTail(m.Content, 360)
		if brief := formatAttachmentBrief(m.Attachments); brief != "" {
			if strings.TrimSpace(body) != "" {
				body += " " + brief
			} else {
				body = brief
			}
		}
		fmt.Fprintf(&conv, "[%s] %s\n", who, body)
	}

	triggerText := truncateHeadTail(in.Trigger.Content, 600)
	if brief := formatAttachmentBrief(in.Trigger.Attachments); brief != "" {
		if strings.TrimSpace(triggerText) != "" {
			triggerText += " " + brief
		} else {
			triggerText = brief
		}
	}

	sysPrompt := `你是多 Agent 协作工作台的决策路由层（Decision API）。根据聊天记录和可用成员，严格输出 JSON 对象，不得包含多余说明。
可选 action：
- "wake"：明确需要拉起 targets 中的 1~2 位成员继续推进；mode 为 "serial" 或 "parallel"。
- "stop"：当前对话已自然收口、或不需要再拉起任何 Agent。
输出字段：{"action":"wake|stop","targets":["agentId"],"mode":"serial|parallel","confidence":0.0-1.0,"reason":"15字以内简明理由"}`

	userPrompt := fmt.Sprintf(
		"触发类型：%s\n话题：%s\n当前统筹（负责综合收口唯一方案）：%s\n关联项目：%s\n可用成员：\n%s\n最近聊天记录：\n%s\n最新触发消息：%s",
		in.TriggerKind,
		in.Topic.Title,
		in.Topic.LeadAgentID,
		strings.Join(projNames, ", "),
		roster.String(),
		conv.String(),
		triggerText,
	)

	reqBody := map[string]any{
		"model":       model,
		"temperature": 0,
		"response_format": map[string]string{
			"type": "json_object",
		},
		"messages": []map[string]string{
			{"role": "system", "content": sysPrompt},
			{"role": "user", "content": userPrompt},
		},
	}
	rawBody, err := json.Marshal(reqBody)
	if err != nil {
		return DecisionOutput{}, err
	}

	client := d.Client
	if client == nil {
		client = &http.Client{Timeout: 12 * time.Second}
	}

	retryDelay := d.RetryDelay
	if retryDelay == 0 {
		retryDelay = 1 * time.Second
	}

	var bodyBytes []byte
	for attempt := 0; attempt < 2; attempt++ {
		httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(rawBody))
		if err != nil {
			return DecisionOutput{}, err
		}
		httpReq.Header.Set("Content-Type", "application/json")
		if strings.TrimSpace(cfg.APIKey) != "" {
			httpReq.Header.Set("Authorization", "Bearer "+strings.TrimSpace(cfg.APIKey))
		}

		resp, reqErr := client.Do(httpReq)
		if reqErr == nil {
			var readErr error
			bodyBytes, readErr = io.ReadAll(io.LimitReader(resp.Body, 1<<20))
			_ = resp.Body.Close()
			if readErr != nil {
				reqErr = fmt.Errorf("decision api read: %w", readErr)
			} else if resp.StatusCode < 200 || resp.StatusCode >= 300 {
				reqErr = fmt.Errorf("decision api HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(bodyBytes)))
			}
		} else {
			reqErr = fmt.Errorf("decision api request: %w", reqErr)
		}

		if reqErr == nil {
			break
		}
		if attempt == 0 && ctx.Err() == nil && ClassifyRuntimeError(reqErr, "").Retryable {
			if retryDelay > 0 {
				timer := time.NewTimer(retryDelay)
				select {
				case <-timer.C:
				case <-ctx.Done():
					timer.Stop()
					return DecisionOutput{}, ctx.Err()
				}
			}
			continue
		}
		return DecisionOutput{}, reqErr
	}

	// Support either direct Decision JSON response or OpenAI Chat Completions envelope.
	var direct DecisionOutput
	if err := json.Unmarshal(bodyBytes, &direct); err == nil && direct.Action != "" {
		return normalizeDecision(direct, in.Agents, in.Trigger.AgentID), nil
	}

	var envelope struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(bodyBytes, &envelope); err != nil || len(envelope.Choices) == 0 {
		return DecisionOutput{}, fmt.Errorf("decision api invalid response: %s", strings.TrimSpace(string(bodyBytes)))
	}

	content := strings.TrimSpace(envelope.Choices[0].Message.Content)
	content = strings.TrimPrefix(content, "```json")
	content = strings.TrimPrefix(content, "```")
	content = strings.TrimSuffix(content, "```")
	content = strings.TrimSpace(content)

	var out DecisionOutput
	if err := json.Unmarshal([]byte(content), &out); err != nil {
		return DecisionOutput{}, fmt.Errorf("parse decision json: %w", err)
	}
	return normalizeDecision(out, in.Agents, in.Trigger.AgentID), nil
}

func normalizeDecision(out DecisionOutput, agents []store.Agent, speakerID string) DecisionOutput {
	out.Action = strings.ToLower(strings.TrimSpace(out.Action))
	if out.Action == "" {
		out.Action = "stop"
	}
	rawMode := strings.ToLower(strings.TrimSpace(string(out.Mode)))
	if rawMode == "parallel" || rawMode == string(ModeIdeate) {
		out.Mode = ModeIdeate
	} else {
		out.Mode = ModeExecute
	}

	resolved := make([]string, 0, len(out.Targets))
	seen := map[string]bool{}
	for _, raw := range out.Targets {
		if id := resolveSingleAgent(raw, agents); id != "" && id != speakerID && !seen[id] {
			seen[id] = true
			resolved = append(resolved, id)
		}
	}
	out.Targets = resolved
	return out
}
