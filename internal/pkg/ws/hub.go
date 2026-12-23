package ws

import (
	"encoding/json"
	"net/http"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"github.com/jeogram/messenger/internal/pkg/middleware"
	"github.com/rs/zerolog/log"
)

var upgrader = websocket.Upgrader{
	ReadBufferSize:  1024,
	WriteBufferSize: 1024,
	CheckOrigin:     func(r *http.Request) bool { return true }, // configure in prod
}

// Outbound is a message pushed to connected clients.
type Outbound struct {
	Type    string      `json:"type"`
	Payload interface{} `json:"payload"`
}

// Client is a single websocket connection for a user.
type Client struct {
	UserID string
	connMu sync.Mutex
	conn   *websocket.Conn
	closed bool
	send   chan []byte
}

func (c *Client) setConn(conn *websocket.Conn) bool {
	c.connMu.Lock()
	defer c.connMu.Unlock()
	if c.closed {
		return false
	}
	c.conn = conn
	return true
}

func (c *Client) closeConn() {
	c.connMu.Lock()
	c.closed = true
	conn := c.conn
	c.connMu.Unlock()
	if conn != nil {
		_ = conn.Close()
	}
}

// Hub fans out real-time events to connected users. It is the delivery layer
// that the notification service uses after consuming Kafka events.
type Hub struct {
	mu         sync.RWMutex
	clients    map[string][]*Client
	statuses   map[string]string
	unregister chan *Client
	broadcast  chan broadcastMsg
	onPresence func(userID string, online bool)
}

type broadcastMsg struct {
	UserIDs []string
	Data    []byte
}

// NewHub creates and returns a Hub. Call Run in a goroutine.
func NewHub() *Hub {
	return &Hub{
		clients:    make(map[string][]*Client),
		statuses:   make(map[string]string),
		unregister: make(chan *Client),
		broadcast:  make(chan broadcastMsg, 256),
	}
}

// Run starts the hub event loop.
func (h *Hub) Run() {
	for {
		select {
		case c := <-h.unregister:
			h.removeClient(c)
		case msg := <-h.broadcast:
			h.mu.RLock()
			targets := map[string][]*Client{}
			for _, uid := range msg.UserIDs {
				if cls, ok := h.clients[uid]; ok {
					targets[uid] = cls
				}
			}
			h.mu.RUnlock()
			for _, cls := range targets {
				for _, cl := range cls {
					select {
					case cl.send <- msg.Data:
					default:
						// Slow consumer: closing the connection makes readPump
						// unregister the client; never close send while other
						// broadcasts may still reference this client.
						cl.closeConn()
					}
				}
			}
		}
	}
}

// SetPresenceHook подключает обработчик появления/исчезновения пользователя
// в сети. Сервер использует его, чтобы рассылать событие presence контактам.
func (h *Hub) SetPresenceHook(fn func(userID string, online bool)) {
	h.mu.Lock()
	h.onPresence = fn
	h.mu.Unlock()
}

// notifyPresence вызывает обработчик presence (в отдельной горутине).
func (h *Hub) notifyPresence(userID string, online bool) {
	h.mu.RLock()
	fn := h.onPresence
	h.mu.RUnlock()
	if fn == nil {
		return
	}
	go fn(userID, online)
}

// OnlineUserIDs returns the set of currently connected user IDs.
func (h *Hub) OnlineUserIDs() []string {
	h.mu.RLock()
	defer h.mu.RUnlock()
	ids := make([]string, 0, len(h.clients))
	for uid := range h.clients {
		ids = append(ids, uid)
	}
	return ids
}

// IsOnline reports whether the user has at least one active connection.
func (h *Hub) IsOnline(userID string) bool {
	h.mu.RLock()
	defer h.mu.RUnlock()
	_, ok := h.clients[userID]
	return ok
}

// SetStatus сохраняет пользовательский статус присутствия (online|dnd|invisible)
// и оповещает текущие соединения пользователя событием user.status.
func (h *Hub) SetStatus(userID, status string) {
	h.mu.Lock()
	h.statuses[userID] = status
	h.mu.Unlock()
	h.SendToUsers([]string{userID}, Outbound{
		Type:    "user.status",
		Payload: map[string]interface{}{"user_id": userID, "status": status},
	})
}

// PresenceStatus возвращает статус присутствия пользователя. Для неподключённых —
// "offline". Для подключённых без явного статуса — "online".
func (h *Hub) PresenceStatus(userID string) string {
	h.mu.RLock()
	defer h.mu.RUnlock()
	if _, ok := h.clients[userID]; !ok {
		return "offline"
	}
	if s, ok := h.statuses[userID]; ok {
		return s
	}
	return "online"
}

