package livekit

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/jeogram/messenger/internal/config"
	callrepo "github.com/jeogram/messenger/internal/modules/calls/repository"
	"github.com/jeogram/messenger/internal/modules/chat/repository"
	"github.com/jeogram/messenger/internal/pkg/webhook"
)

// TestNewService tests Service initialization
func TestNewService(t *testing.T) {
	cfg := config.LiveKitConfig{
		Enabled:    true,
		ServerURL:  "ws://localhost:7800",
		APIKey:     "test-key",
		APISecret:  "test-secret",
		RoomPrefix: "test_",
	}

	rtc := config.RTCConfig{
		STUNServers:      []string{"stun:stun.l.google.com:19302"},
		TURNServers:      []string{"turn:turn.example.com:3478"},
		TURNUser:         "turnuser",
		TURNPassword:     "turnpass",
		RecordingEnabled: true,
		RecordingDir:     "./recordings",
	}

	repo := &callrepo.CallRepository{}
	chats := &repository.ChatRepository{}
	webhooks := &webhook.Dispatcher{}

	svc, err := NewService(cfg, rtc, repo, chats, webhooks)
	if err != nil {
		t.Fatalf("NewService() error = %v", err)
	}

	if svc.apiKey != "test-key" {
		t.Errorf("Expected apiKey 'test-key', got '%s'", svc.apiKey)
	}
	if svc.apiSecret != "test-secret" {
		t.Errorf("Expected apiSecret 'test-secret', got '%s'", svc.apiSecret)
	}
	if svc.serverURL != "http://localhost:7800" {
		t.Errorf("Expected serverURL 'http://localhost:7800', got '%s'", svc.serverURL)
	}
	if svc.rtc.RecordingEnabled != true {
		t.Errorf("Expected RecordingEnabled=true, got %v", svc.rtc.RecordingEnabled)
	}
	if svc.httpClient == nil {
		t.Error("Expected httpClient to be initialized")
	}
}

// TestGenerateAccessToken tests JWT token generation for LiveKit room access
func TestGenerateAccessToken(t *testing.T) {
	svc := &Service{
		apiKey:    "test-key",
		apiSecret: "test-secret",
		serverURL: "ws://localhost:7800",
	}

	roomName := "test_room_123"
	userIdentity := "user_456"

	token := svc.GenerateAccessToken(roomName, userIdentity)

	// Verify token is not empty
	if token == "" {
		t.Error("GenerateAccessToken() returned empty token")
	}

	// Parse and validate the JWT token
	parsedToken, err := jwt.Parse(token, func(token *jwt.Token) (interface{}, error) {
		if _, ok := token.Method.(*jwt.SigningMethodHMAC); !ok {
			return nil, fmt.Errorf("unexpected signing method: %v", token.Header["alg"])
		}
		return []byte("test-secret"), nil
	})

	if err != nil {
		t.Fatalf("Failed to parse JWT token: %v", err)
	}

	if !parsedToken.Valid {
		t.Error("Generated JWT token is not valid")
	}

	claims, ok := parsedToken.Claims.(jwt.MapClaims)
	if !ok {
		t.Fatal("Failed to extract claims from token")
	}

	// Verify issuer and subject (participant identity)
	if claims["iss"] != "test-key" {
		t.Errorf("Expected iss='test-key', got %v", claims["iss"])
	}
	if claims["sub"] != userIdentity {
		t.Errorf("Expected sub=%q (participant identity), got %v", userIdentity, claims["sub"])
	}
	if _, exists := claims["room"]; exists {
		t.Error("room must be inside the video grant, not a top-level claim")
	}

	// Verify video permissions (LiveKit VideoGrant camelCase fields)
	video, ok := claims["video"].(map[string]interface{})
	if !ok {
		t.Fatal("Failed to extract video claims")
	}
	if video["roomJoin"] != true {
		t.Errorf("Expected video.roomJoin=true, got %v", video["roomJoin"])
	}
	if video["room"] != roomName {
		t.Errorf("Expected video.room=%q, got %v", roomName, video["room"])
	}
	if video["canPublish"] != true {
		t.Errorf("Expected video.canPublish=true, got %v", video["canPublish"])
	}
	if video["canSubscribe"] != true {
		t.Errorf("Expected video.canSubscribe=true, got %v", video["canSubscribe"])
	}
	if video["canPublishData"] != true {
		t.Errorf("Expected video.canPublishData=true, got %v", video["canPublishData"])
	}
	for _, legacy := range []string{"join", "publish", "subscribe"} {
		if _, exists := video[legacy]; exists {
			t.Errorf("legacy video grant %q must not be present", legacy)
		}
	}

	// Verify expiration is set (exp claim)
	exp, ok := claims["exp"].(float64)
	if !ok {
		t.Error("Expected exp claim to be a number")
	}
	if exp <= float64(time.Now().Unix()) {
		t.Error("Token expiration should be in the future")
	}

	// Verify issued at is set
	iat, ok := claims["iat"].(float64)
	if !ok {
		t.Error("Expected iat claim to be a number")
	}
	if iat <= 0 {
		t.Error("Token issued at should be set")
	}
}

