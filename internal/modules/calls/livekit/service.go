package livekit

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/jeogram/messenger/internal/config"
	"github.com/jeogram/messenger/internal/modules/calls/domain"
	callrepo "github.com/jeogram/messenger/internal/modules/calls/repository"
	"github.com/jeogram/messenger/internal/modules/chat/repository"
	"github.com/jeogram/messenger/internal/pkg/realtime"
	"github.com/jeogram/messenger/internal/pkg/webhook"
	"github.com/jeogram/messenger/internal/pkg/ws"
	"github.com/rs/zerolog/log"
)

// LiveKit >= 1.3 exposes its management API over Twirp (JSON), аутентификация —
// JWT, подписанный API-секретом, с грантами в поле "video".
const (
	twirpRoomService   = "/twirp/livekit.RoomService/"
	twirpEgressService = "/twirp/livekit.EgressService/"
)

var (
	// ErrEgressUnavailable means the LiveKit Egress service is not deployed.
	ErrEgressUnavailable = errors.New("livekit egress is not available")
	// ErrLiveKitUnavailable means the LiveKit server could not be reached or
	// rejected a management API request.
	ErrLiveKitUnavailable = errors.New("livekit is unavailable")
)

type Service struct {
	apiKey        string
	apiSecret     string
	serverURL     string
	publicURL     string
	roomPrefix    string
	rtc           config.RTCConfig
	repo          *callrepo.CallRepository
	chats         *repository.ChatRepository
	webhooks      *webhook.Dispatcher
	httpClient    *http.Client
	broadcaster   realtime.Broadcaster
	publicBaseURL string
}

func NewService(cfg config.LiveKitConfig, rtc config.RTCConfig, repo *callrepo.CallRepository, chats *repository.ChatRepository, webhooks *webhook.Dispatcher) (*Service, error) {
	apiBase := strings.TrimSuffix(cfg.ServerURL, "/")
	if strings.HasPrefix(apiBase, "ws://") {
		apiBase = "http://" + strings.TrimPrefix(apiBase, "ws://")
	} else if strings.HasPrefix(apiBase, "wss://") {
		apiBase = "https://" + strings.TrimPrefix(apiBase, "wss://")
	}
	prefix := strings.TrimSpace(cfg.RoomPrefix)
	if prefix == "" {
		prefix = "jeogram_"
	}
	if !strings.HasSuffix(prefix, "_") {
		prefix += "_"
	}
	s := &Service{
		apiKey:     cfg.APIKey,
		apiSecret:  cfg.APISecret,
		serverURL:  apiBase,
		publicURL:  cfg.PublicURL,
		roomPrefix: prefix,
		rtc:        rtc,
		repo:       repo,
		chats:      chats,
		webhooks:   webhooks,
		httpClient: &http.Client{Timeout: 10 * time.Second},
	}
	return s, nil
}

// SetBroadcaster attaches a realtime broadcaster for call events.
func (s *Service) SetBroadcaster(b realtime.Broadcaster) { s.broadcaster = b }

// SetPublicBaseURL sets the public base URL used to build recording URLs.
func (s *Service) SetPublicBaseURL(base string) {
	s.publicBaseURL = strings.TrimRight(strings.TrimSpace(base), "/")
}

// ClientURL returns the public LiveKit address clients must connect to.
// Always uses ws:// or wss:// as required by the LiveKit SDK.
func (s *Service) ClientURL() string {
	raw := s.publicURL
	if raw == "" {
		raw = s.serverURL
	}
	raw = strings.TrimRight(strings.TrimSpace(raw), "/")
	switch {
	case strings.HasPrefix(raw, "http://"):
		return "ws://" + strings.TrimPrefix(raw, "http://")
	case strings.HasPrefix(raw, "https://"):
		return "wss://" + strings.TrimPrefix(raw, "https://")
	}
	return raw
}

// apiToken builds a short-lived JWT for the LiveKit management API.
// Гранты определяют, какие операции разрешены (см. LiveKit Ensure*Permission):
//   - roomCreate — создание/удаление комнат
//   - roomList   — список комнат
//   - roomAdmin  + room=<имя комнаты> — операции с участниками комнаты
//   - roomRecord — запись звонка
func (s *Service) apiToken(grants map[string]interface{}) string {
	now := time.Now()
	claims := jwt.MapClaims{
		"iss":   s.apiKey,
		"sub":   s.apiKey,
		"iat":   now.Unix(),
		"exp":   now.Add(time.Hour).Unix(),
		"video": grants,
	}
	tok, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString([]byte(s.apiSecret))
	if err != nil {
		return ""
	}
	return tok
}

