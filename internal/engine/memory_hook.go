package engine

// TurnRecord captures a completed public agent turn for external observers (e.g. long-term memory).
type TurnRecord struct {
	Kind          string
	TopicID       string
	AgentID       string
	Project       string
	Channel       string
	MessageID     string
	UserText      string
	AssistantText string
}