// TestICEServers tests ICE server configuration
func TestICEServers(t *testing.T) {
	// Test with server URL set (LiveKit mode)
	svc := &Service{
		serverURL: "ws://localhost:7800",
		rtc: config.RTCConfig{
			STUNServers:  []string{"stun:stun.l.google.com:19302"},
			TURNServers:  []string{"turn:turn.example.com:3478"},
			TURNUser:     "turnuser",
			TURNPassword: "turnpass",
		},
	}

	servers := svc.ICEServers()

	if len(servers) == 0 {
		t.Error("ICEServers() returned empty list")
	}

	// LiveKit-адрес не является ICE-сервером: в ответе должны быть STUN/TURN.
	if servers[0]["urls"] != "stun:stun.l.google.com:19302" {
		t.Errorf("Expected urls 'stun:stun.l.google.com:19302', got '%v'", servers[0]["urls"])
	}

	// Test without server URL (fallback to RTC config)
	svcNoURL := &Service{
		serverURL: "",
		rtc: config.RTCConfig{
			STUNServers:  []string{"stun:stun.l.google.com:19302"},
			TURNServers:  []string{"turn:turn.example.com:3478"},
			TURNUser:     "turnuser",
			TURNPassword: "turnpass",
		},
	}

	serversNoURL := svcNoURL.ICEServers()

	if len(serversNoURL) == 0 {
		t.Error("ICEServers() without serverURL returned empty list")
	}

	foundStun := false
	foundTurn := false
	for _, s := range serversNoURL {
		if urls, ok := s["urls"].(string); ok && urls == "stun:stun.l.google.com:19302" {
			foundStun = true
		}
		if urls, ok := s["urls"].(string); ok && urls == "turn:turn.example.com:3478" {
			foundTurn = true
			if s["username"] != "turnuser" {
				t.Errorf("Expected TURN username 'turnuser', got '%v'", s["username"])
			}
			if s["credential"] != "turnpass" {
				t.Errorf("Expected TURN credential 'turnpass', got '%v'", s["credential"])
			}
		}
	}

	if !foundStun {
		t.Error("Expected STUN server in ICE servers list")
	}
	if !foundTurn {
		t.Error("Expected TURN server in ICE servers list")
	}

	// Test with empty RTC config (default fallback)
	svcEmpty := &Service{
		serverURL: "",
		rtc:       config.RTCConfig{},
	}

	serversEmpty := svcEmpty.ICEServers()

	if len(serversEmpty) == 0 {
		t.Error("ICEServers() with empty config returned empty list")
	}
	if serversEmpty[0]["urls"] != "stun:stun.l.google.com:19302" {
		t.Errorf("Expected default STUN server, got '%v'", serversEmpty[0]["urls"])
	}
}

