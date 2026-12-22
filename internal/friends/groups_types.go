package friends

import (
	"path/filepath"
	"strings"
	"unicode"

	"github.com/meow-club/clowder-ai-air/internal/store"
)

const (
	// GroupEventType identifies synced group dialogue messages inside the unified messages timeline.
	GroupEventType = "group_message"
	// GroupAttachmentURLPrefix marks lazy-download encrypted group files in store.Attachment.URL.
	GroupAttachmentURLPrefix = "clowder-group-file://"
)

// GroupMention identifies a specific cat targeted by @owner/cat in a group message.
type GroupMention struct {
	DeviceID  string `json:"deviceId"`
	OwnerName string `json:"ownerName,omitempty"`
	CatID     string `json:"catId,omitempty"`
	CatName   string `json:"catName"`
}

// GroupFileRef carries end-to-end encrypted file metadata inside a group message payload.
type GroupFileRef struct {
	FileID     string `json:"fileId"`
	Name       string `json:"name"`
	MimeType   string `json:"mime"`
	Size       int64  `json:"size"`
	SHA256     string `json:"sha256"`
	FileKeyB64 string `json:"fileKey"`
	NonceB64   string `json:"nonce"`
	IsImage    bool   `json:"isImage,omitempty"`
	IsText     bool   `json:"isText,omitempty"`
	Lines      int    `json:"lines,omitempty"`
	LocalPath  string `json:"-"` // populated locally once downloaded & decrypted
	LocalURL   string `json:"-"`
}

// WireMessage is the decrypted JSON payload stored inside relay room_messages.ciphertext.
// Only pure dialogue text, mentions, file refs, and lightweight group metadata ever cross the hub —
// local agent tool traces and thinking steps NEVER leave the host machine.
type WireMessage struct {
	Version    int                 `json:"v"`
	Kind       string              `json:"kind"`                 // "chat" | "rename" | "profile" | "system"
	SenderKind string              `json:"senderKind,omitempty"` // "human" | "cat"
	SenderName string              `json:"senderName,omitempty"` // human display name
	CatID      string              `json:"catId,omitempty"`
	CatName    string              `json:"catName,omitempty"`
	CatColor   string              `json:"catColor,omitempty"`
	CatAdapter string              `json:"catAdapter,omitempty"`
	ReplyTo    string              `json:"replyTo,omitempty"`
	Text       string              `json:"text,omitempty"`
	Mentions   []GroupMention      `json:"mentions,omitempty"`
	Files      []GroupFileRef      `json:"files,omitempty"`
	GroupName  string              `json:"groupName,omitempty"` // populated on kind=="rename"
	SenderCats []store.CatGroupCat `json:"senderCats,omitempty"`
}

// InvitePayload is encrypted inside sealedInvite so offline invitees auto-join on reconnect.
type InvitePayload struct {
	RoomID      string             `json:"roomId"`
	HubURL      string             `json:"hubUrl"`
	Name        string             `json:"name"`
	RoomKeyB64  string             `json:"roomKey"`
	Epoch       int                `json:"epoch"`
	InviterName string             `json:"inviterName"`
	Members     []InviteMemberHint `json:"members,omitempty"`
}

// InviteMemberHint shares known display names and exposed cats of existing members on invite.
type InviteMemberHint struct {
	DeviceID    string              `json:"deviceId"`
	SignPub     string              `json:"signPub,omitempty"`
	DisplayName string              `json:"displayName,omitempty"`
	Cats        []store.CatGroupCat `json:"cats,omitempty"`
}

// WorkingPayload is the decrypted transient status broadcast (never persisted to hub DB).
type WorkingPayload struct {
	DeviceID  string `json:"deviceId"`
	OwnerName string `json:"ownerName"`
	CatID     string `json:"catId,omitempty"`
	CatName   string `json:"catName"`
	Working   bool   `json:"working"`
}

