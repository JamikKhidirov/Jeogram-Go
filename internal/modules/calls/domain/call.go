package domain

import (
	"errors"
	"fmt"
	"time"
)

// ErrForbidden indicates the user may not act on the call.
var ErrForbidden = fmt.Errorf("forbidden")

// ErrCallNotActive indicates the call has already ended/declined/missed.
var ErrCallNotActive = errors.New("call is not active")

// CallType distinguishes audio and video calls.
type CallType string

const (
	CallAudio CallType = "audio"
	CallVideo CallType = "video"
)

// CallMode distinguishes peer-to-peer and group (SFU-ready) calls.
type CallMode string

const (
	CallModePeer  CallMode = "peer"
	CallModeGroup CallMode = "group"
)

// CallStatus tracks the lifecycle of a call.
type CallStatus string

const (
	CallStatusActive   CallStatus = "active"
	CallStatusEnded    CallStatus = "ended"
	CallStatusDeclined CallStatus = "declined"
	CallStatusMissed   CallStatus = "missed"
)

// Call is a record of a realtime call in a chat.
type Call struct {
	ID           string     `gorm:"type:uuid;primary_key" json:"id"`
	ChatID       string     `gorm:"type:uuid;index" json:"chat_id"`
	Initiator    string     `gorm:"type:uuid" json:"initiator"`
	Type         CallType   `gorm:"size:16" json:"type"`
	Mode         CallMode   `gorm:"size:16;not null;default:'peer'" json:"mode"`
	Status       CallStatus `gorm:"size:16" json:"status"`
	EndedBy      string     `gorm:"size:64" json:"ended_by,omitempty"`
	EndReason    string     `gorm:"size:32" json:"reason,omitempty"`
	Recording    bool       `json:"recording,omitempty"`
	StartedAt    time.Time  `json:"started_at"`
	EndedAt      *time.Time `json:"ended_at,omitempty"`
	RecordingURL string     `json:"recording_url,omitempty"`
	RecordedAt   *time.Time `json:"recorded_at,omitempty"`
}

func (Call) TableName() string { return "calls" }

// SignalMessage is exchanged over the call websocket for WebRTC negotiation.
type SignalMessage struct {
	Type    string      `json:"type"`
	ChatID  string      `json:"chat_id"`
	To      string      `json:"to,omitempty"`
	Payload interface{} `json:"payload,omitempty"`
}