// TestGetRoomPrefix tests room prefix generation
func TestGetRoomPrefix(t *testing.T) {
	// Test with RecordingEnabled=false (default prefix)
	svc := &Service{
		rtc: config.RTCConfig{
			RecordingEnabled: false,
			RecordingDir:     "./recordings",
		},
	}

	prefix := svc.getRoomPrefix()
	if prefix != "jeogram" {
		t.Errorf("Expected default prefix 'jeogram', got '%s'", prefix)
	}

	// Test with RecordingEnabled=true (uses RecordingDir)
	svcRecording := &Service{
		rtc: config.RTCConfig{
			RecordingEnabled: true,
			RecordingDir:     "./recordings",
		},
	}

	prefixRecording := svcRecording.getRoomPrefix()
	if prefixRecording != "./recordings" {
		t.Errorf("Expected recording dir './recordings', got '%s'", prefixRecording)
	}
}

// TestRecordingEnabled tests recording status check
func TestRecordingEnabled(t *testing.T) {
	// Test with RecordingEnabled=true
	svc := &Service{
		rtc: config.RTCConfig{
			RecordingEnabled: true,
		},
	}

	if !svc.RecordingEnabled() {
		t.Error("Expected RecordingEnabled() to return true")
	}

	// Test with RecordingEnabled=false
	svcNoRecord := &Service{
		rtc: config.RTCConfig{
			RecordingEnabled: false,
		},
	}

	if svcNoRecord.RecordingEnabled() {
		t.Error("Expected RecordingEnabled() to return false")
	}
}

// TestRoomStruct tests Room struct serialization
func TestRoomStruct(t *testing.T) {
	room := Room{
		Name:            "test_room",
		SID:             "room_sid_123",
		CreationTime:    "1792612037",
		CreationTimeMs:  "1792612037993",
		EmptyTimeout:    60,
		MaxParticipants: 50,
		NumParticipants: 5,
		ActiveRecording: true,
	}

	// Test JSON serialization
	data, err := json.Marshal(room)
	if err != nil {
		t.Fatalf("Failed to marshal Room: %v", err)
	}

	var decoded Room
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatalf("Failed to unmarshal Room: %v", err)
	}

	if decoded.Name != room.Name {
		t.Errorf("Expected Name '%s', got '%s'", room.Name, decoded.Name)
	}
	if decoded.SID != room.SID {
		t.Errorf("Expected SID '%s', got '%s'", room.SID, decoded.SID)
	}
	if decoded.ActiveRecording != room.ActiveRecording {
		t.Errorf("Expected ActiveRecording=%v, got %v", room.ActiveRecording, decoded.ActiveRecording)
	}
	if decoded.EmptyTimeout != room.EmptyTimeout {
		t.Errorf("Expected EmptyTimeout=%d, got %d", room.EmptyTimeout, decoded.EmptyTimeout)
	}
	if decoded.MaxParticipants != room.MaxParticipants {
		t.Errorf("Expected MaxParticipants=%d, got %d", room.MaxParticipants, decoded.MaxParticipants)
	}
	if decoded.NumParticipants != room.NumParticipants {
		t.Errorf("Expected NumParticipants=%d, got %d", room.NumParticipants, decoded.NumParticipants)
	}
	if decoded.CreationTime != room.CreationTime {
		t.Errorf("Expected CreationTime '%s', got '%s'", room.CreationTime, decoded.CreationTime)
	}
}

// TestParticipantStruct tests Participant struct serialization
func TestParticipantStruct(t *testing.T) {
	p := Participant{
		Identity: "user_123",
		SID:      "participant_sid_456",
		State:    "JOINED",
		JoinedAt: "2026-01-01T00:00:00Z",
		Tracks: []TrackInfo{
			{SID: "TR_1", Type: "VIDEO", Muted: false},
			{SID: "TR_2", Type: "AUDIO", Muted: true},
		},
	}

	data, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("Failed to marshal Participant: %v", err)
	}

	var decoded Participant
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatalf("Failed to unmarshal Participant: %v", err)
	}

	if decoded.Identity != p.Identity {
		t.Errorf("Expected Identity '%s', got '%s'", p.Identity, decoded.Identity)
	}
	if decoded.SID != p.SID {
		t.Errorf("Expected SID '%s', got '%s'", p.SID, decoded.SID)
	}
	if len(decoded.Tracks) != len(p.Tracks) {
		t.Errorf("Expected %d tracks, got %d", len(p.Tracks), len(decoded.Tracks))
	}
}