// apiCall performs a Twirp call against the LiveKit server.
func (s *Service) apiCall(ctx context.Context, service, method string, body map[string]interface{}, grants map[string]interface{}) ([]byte, error) {
	payload := []byte("{}")
	if body != nil {
		payload, _ = json.Marshal(body)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.serverURL+service+method, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+s.apiToken(grants))
	req.Header.Set("Content-Type", "application/json")
	resp, err := s.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("livekit %s: %s (%d)", method, string(data), resp.StatusCode)
	}
	return data, nil
}

func (s *Service) CreateRoom(ctx context.Context, callID string, isGroup bool) (*Room, error) {
	roomName := s.RoomName(callID)
	body := map[string]interface{}{
		"name":          roomName,
		"empty_timeout": 60,
	}
	if isGroup {
		body["max_participants"] = 50
	}
	data, err := s.apiCall(ctx, twirpRoomService, "CreateRoom", body, map[string]interface{}{"roomCreate": true})
	if err != nil {
		return nil, fmt.Errorf("create room: %w", err)
	}
	var room Room
	if err := json.Unmarshal(data, &room); err != nil {
		return nil, fmt.Errorf("decode room: %w", err)
	}
	log.Info().Str("room", roomName).Str("call", callID).Msg("livekit room created")
	return &room, nil
}

func (s *Service) DeleteRoom(ctx context.Context, roomName string) error {
	_, err := s.apiCall(ctx, twirpRoomService, "DeleteRoom", map[string]interface{}{"room": roomName},
		map[string]interface{}{"roomCreate": true})
	if err != nil {
		return fmt.Errorf("delete room: %w", err)
	}
	log.Info().Str("room", roomName).Msg("livekit room deleted")
	return nil
}

func (s *Service) GetRoom(ctx context.Context, roomName string) (*Room, error) {
	rooms, err := s.ListRooms(ctx, roomName)
	if err != nil {
		return nil, err
	}
	for i := range rooms {
		if rooms[i].Name == roomName {
			return &rooms[i], nil
		}
	}
	return nil, fmt.Errorf("room %s not found", roomName)
}

// ListRooms returns all active rooms. Если roomName задан — только его.
func (s *Service) ListRooms(ctx context.Context, roomName ...string) ([]Room, error) {
	body := map[string]interface{}{}
	if len(roomName) > 0 && roomName[0] != "" {
		body["names"] = []string{roomName[0]}
	}
	data, err := s.apiCall(ctx, twirpRoomService, "ListRooms", body, map[string]interface{}{"roomList": true})
	if err != nil {
		return nil, fmt.Errorf("list rooms: %w", err)
	}
	var res struct {
		Rooms []Room `json:"rooms"`
	}
	if err := json.Unmarshal(data, &res); err != nil {
		return nil, fmt.Errorf("decode rooms: %w", err)
	}
	return res.Rooms, nil
}

// ListParticipants returns the participants of a room.
func (s *Service) ListParticipants(ctx context.Context, roomName string) ([]Participant, error) {
	data, err := s.apiCall(ctx, twirpRoomService, "ListParticipants", map[string]interface{}{"room": roomName},
		map[string]interface{}{"roomAdmin": true, "room": roomName})
	if err != nil {
		return nil, fmt.Errorf("list participants: %w", err)
	}
	var res struct {
		Participants []Participant `json:"participants"`
	}
	if err := json.Unmarshal(data, &res); err != nil {
		return nil, fmt.Errorf("decode participants: %w", err)
	}
	return res.Participants, nil
}

// egressInfo is the subset of LiveKit's EgressInfo used by the recording API.
type egressInfo struct {
	EgressID    string          `json:"egress_id"`
	RoomName    string          `json:"room_name"`
	Status      string          `json:"status"`
	Error       string          `json:"error"`
	FileResults []egressFileRef `json:"file_results"`
	File        *egressFileRef  `json:"file"`
	Result      struct {
		File *egressFileRef `json:"file"`
	} `json:"result"`
}

type egressFileRef struct {
	Filename string `json:"filename"`
	Location string `json:"location"`
}