// OnlineFriends возвращает подключённых контактов, чей статус не "invisible".
func (h *Hub) OnlineFriends(contacts []string) []map[string]string {
	h.mu.RLock()
	out := make([]map[string]string, 0, len(contacts))
	for _, id := range contacts {
		if _, ok := h.clients[id]; !ok {
			continue
		}
		st := "online"
		if s, ok := h.statuses[id]; ok {
			st = s
		}
		if st == "invisible" {
			continue
		}
		out = append(out, map[string]string{"user_id": id, "status": st})
	}
	h.mu.RUnlock()
	return out
}

// SendToUsers delivers a payload to all connections of the given users.
func (h *Hub) SendToUsers(userIDs []string, payload Outbound) {
	data, err := json.Marshal(payload)
	if err != nil {
		return
	}
	h.broadcast <- broadcastMsg{UserIDs: userIDs, Data: data}
}

// Handler upgrades the connection and registers the user with the hub.
func (h *Hub) Handler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		userID := middleware.UserID(r)
		if userID == "" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		client := &Client{UserID: userID, send: make(chan []byte, 64)}
		// Register before the HTTP upgrade completes: the client's Dial only
		// returns after the 101 response, so any event emitted immediately
		// after connecting is queued instead of racing with registration.
		h.mu.Lock()
		first := len(h.clients[userID]) == 0
		h.clients[userID] = append(h.clients[userID], client)
		h.mu.Unlock()
		if first {
			h.notifyPresence(userID, true)
		}
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			log.Error().Err(err).Msg("ws upgrade failed")
			h.removeClient(client)
			return
		}
		if !client.setConn(conn) {
			_ = conn.Close()
			h.removeClient(client)
			return
		}
		log.Debug().Str("user", userID).Msg("ws client registered")
		go client.writePump(conn)
		go client.readPump(h, conn)
	}
}

func (h *Hub) removeClient(c *Client) {
	h.mu.Lock()
	cls := h.clients[c.UserID]
	found := false
	for i, cl := range cls {
		if cl == c {
			h.clients[c.UserID] = append(cls[:i], cls[i+1:]...)
			found = true
			break
		}
	}
	last := found && len(h.clients[c.UserID]) == 0
	if last {
		delete(h.clients, c.UserID)
	}
	h.mu.Unlock()
	if last {
		h.notifyPresence(c.UserID, false)
	}
}

func (c *Client) writePump(conn *websocket.Conn) {
	ticker := time.NewTicker(30 * time.Second)
	defer func() {
		ticker.Stop()
		_ = conn.Close()
	}()
	for {
		select {
		case msg, ok := <-c.send:
			_ = conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
			if !ok {
				_ = conn.WriteMessage(websocket.CloseMessage, []byte{})
				return
			}
			if err := conn.WriteMessage(websocket.TextMessage, msg); err != nil {
				return
			}
		case <-ticker.C:
			_ = conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
			if err := conn.WriteMessage(websocket.PingMessage, nil); err != nil {
				return
			}
		}
	}
}

func (c *Client) readPump(h *Hub, conn *websocket.Conn) {
	defer func() {
		h.unregister <- c
		_ = conn.Close()
	}()
	conn.SetReadLimit(1 << 20)
	for {
		if _, _, err := conn.ReadMessage(); err != nil {
			break
		}
	}
}

// Route registers the websocket endpoint under /ws.
func (h *Hub) Route() http.HandlerFunc {
	return h.Handler()
}

// WebSocketDoc документирует реальное WebSocket-соединение /ws в Swagger.
// @Summary Realtime WebSocket-соединение
// @Description Установите WebSocket-соединение по адресу `GET /ws`. Аутентификация: заголовок `Authorization: Bearer <access_token>` либо query-параметр `?token=<access_token>`. Сервер шлёт Ping каждые 30с и push-события в формате `{"type":"<event>","payload":{...}}` (например, `message.new`, `message.edited`, `message.read`, `call.started`, `call.ended`, `user.status`, `presence`). Клиент может просто держать соединение открытым — это обеспечивает синхронизацию между устройствами одного пользователя.
// @Tags realtime
// @Security BearerAuth
// @Success 101 {string} string "Switching Protocols — WebSocket установлен"
// @Router /ws [get]
func (h *Hub) WebSocketDoc() {}

// SocketIODoc документирует Socket.IO endpoint (/socket.io/).
// @Summary Realtime Socket.IO (альтернатива WebSocket)
// @Description Тот же realtime-канал, что и `/ws`, но поверх протокола Socket.IO. Подключение: `/socket.io/?token=<access_token>&EIO=3&transport=websocket`. События идентичны `/ws`. Используйте либо WebSocket, либо Socket.IO — функционально это одно и то же.
// @Tags realtime
// @Success 200 {string} string "Socket.IO handshake"
// @Router /socket.io/ [get]
func SocketIODoc() {}