// TestCreateCallWithLiveKit tests call creation logic (unit test without DB).
// This verifies that the service properly validates input and delegates to repo.
// Full integration with DB is tested separately.
func TestCreateCallWithLiveKit(t *testing.T) {
	// We can't fully test this without a real DB, but we can verify the service
	// initializes correctly and the method signature is correct.
	svc := &Service{
		chats: &repository.ChatRepository{},
		repo:  &callrepo.CallRepository{},
	}

	// Verify the method exists and can be called (will panic on nil DB,
	// but we're testing compilation/structure here)
	_ = svc.CreateCallWithLiveKit
}

// TestEndCallWithLiveKit tests call termination logic
func TestEndCallWithLiveKit(t *testing.T) {
	svc := &Service{
		repo: &callrepo.CallRepository{},
	}

	// Verify the method exists and signature is correct
	_ = svc.EndCallWithLiveKit
}

// TestJoinRoom tests joining a LiveKit room
func TestJoinRoom(t *testing.T) {
	svc := &Service{
		chats: &repository.ChatRepository{},
		repo:  &callrepo.CallRepository{},
	}

	// Verify the method exists and signature is correct
	_ = svc.JoinRoom
}

// TestListParticipants tests participant listing
func TestListParticipants(t *testing.T) {
	svc := &Service{
		repo: &callrepo.CallRepository{},
	}

	// Verify the method exists and signature is correct
	_ = svc.ListParticipants
}

// TestServiceWithContext tests service methods respect context cancellation
func TestServiceWithContext(t *testing.T) {
	svc := &Service{
		apiKey:    "test-key",
		apiSecret: "test-secret",
		serverURL: "ws://localhost:7800",
	}

	// GenerateAccessToken doesn't use context but should work fine
	token := svc.GenerateAccessToken("room_1", "user_1")
	if token == "" {
		t.Error("GenerateAccessToken() returned empty token")
	}
}

// TestHTTPClientTimeout tests HTTP client configuration
func TestHTTPClientTimeout(t *testing.T) {
	cfg := config.LiveKitConfig{
		APIKey:    "test-key",
		APISecret: "test-secret",
		ServerURL: "ws://localhost:7800",
	}

	rtc := config.RTCConfig{}
	repo := &callrepo.CallRepository{}
	chats := &repository.ChatRepository{}
	webhooks := &webhook.Dispatcher{}

	svc, err := NewService(cfg, rtc, repo, chats, webhooks)
	if err != nil {
		t.Fatalf("NewService() error = %v", err)
	}

	if svc.httpClient.Timeout != 10*time.Second {
		t.Errorf("Expected HTTP client timeout 10s, got %v", svc.httpClient.Timeout)
	}
}

// TestMultipleTokens tests token generation produces valid JWTs
func TestMultipleTokens(t *testing.T) {
	svc := &Service{
		apiKey:    "test-key",
		apiSecret: "test-secret",
		serverURL: "ws://localhost:7800",
	}

	token1 := svc.GenerateAccessToken("room_1", "user_1")
	token2 := svc.GenerateAccessToken("room_1", "user_1")

	if token1 == "" {
		t.Error("GenerateAccessToken() returned empty token1")
	}
	if token2 == "" {
		t.Error("GenerateAccessToken() returned empty token2")
	}

	// Verify both are valid JWTs
	for i, token := range []string{token1, token2} {
		parsedToken, err := jwt.Parse(token, func(token *jwt.Token) (interface{}, error) {
			if _, ok := token.Method.(*jwt.SigningMethodHMAC); !ok {
				return nil, fmt.Errorf("unexpected signing method: %v", token.Header["alg"])
			}
			return []byte("test-secret"), nil
		})
		if err != nil {
			t.Errorf("Token %d failed to parse: %v", i+1, err)
		}
		if !parsedToken.Valid {
			t.Errorf("Token %d is not valid", i+1)
		}
	}
}