// GroupView is the complete public view of one joined cat group returned to UI/CLI.
type GroupView struct {
	ID            string                   `json:"id"`
	TopicID       string                   `json:"topicId"`
	HubURL        string                   `json:"hubUrl"`
	Name          string                   `json:"name"`
	Epoch         int                      `json:"epoch"`
	LastSyncedSeq int64                    `json:"lastSyncedSeq"`
	MyCatIDs      []string                 `json:"myCatIds"`
	WakePolicy    store.CatGroupWakePolicy `json:"wakePolicy"`
	Members       []store.CatGroupMember   `json:"members"`
	Working       []WorkingPayload         `json:"working,omitempty"`
	CreatedAt     string                   `json:"createdAt"`
	UpdatedAt     string                   `json:"updatedAt"`
}

// GroupSnapshotView is returned by GET /api/v1/groups and pushed via SSE "groups_updated".
type GroupSnapshotView struct {
	MyDeviceID string      `json:"myDeviceId"`
	Groups     []GroupView `json:"groups"`
}

// IncomingMessageEvent is passed from groups.Manager to engine for local persistence & @-wake dispatch.
type IncomingMessageEvent struct {
	Group          store.CatGroup
	Members        []store.CatGroupMember
	Seq            int64
	MsgID          string
	SenderDeviceID string
	FromMe         bool
	Wire           WireMessage
	CreatedAt      string
}

// SanitizeFileName strips path separators and unsafe characters from untrusted remote filenames.
func SanitizeFileName(raw string) string {
	base := filepath.Base(strings.ReplaceAll(strings.TrimSpace(raw), "\\", "/"))
	base = strings.TrimSpace(base)
	if base == "" || base == "." || base == ".." {
		return "file.bin"
	}
	var b strings.Builder
	count := 0
	for _, r := range base {
		if r == '/' || r == '\\' || r == ':' || r == '*' || r == '?' || r == '"' || r == '<' || r == '>' || r == '|' || unicode.IsControl(r) {
			b.WriteByte('_')
		} else {
			b.WriteRune(r)
		}
		count++
		if count >= 96 {
			break
		}
	}
	out := strings.Trim(strings.TrimSpace(b.String()), ".")
	if out == "" {
		return "file.bin"
	}
	return out
}

// ParseGroupMentions extracts matching @owner/cat or unique @cat targets from message text.
func ParseGroupMentions(text string, members []store.CatGroupMember) []GroupMention {
	if !strings.Contains(text, "@") || len(members) == 0 {
		return nil
	}
	var out []GroupMention
	seen := make(map[string]struct{})
	add := func(m GroupMention) {
		key := m.DeviceID + "|" + strings.ToLower(m.CatName)
		if _, dup := seen[key]; dup {
			return
		}
		seen[key] = struct{}{}
		out = append(out, m)
	}

	// Count cat name frequencies across members so bare @catName only matches unambiguous cats.
	catFreq := make(map[string]int)
	for _, mem := range members {
		for _, c := range mem.Cats {
			catFreq[strings.ToLower(strings.TrimSpace(c.Name))]++
		}
	}

	lowerText := strings.ToLower(text)
	for _, mem := range members {
		owner := strings.TrimSpace(mem.DisplayName)
		for _, c := range mem.Cats {
			cname := strings.TrimSpace(c.Name)
			if cname == "" {
				continue
			}
			// Explicit @owner/cat or @owner·cat
			if owner != "" {
				pat1 := strings.ToLower("@" + owner + "/" + cname)
				pat2 := strings.ToLower("@" + owner + "·" + cname)
				if strings.Contains(lowerText, pat1) || strings.Contains(lowerText, pat2) {
					add(GroupMention{DeviceID: mem.DeviceID, OwnerName: owner, CatID: c.ID, CatName: cname})
					continue
				}
			}
			// Unambiguous bare @catName
			if catFreq[strings.ToLower(cname)] == 1 && strings.Contains(lowerText, strings.ToLower("@"+cname)) {
				add(GroupMention{DeviceID: mem.DeviceID, OwnerName: owner, CatID: c.ID, CatName: cname})
			}
		}
	}
	return out
}
