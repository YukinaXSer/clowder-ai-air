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

type Agent struct {
	ID           string    `json:"id"`
	Name         string    `json:"name"`
	DisplayName  string    `json:"displayName"`
	Color        string    `json:"color"`
	Adapter      string    `json:"adapter"` // claude | codex | gemini | mock
	Model        string    `json:"model"`
	Role         string    `json:"role"`
	Persona      string    `json:"persona"`
	Restrictions []string  `json:"restrictions"`
	Aliases      []string  `json:"aliases"` // mention patterns without leading @
	Available    bool      `json:"available"`
	CreatedAt    time.Time `json:"createdAt"`
	UpdatedAt    time.Time `json:"updatedAt"`
}

type Thread struct {
	ID                string    `json:"id"`
	Title             string    `json:"title"`
	ProjectPath       string    `json:"projectPath"`
	PreferredAgentIDs []string  `json:"preferredAgentIds"`
	Pinned            bool      `json:"pinned"`
	CreatedAt         time.Time `json:"createdAt"`
	UpdatedAt         time.Time `json:"updatedAt"`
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

type Message struct {
	ID               string        `json:"id"`
	ThreadID         string        `json:"threadId"`
	Seq              int64         `json:"seq"`
	SenderType       SenderType    `json:"senderType"`
	AgentID          string        `json:"agentId,omitempty"`
	Content          string        `json:"content"`
	Thinking         string        `json:"thinking,omitempty"`
	ToolEvents       []ToolEvent   `json:"toolEvents,omitempty"`
	Status           MessageStatus `json:"status"`
	TriggerMessageID string        `json:"triggerMessageId,omitempty"`
	A2ADepth         int           `json:"a2aDepth,omitempty"`
	Usage            *Usage        `json:"usage,omitempty"`
	ErrorText        string        `json:"errorText,omitempty"`
	CreatedAt        time.Time     `json:"createdAt"`
}

type AgentSession struct {
	ThreadID     string    `json:"threadId"`
	AgentID      string    `json:"agentId"`
	CLISessionID string    `json:"cliSessionId"`
	LastSeenSeq  int64     `json:"lastSeenSeq"`
	UpdatedAt    time.Time `json:"updatedAt"`
}

type Memory struct {
	Scope     string    `json:"scope"` // global | agent:<id> | thread:<id>
	Key       string    `json:"key"`
	Content   string    `json:"content"`
	UpdatedBy string    `json:"updatedBy"`
	UpdatedAt time.Time `json:"updatedAt"`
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