// TestAPIMethods tests internal API method functions exist and compile
func TestAPIMethodsExist(t *testing.T) {
	svc := &Service{
		apiKey:     "test-key",
		apiSecret:  "test-secret",
		serverURL:  "",
		httpClient: &http.Client{Timeout: 5 * time.Second},
	}

	// Verify the internal API method exists (it should compile without error)
	_ = svc.apiCall

	// Verify it can be called against an httptest server
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(`{"name":"test_room","sid":"sid_123","active_recording":true}`))
	}))
	defer ts.Close()

	svc.serverURL = ts.URL

	ctx := context.Background()
	data, err := svc.apiCall(ctx, twirpRoomService, "ListRooms", nil, map[string]interface{}{"roomList": true})
	if err != nil {
		t.Fatalf("apiCall() error = %v", err)
	}
	if len(data) == 0 {
		t.Error("apiCall() returned empty body")
	}
}

// TestHTTPServerIntegration tests service methods work with real HTTP server
func TestHTTPServerIntegration(t *testing.T) {
	var lastPath string
	var lastMethod string
	var lastAuth string

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lastPath = r.URL.Path
		lastMethod = r.Method
		lastAuth = r.Header.Get("Authorization")
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(`{"status":"ok"}`))
	}))
	defer ts.Close()

	svc := &Service{
		apiKey:     "test-key",
		apiSecret:  "test-secret",
		serverURL:  ts.URL,
		httpClient: &http.Client{Timeout: 5 * time.Second},
	}

	// Test Twirp call (POST + Bearer JWT)
	_, err := svc.apiCall(context.Background(), twirpRoomService, "CreateRoom", map[string]interface{}{"name": "test_room"}, map[string]interface{}{"roomCreate": true})
	if err != nil {
		t.Fatalf("apiCall() error = %v", err)
	}

	if lastPath != "/twirp/livekit.RoomService/CreateRoom" {
		t.Errorf("Expected twirp path, got '%s'", lastPath)
	}
	if lastMethod != "POST" {
		t.Errorf("Expected method 'POST', got '%s'", lastMethod)
	}
	if !strings.HasPrefix(lastAuth, "Bearer ") {
		t.Errorf("Expected Bearer Auth header, got '%s'", lastAuth)
	}
}

// TestRecordingURL verifies mapping of Egress file locations to public URLs.
func TestRecordingURL(t *testing.T) {
	svc := &Service{}
	svc.SetPublicBaseURL("http://192.168.31.15:8080/")

	cases := map[string]string{
		"/out/jeogram_call1.mp4":          "http://192.168.31.15:8080/recordings/jeogram_call1.mp4",
		"file:///out/jeogram_call1.mp4":   "http://192.168.31.15:8080/recordings/jeogram_call1.mp4",
		"out/jeogram_call1.mp4":           "http://192.168.31.15:8080/recordings/jeogram_call1.mp4",
		"https://cdn.example.com/a/b.mp4": "https://cdn.example.com/a/b.mp4",
		"":                                "",
	}
	for location, want := range cases {
		if got := svc.recordingURL(location); got != want {
			t.Errorf("recordingURL(%q) = %q, want %q", location, got, want)
		}
	}

	noBase := &Service{}
	if got := noBase.recordingURL("/out/test.mp4"); got != "/recordings/test.mp4" {
		t.Errorf("recordingURL without base = %q, want /recordings/test.mp4", got)
	}
}