// UnmarshalJSON accepts both proto snake_case (Twirp) and lowerCamelCase
// field names, as well as string or numeric EgressStatus values.
func (e *egressInfo) UnmarshalJSON(data []byte) error {
	raw := map[string]json.RawMessage{}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	*e = egressInfo{
		EgressID: rawString(raw, "egress_id", "egressId"),
		RoomName: rawString(raw, "room_name", "roomName"),
		Status:   parseEgressStatus(raw["status"]),
		Error:    rawString(raw, "error"),
	}
	for _, key := range []string{"file_results", "fileResults"} {
		v, ok := raw[key]
		if !ok {
			continue
		}
		var files []egressFileRef
		if err := json.Unmarshal(v, &files); err == nil {
			e.FileResults = files
			break
		}
		var one egressFileRef
		if err := json.Unmarshal(v, &one); err == nil && (one.Location != "" || one.Filename != "") {
			e.FileResults = []egressFileRef{one}
			break
		}
	}
	if v, ok := raw["file"]; ok {
		var f egressFileRef
		if err := json.Unmarshal(v, &f); err == nil {
			e.File = &f
		}
	}
	if v, ok := raw["result"]; ok {
		var res struct {
			File *egressFileRef `json:"file"`
		}
		if err := json.Unmarshal(v, &res); err == nil {
			e.Result.File = res.File
		}
	}
	return nil
}

func rawString(raw map[string]json.RawMessage, keys ...string) string {
	for _, key := range keys {
		v, ok := raw[key]
		if !ok {
			continue
		}
		var s string
		if err := json.Unmarshal(v, &s); err == nil {
			return s
		}
	}
	return ""
}

func parseEgressStatus(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return normalizeEgressStatus(s)
	}
	var n int
	if err := json.Unmarshal(raw, &n); err == nil {
		switch n {
		case 0:
			return "EGRESS_STARTING"
		case 1:
			return "EGRESS_ACTIVE"
		case 2:
			return "EGRESS_ENDING"
		case 3:
			return "EGRESS_COMPLETE"
		case 4:
			return "EGRESS_FAILED"
		case 5:
			return "EGRESS_ABORTED"
		case 6:
			return "EGRESS_LIMIT_REACHED"
		}
	}
	return ""
}

func normalizeEgressStatus(status string) string {
	s := strings.ToUpper(strings.TrimSpace(status))
	switch s {
	case "0":
		return "EGRESS_STARTING"
	case "1":
		return "EGRESS_ACTIVE"
	case "2":
		return "EGRESS_ENDING"
	case "3":
		return "EGRESS_COMPLETE"
	case "4":
		return "EGRESS_FAILED"
	case "5":
		return "EGRESS_ABORTED"
	case "6":
		return "EGRESS_LIMIT_REACHED"
	}
	return s
}

func (e *egressInfo) fileLocation() string {
	if e == nil {
		return ""
	}
	for i := range e.FileResults {
		if e.FileResults[i].Location != "" {
			return e.FileResults[i].Location
		}
	}
	if e.File != nil && e.File.Location != "" {
		return e.File.Location
	}
	if e.Result.File != nil {
		return e.Result.File.Location
	}
	return ""
}

func egressStatusFailed(status string) bool {
	switch normalizeEgressStatus(status) {
	case "EGRESS_FAILED", "EGRESS_ABORTED", "EGRESS_LIMIT_REACHED":
		return true
	}
	return false
}

func egressStatusTerminal(status string) bool {
	return egressStatusFailed(status) || normalizeEgressStatus(status) == "EGRESS_COMPLETE"
}

// recordingURL maps an Egress file location to a URL served by Jeogram.
// Local Egress outputs (e.g. /out/room.mp4 or file:///out/room.mp4) are
// exposed through GET /recordings/{file}; remote HTTP(S) URLs are kept as-is.
func (s *Service) recordingURL(location string) string {
	loc := strings.TrimSpace(location)
	if loc == "" {
		return ""
	}
	lower := strings.ToLower(loc)
	if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") {
		return loc
	}
	if strings.HasPrefix(lower, "file://") {
		if u, err := url.Parse(loc); err == nil && u.Path != "" {
			loc = u.Path
		}
	}
	loc = strings.ReplaceAll(loc, "\\", "/")
	name := path.Base(loc)
	if name == "" || name == "." || name == "/" {
		return ""
	}
	urlPath := "/recordings/" + url.PathEscape(name)
	if s.publicBaseURL == "" {
		return urlPath
	}
	return s.publicBaseURL + urlPath
}

