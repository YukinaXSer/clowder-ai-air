package store

import (
	"encoding/json"
	"time"
)

type SenderType string

const (
	SenderUser   SenderType = "user"
	SenderAgent  SenderType = "agent"
	SenderSystem SenderType = "system"
)

type MessageStatus string

const (
	StatusStreaming   MessageStatus = "streaming"
	StatusComplete    MessageStatus = "complete"
	StatusError       MessageStatus = "error"
	StatusInterrupted MessageStatus = "interrupted"
)

type MessageChannel string

const (
	ChannelPublic MessageChannel = "public"
	ChannelDM     MessageChannel = "dm"
)

// TopicStatus exposes exactly the 4 human-readable statuses from ADR 002.
type TopicStatus string

const (
	TopicWorking    TopicStatus = "working"     // 干活中
	TopicNeedsReply TopicStatus = "needs_reply" // 等你回复
	TopicError      TopicStatus = "error"       // 出错了
	TopicDone       TopicStatus = "done"        // 已完成
)

type Agent struct {
	ID           string    `json:"id"`
	Name         string    `json:"name"`
	DisplayName  string    `json:"displayName"`
	Avatar       string    `json:"avatar"`
	Color        string    `json:"color"`
	Adapter      string    `json:"adapter"` // claude | codex | gemini | mock
	Model        string    `json:"model"`
	Role         string    `json:"role"`
	Persona      string    `json:"persona"`
	Restrictions []string  `json:"restrictions"`
	Aliases      []string  `json:"aliases"`
	Available    bool      `json:"available"`
	CreatedAt    time.Time `json:"createdAt"`
	UpdatedAt    time.Time `json:"updatedAt"`
}

type Project struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Path      string    `json:"path"`
	CreatedAt time.Time `json:"createdAt"`
}

type Topic struct {
	ID                string      `json:"id"`
	Title             string      `json:"title"`
	Status            TopicStatus `json:"status"`
	StatusNote        string      `json:"statusNote"`
	LeadAgentID       string      `json:"leadAgentId"`
	Projects          []Project   `json:"projects"`
	PreferredAgentIDs []string    `json:"preferredAgentIds"`
	Pinned            bool        `json:"pinned"`
	AutoHopsUsed      int         `json:"autoHopsUsed"`
	DMCountUsed       int         `json:"dmCountUsed"`
	CreatedAt         time.Time   `json:"createdAt"`
	UpdatedAt         time.Time   `json:"updatedAt"`
}

type ToolEvent struct {
	ID        string    `json:"id"`
	Type      string    `json:"type"` // tool_use | tool_result
	ToolName  string    `json:"toolName"`
	Input     string    `json:"input,omitempty"`
	Output    string    `json:"output,omitempty"`
	Status    string    `json:"status,omitempty"` // ok | error | pending
	Timestamp time.Time `json:"timestamp"`
}

type Usage struct {
	InputTokens  int     `json:"inputTokens,omitempty"`
	OutputTokens int     `json:"outputTokens,omitempty"`
	CostUSD      float64 `json:"costUsd,omitempty"`
}

// ActionIntent captures Layer 1 structured control actions emitted by an agent.
type ActionIntent struct {
	Action     string   `json:"action"` // handoff | ask_human | parallel | done
	Targets    []string `json:"targets,omitempty"`
	Goal       string   `json:"goal,omitempty"`
	Question   string   `json:"question,omitempty"`
	Options    []string `json:"options,omitempty"`
	ThenNotify string   `json:"thenNotify,omitempty"` // agentId or "human"
}

// DecisionCard represents an inline human decision prompt attached to a message.
type DecisionCard struct {
	Question      string    `json:"question"`
	Options       []string  `json:"options"`
	Resolved      string    `json:"resolved,omitempty"`
	ResolvedBy    string    `json:"resolvedBy,omitempty"`
	ResolvedAt    time.Time `json:"resolvedAt,omitempty"`
	ResumeAgentID string    `json:"resumeAgentId,omitempty"`
}

type Message struct {
	ID               string         `json:"id"`
	TopicID          string         `json:"topicId"`
	Seq              int64          `json:"seq"`
	Channel          MessageChannel `json:"channel,omitempty"`
	SenderType       SenderType     `json:"senderType"`
	SenderName       string         `json:"senderName,omitempty"`
	AgentID          string         `json:"agentId,omitempty"`
	RecipientAgentID string         `json:"recipientAgentId,omitempty"`
	Content          string         `json:"content"`
	Thinking         string        `json:"thinking,omitempty"`
	ToolEvents       []ToolEvent   `json:"toolEvents,omitempty"`
	Action           *ActionIntent `json:"action,omitempty"`
	Decision         *DecisionCard `json:"decision,omitempty"`
	RoutingNote      string        `json:"routingNote,omitempty"`
	Status           MessageStatus `json:"status"`
	TriggerMessageID string        `json:"triggerMessageId,omitempty"`
	HopDepth         int           `json:"hopDepth,omitempty"`
	Usage            *Usage        `json:"usage,omitempty"`
	ErrorText        string        `json:"errorText,omitempty"`
	CreatedAt        time.Time     `json:"createdAt"`
}

type AgentSession struct {
	TopicID      string    `json:"topicId"`
	AgentID      string    `json:"agentId"`
	CLISessionID string    `json:"cliSessionId"`
	LastSeenSeq  int64     `json:"lastSeenSeq"`
	UpdatedAt    time.Time `json:"updatedAt"`
}

type Memory struct {
	Scope     string    `json:"scope"` // global | agent:<id> | topic:<id>
	Key       string    `json:"key"`
	Content   string    `json:"content"`
	UpdatedBy string    `json:"updatedBy"`
	UpdatedAt time.Time `json:"updatedAt"`
}

type ChecklistItem struct {
	ID        string    `json:"id"`
	TopicID   string    `json:"topicId"`
	Text      string    `json:"text"`
	Done      bool      `json:"done"`
	OwnerID   string    `json:"ownerId"`
	SortOrder int       `json:"sortOrder"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// DecisionAPIConfig configures the Layer 2 semantic routing provider.
type DecisionAPIConfig struct {
	Enabled             bool    `json:"enabled"`
	BaseURL             string  `json:"baseUrl"`
	APIKey              string  `json:"apiKey,omitempty"`
	HasAPIKey           bool    `json:"hasApiKey"`
	Model               string  `json:"model"`
	ConfidenceThreshold float64 `json:"confidenceThreshold"`
	MaxAutoHops         int     `json:"maxAutoHops"`
	RouteAfterAgent     bool    `json:"routeAfterAgent"`
	DefaultLeadAgentID  string  `json:"defaultLeadAgentId"`
}

func marshalJSON(v any, fallback string) string {
	if v == nil {
		return fallback
	}
	b, err := json.Marshal(v)
	if err != nil {
		return fallback
	}
	return string(b)
}

func unmarshalJSON[T any](raw string, dst *T) {
	if raw == "" {
		return
	}
	_ = json.Unmarshal([]byte(raw), dst)
}