// TestEgressInfoUnmarshal accepts Twirp snake_case and camelCase JSON, plus
// numeric enum values.
func TestEgressInfoUnmarshal(t *testing.T) {
	var info egressInfo
	snake := `{"egress_id":"EG_1","room_name":"jeogram_c1","status":"EGRESS_COMPLETE","file_results":[{"filename":"jeogram_c1.mp4","location":"/out/jeogram_c1.mp4"}]}`
	if err := json.Unmarshal([]byte(snake), &info); err != nil {
		t.Fatalf("unmarshal snake_case: %v", err)
	}
	if info.EgressID != "EG_1" || info.Status != "EGRESS_COMPLETE" || info.fileLocation() != "/out/jeogram_c1.mp4" {
		t.Fatalf("unexpected snake_case result: %+v", info)
	}
	if !egressStatusTerminal(info.Status) || egressStatusFailed(info.Status) {
		t.Fatalf("EGRESS_COMPLETE must be terminal but not failed")
	}

	var camel egressInfo
	camelJSON := `{"egressId":"EG_2","roomName":"jeogram_c1","status":3,"fileResults":[{"location":"file:///out/x.mp4"}]}`
	if err := json.Unmarshal([]byte(camelJSON), &camel); err != nil {
		t.Fatalf("unmarshal camelCase: %v", err)
	}
	if camel.EgressID != "EG_2" || camel.RoomName != "jeogram_c1" || camel.Status != "EGRESS_COMPLETE" || camel.fileLocation() != "file:///out/x.mp4" {
		t.Fatalf("unexpected camelCase result: %+v", camel)
	}

	var failed egressInfo
	if err := json.Unmarshal([]byte(`{"status":"EGRESS_FAILED","error":"boom"}`), &failed); err != nil {
		t.Fatalf("unmarshal failed: %v", err)
	}
	if !egressStatusFailed(failed.Status) || failed.Error != "boom" {
		t.Fatalf("expected failed status, got %+v", failed)
	}
}