// StartRecording starts a composite (room) recording through the egress service.
// Требует развёрнутого livekit-egress, иначе LiveKit вернёт ошибку.
func (s *Service) StartRecording(ctx context.Context, roomName string) error {
	body := map[string]interface{}{
		"room_name": roomName,
		"layout":    "speaker",
		"file_outputs": []map[string]interface{}{
			{
				"file_type": "MP4",
				"filepath":  fmt.Sprintf("%s/%s.mp4", strings.TrimSuffix(s.rtc.RecordingDir, "/"), roomName),
			},
		},
	}
	if _, err := s.apiCall(ctx, twirpEgressService, "StartRoomCompositeEgress", body,
		map[string]interface{}{"roomRecord": true}); err != nil {
		if strings.Contains(err.Error(), "404") {
			return fmt.Errorf("%w: запись звонка недоступна: в LiveKit не подключён сервис Egress "+
				"(запустите livekit-egress или отключите RTC_RECORDING_ENABLED)", ErrEgressUnavailable)
		}
		return fmt.Errorf("start recording: %w", err)
	}
	log.Info().Str("room", roomName).Msg("livekit recording started")
	return nil
}

// StopRecording stops the room recording and returns the resulting file URL.
func (s *Service) StopRecording(ctx context.Context, roomName string) (string, error) {
	data, err := s.apiCall(ctx, twirpEgressService, "ListEgress", map[string]interface{}{"room_name": roomName},
		map[string]interface{}{"roomRecord": true})
	if err != nil {
		if strings.Contains(err.Error(), "404") {
			return "", fmt.Errorf("%w: запись звонка недоступна: в LiveKit не подключён сервис Egress "+
				"(запустите livekit-egress или отключите RTC_RECORDING_ENABLED)", ErrEgressUnavailable)
		}
		return "", fmt.Errorf("list egress: %w", err)
	}
	var list struct {
		Items []egressInfo `json:"items"`
	}
	_ = json.Unmarshal(data, &list)
	target := ""
	for _, item := range list.Items {
		if item.RoomName != roomName || item.EgressID == "" {
			continue
		}
		if !egressStatusTerminal(item.Status) {
			target = item.EgressID
			break
		}
	}
	if target == "" {
		return "", fmt.Errorf("no active recording for room %s", roomName)
	}
	stop, err := s.apiCall(ctx, twirpEgressService, "StopEgress", map[string]interface{}{"egress_id": target},
		map[string]interface{}{"roomRecord": true})
	if err != nil {
		return "", fmt.Errorf("stop recording: %w", err)
	}
	var stopped egressInfo
	_ = json.Unmarshal(stop, &stopped)
	if stopped.fileLocation() != "" {
		location := stopped.fileLocation()
		log.Info().Str("room", roomName).Str("location", location).Msg("livekit recording stopped")
		return s.recordingURL(location), nil
	}
	if egressStatusFailed(stopped.Status) {
		return "", fmt.Errorf("recording failed: %s %s", stopped.Status, stopped.Error)
	}

	// Egress finishes (and uploads/publishes the output) asynchronously after
	// StopEgress. Poll the egress info until the file location is available.
	deadline := time.Now().Add(20 * time.Second)
	for {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		if time.Now().After(deadline) {
			return "", fmt.Errorf("recording file for room %s is not ready yet", roomName)
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(300 * time.Millisecond):
		}
		pollData, err := s.apiCall(ctx, twirpEgressService, "ListEgress",
			map[string]interface{}{"egress_id": target}, map[string]interface{}{"roomRecord": true})
		if err != nil {
			return "", fmt.Errorf("list egress: %w", err)
		}
		var poll struct {
			Items []egressInfo `json:"items"`
		}
		_ = json.Unmarshal(pollData, &poll)
		for i := range poll.Items {
			info := &poll.Items[i]
			if info.EgressID != "" && info.EgressID != target {
				continue
			}
			if info.EgressID == "" && info.RoomName != roomName {
				continue
			}
			if loc := info.fileLocation(); loc != "" {
				log.Info().Str("room", roomName).Str("location", loc).Msg("livekit recording stopped")
				return s.recordingURL(loc), nil
			}
			if egressStatusFailed(info.Status) {
				return "", fmt.Errorf("recording failed: %s %s", info.Status, info.Error)
			}
		}
	}
}