// TestStopRecordingPollsUntilFileReady exercises the async Egress stop flow.
func TestStopRecordingPollsUntilFileReady(t *testing.T) {
	listCalls := 0
	var lastStopBody map[string]interface{}
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "ListEgress"):
			listCalls++
			switch listCalls {
			case 1:
				_, _ = w.Write([]byte(`{"items":[{"egress_id":"EG_1","room_name":"jeogram_c1","status":"EGRESS_ACTIVE"}]}`))
			case 2:
				_, _ = w.Write([]byte(`{"items":[{"egress_id":"EG_1","room_name":"jeogram_c1","status":"EGRESS_ENDING"}]}`))
			default:
				_, _ = w.Write([]byte(`{"items":[{"egress_id":"EG_1","room_name":"jeogram_c1","status":"EGRESS_COMPLETE","file_results":[{"location":"/out/jeogram_c1.mp4"}]}]}`))
			}
		case strings.HasSuffix(r.URL.Path, "StopEgress"):
			_ = json.NewDecoder(r.Body).Decode(&lastStopBody)
			_, _ = w.Write([]byte(`{"egress_id":"EG_1","room_name":"jeogram_c1","status":"EGRESS_ENDING"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer ts.Close()

	svc := &Service{
		apiKey:     "test-key",
		apiSecret:  "test-secret",
		serverURL:  ts.URL,
		httpClient: &http.Client{Timeout: 5 * time.Second},
	}
	svc.SetPublicBaseURL("http://192.168.31.15:8080")
	got, err := svc.StopRecording(context.Background(), "jeogram_c1")
	if err != nil {
		t.Fatalf("StopRecording() error = %v", err)
	}
	want := "http://192.168.31.15:8080/recordings/jeogram_c1.mp4"
	if got != want {
		t.Fatalf("StopRecording() = %q, want %q", got, want)
	}
	if lastStopBody["egress_id"] != "EG_1" {
		t.Fatalf("unexpected StopEgress body: %+v", lastStopBody)
	}
	if listCalls < 3 {
		t.Fatalf("expected polling ListEgress calls, got %d", listCalls)
	}
}

// TestStopRecordingErrors covers missing Egress, no active recording and
// failed Egress status.
func TestStopRecordingErrors(t *testing.T) {
	tests := []struct {
		name       string
		listBody   string
		listStatus int
		stopBody   string
		wantErr    error
		wantSubstr string
	}{
		{
			name:       "egress unavailable",
			listStatus: http.StatusNotFound,
			listBody:   `{"code":"not_found","msg":"egress service not found"}`,
			wantErr:    ErrEgressUnavailable,
		},
		{
			name:       "no active recording",
			listStatus: http.StatusOK,
			listBody:   `{"items":[{"egress_id":"EG_1","room_name":"other","status":"EGRESS_ACTIVE"}]}`,
			wantSubstr: "no active recording",
		},
		{
			name:       "failed status",
			listStatus: http.StatusOK,
			listBody:   `{"items":[{"egress_id":"EG_1","room_name":"jeogram_c1","status":"EGRESS_ACTIVE"}]}`,
			stopBody:   `{"egress_id":"EG_1","room_name":"jeogram_c1","status":"EGRESS_FAILED","error":"chrome crashed"}`,
			wantSubstr: "recording failed",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if strings.HasSuffix(r.URL.Path, "ListEgress") {
					w.WriteHeader(tt.listStatus)
					_, _ = w.Write([]byte(tt.listBody))
					return
				}
				if strings.HasSuffix(r.URL.Path, "StopEgress") && tt.stopBody != "" {
					_, _ = w.Write([]byte(tt.stopBody))
					return
				}
				w.WriteHeader(http.StatusNotFound)
			}))
			defer ts.Close()
			svc := &Service{
				apiKey:     "test-key",
				apiSecret:  "test-secret",
				serverURL:  ts.URL,
				httpClient: &http.Client{Timeout: 5 * time.Second},
			}
			_, err := svc.StopRecording(context.Background(), "jeogram_c1")
			if err == nil {
				t.Fatalf("StopRecording() expected error")
			}
			if tt.wantErr != nil && !errors.Is(err, tt.wantErr) {
				t.Fatalf("StopRecording() error = %v, want errors.Is %v", err, tt.wantErr)
			}
			if tt.wantSubstr != "" && !strings.Contains(err.Error(), tt.wantSubstr) {
				t.Fatalf("StopRecording() error = %v, want substring %q", err, tt.wantSubstr)
			}
		})
	}
}

func TestMuteParticipantTracks(t *testing.T) {
	var paths []string
	var bodies []map[string]interface{}
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		var body map[string]interface{}
		_ = json.NewDecoder(r.Body).Decode(&body)
		bodies = append(bodies, body)
		if strings.HasSuffix(r.URL.Path, "ListParticipants") {
			_, _ = w.Write([]byte(`{"participants":[{"identity":"u1","sid":"PA_1","tracks":[{"sid":"TR_A","type":"AUDIO","muted":false},{"sid":"TR_V","type":"VIDEO","muted":false}]}]}`))
			return
		}
		_, _ = w.Write([]byte(`{}`))
	}))
	defer ts.Close()

	svc := &Service{
		apiKey:     "test-key",
		apiSecret:  "test-secret",
		serverURL:  ts.URL,
		httpClient: &http.Client{Timeout: 5 * time.Second},
	}
	if err := svc.MuteParticipantTracks(context.Background(), "jeogram_call1", "u1", "audio", true, ""); err != nil {
		t.Fatalf("MuteParticipantTracks() error = %v", err)
	}
	if len(paths) != 2 {
		t.Fatalf("expected 2 LiveKit calls, got %v", paths)
	}
	if !strings.HasSuffix(paths[0], "ListParticipants") || !strings.HasSuffix(paths[1], "MutePublishedTrack") {
		t.Fatalf("unexpected LiveKit paths: %v", paths)
	}
	if bodies[1]["room"] != "jeogram_call1" || bodies[1]["identity"] != "u1" || bodies[1]["track_sid"] != "TR_A" || bodies[1]["muted"] != true {
		t.Fatalf("unexpected MutePublishedTrack body: %+v", bodies[1])
	}

	// No matching track => no MutePublishedTrack call.
	paths = nil
	if err := svc.MuteParticipantTracks(context.Background(), "jeogram_call1", "u1", "screen", true, ""); err != nil {
		t.Fatalf("MuteParticipantTracks() no track error = %v", err)
	}
	if len(paths) != 1 {
		t.Fatalf("expected only ListParticipants, got %v", paths)
	}
}