// GenerateAccessToken builds a client access token for a room.
// LiveKit expects the grant fields in camelCase inside "video" (roomJoin, room,
// canPublish, canSubscribe, canPublishData) and uses the JWT "sub" claim as the
// participant identity.
func (s *Service) GenerateAccessToken(roomName, userIdentity string) string {
	now := time.Now()
	at := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{
		"iss": s.apiKey,
		"sub": userIdentity,
		"video": jwt.MapClaims{
			"roomJoin":       true,
			"room":           roomName,
			"canPublish":     true,
			"canSubscribe":   true,
			"canPublishData": true,
		},
		"exp": now.Add(time.Hour).Unix(),
		"iat": now.Unix(),
	})
	token, _ := at.SignedString([]byte(s.apiSecret))
	return token
}

// MutePublishedTrack mutes/unmutes a published track in a LiveKit room.
func (s *Service) MutePublishedTrack(ctx context.Context, roomName, identity, trackSID string, muted bool) error {
	_, err := s.apiCall(ctx, twirpRoomService, "MutePublishedTrack", map[string]interface{}{
		"room":      roomName,
		"identity":  identity,
		"track_sid": trackSID,
		"muted":     muted,
	}, map[string]interface{}{"roomAdmin": true, "room": roomName})
	if err != nil {
		return fmt.Errorf("mute published track: %w", err)
	}
	return nil
}

// MuteParticipantTracks applies a mute state to the participant's tracks of the
// given kind ("audio" or "video"). When trackSID is empty, the participant's
// tracks are looked up via ListParticipants. A missing participant/track is not
// an error (the client may already be muted locally).
func (s *Service) MuteParticipantTracks(ctx context.Context, roomName, identity, kind string, muted bool, trackSID string) error {
	if trackSID == "" {
		participants, err := s.ListParticipants(ctx, roomName)
		if err != nil {
			return err
		}
		for _, p := range participants {
			if p.Identity != identity {
				continue
			}
			for _, tr := range p.Tracks {
				if strings.EqualFold(tr.Type, kind) {
					trackSID = tr.SID
					break
				}
			}
			break
		}
	}
	if trackSID == "" {
		return nil
	}
	return s.MutePublishedTrack(ctx, roomName, identity, trackSID, muted)
}

func (s *Service) getRoomPrefix() string {
	if s.rtc.RecordingEnabled {
		return s.rtc.RecordingDir
	}
	return "jeogram"
}

// RoomName returns the canonical LiveKit room name for a call.
func (s *Service) RoomName(callID string) string {
	prefix := s.roomPrefix
	if prefix == "" {
		prefix = "jeogram_"
	}
	if !strings.HasSuffix(prefix, "_") {
		prefix += "_"
	}
	return prefix + callID
}

// HasActiveParticipants reports whether the call's LiveKit room currently has
// connected participants. Errors are treated as "not active".
func (s *Service) HasActiveParticipants(ctx context.Context, callID string) bool {
	if s == nil || s.serverURL == "" {
		return false
	}
	participants, err := s.ListParticipants(ctx, s.RoomName(callID))
	if err != nil {
		return false
	}
	return len(participants) > 0
}

func (s *Service) broadcastCallEvent(ctx context.Context, chatID, eventType string, payload interface{}) {
	if s.broadcaster == nil || chatID == "" {
		return
	}
	participants, err := s.chats.Participants(ctx, chatID)
	if err != nil || len(participants) == 0 {
		return
	}
	s.broadcaster.SendToUsers(participants, ws.Outbound{Type: eventType, Payload: payload})
}

// ICEServers returns STUN/TURN servers for the WebRTC media path.
func (s *Service) ICEServers() []map[string]interface{} {
	servers := make([]map[string]interface{}, 0)
	for _, srv := range s.rtc.STUNServers {
		servers = append(servers, map[string]interface{}{"urls": srv})
	}
	for _, srv := range s.rtc.TURNServers {
		servers = append(servers, map[string]interface{}{
			"urls":       srv,
			"username":   s.rtc.TURNUser,
			"credential": s.rtc.TURNPassword,
		})
	}
	if len(servers) == 0 {
		servers = append(servers, map[string]interface{}{"urls": "stun:stun.l.google.com:19302"})
	}
	return servers
}

// Room represents a LiveKit room (Twirp JSON).
type Room struct {
	SID              string `json:"sid"`
	Name             string `json:"name"`
	CreationTime     string `json:"creation_time"`
	CreationTimeMs   string `json:"creation_time_ms"`
	EmptyTimeout     int    `json:"empty_timeout"`
	DepartureTimeout int    `json:"departure_timeout"`
	MaxParticipants  int    `json:"max_participants"`
	NumParticipants  int    `json:"num_participants"`
	Metadata         string `json:"metadata"`
	ActiveRecording  bool   `json:"active_recording"`
}

// Participant represents a room participant (Twirp JSON).
type Participant struct {
	Identity string      `json:"identity"`
	SID      string      `json:"sid"`
	State    string      `json:"state"`
	JoinedAt string      `json:"joined_at"`
	Tracks   []TrackInfo `json:"tracks"`
}

// TrackInfo describes a published track of a participant.
type TrackInfo struct {
	SID   string `json:"sid"`
	Type  string `json:"type"`
	Muted bool   `json:"muted"`
}

func (s *Service) CreateCallWithLiveKit(ctx context.Context, initiator, chatID string, callType domain.CallType, isGroup bool) (*domain.Call, string, error) {
	ok, err := s.chats.IsParticipant(ctx, chatID, initiator)
	if err != nil {
		return nil, "", err
	}
	if !ok {
		return nil, "", domain.ErrForbidden
	}
	c := &domain.Call{ChatID: chatID, Initiator: initiator, Type: callType, Mode: domain.CallModePeer}
	if isGroup {
		c.Mode = domain.CallModeGroup
	}
	if err := s.repo.Create(ctx, c); err != nil {
		return nil, "", err
	}
	room, err := s.CreateRoom(ctx, c.ID, isGroup)
	if err != nil {
		log.Error().Err(err).Str("call", c.ID).Msg("failed to create livekit room")
		_ = s.repo.Finish(ctx, c.ID, domain.CallStatusEnded, "", "livekit_error")
		return nil, "", fmt.Errorf("%w: %v", ErrLiveKitUnavailable, err)
	}
	roomName := s.RoomName(c.ID)
	if room != nil && room.Name != "" {
		roomName = room.Name
	}
	s.broadcastCallEvent(ctx, c.ChatID, "call.started", map[string]interface{}{
		"call":         c,
		"call_id":      c.ID,
		"chat_id":      c.ChatID,
		"initiator":    c.Initiator,
		"initiator_id": c.Initiator,
		"room_name":    roomName,
	})
	return c, roomName, nil
}

func (s *Service) EndCallWithLiveKit(ctx context.Context, callID, userID string) error {
	_, err := s.EndCallDetails(ctx, callID, userID)
	return err
}

// EndCallDetails terminates or declines a LiveKit call. Any participant of
// the call's chat may end it (non-initiator => reason "declined"), repeated
// calls are idempotent. The LiveKit room is deleted on a best-effort basis.
func (s *Service) EndCallDetails(ctx context.Context, callID, userID string) (*domain.Call, error) {
	call, err := s.repo.Get(ctx, callID)
	if err != nil {
		return nil, err
	}
	ok, err := s.chats.IsParticipant(ctx, call.ChatID, userID)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, domain.ErrForbidden
	}
	if call.Status != domain.CallStatusActive {
		return call, nil
	}
	reason := "ended"
	if userID != call.Initiator {
		reason = "declined"
	}
	if err := s.DeleteRoom(ctx, s.RoomName(callID)); err != nil {
		log.Warn().Err(err).Str("call", callID).Msg("failed to delete livekit room")
	}
	if err := s.repo.Finish(ctx, callID, domain.CallStatusEnded, userID, reason); err != nil {
		return nil, err
	}
	now := time.Now()
	call.Status = domain.CallStatusEnded
	call.EndedBy = userID
	call.EndReason = reason
	call.EndedAt = &now
	s.broadcastCallEvent(ctx, call.ChatID, "call.ended", map[string]interface{}{
		"call_id":  call.ID,
		"chat_id":  call.ChatID,
		"status":   string(call.Status),
		"ended_by": call.EndedBy,
		"ended_at": now.UTC().Format(time.RFC3339),
		"reason":   reason,
	})
	return call, nil
}

func (s *Service) JoinRoom(ctx context.Context, callID, userID string) (string, string, error) {
	call, err := s.repo.Get(ctx, callID)
	if err != nil {
		return "", "", err
	}
	ok, err := s.chats.IsParticipant(ctx, call.ChatID, userID)
	if err != nil {
		return "", "", err
	}
	if !ok {
		return "", "", domain.ErrForbidden
	}
	if call.Status != domain.CallStatusActive {
		return "", "", domain.ErrCallNotActive
	}
	roomName := s.RoomName(callID)
	token := s.GenerateAccessToken(roomName, userID)
	return token, roomName, nil
}

func (s *Service) RecordingEnabled() bool { return s.rtc.RecordingEnabled }
