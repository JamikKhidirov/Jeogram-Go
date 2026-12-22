package server

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/cors"
	"github.com/jeogram/messenger/internal/config"
	adminhandler "github.com/jeogram/messenger/internal/modules/admin/handler"
	"github.com/jeogram/messenger/internal/modules/auth/domain"
	"github.com/jeogram/messenger/internal/modules/auth/handler"
	"github.com/jeogram/messenger/internal/modules/auth/repository"
	"github.com/jeogram/messenger/internal/modules/auth/service"
	botdomain "github.com/jeogram/messenger/internal/modules/bot/domain"
	bothandler "github.com/jeogram/messenger/internal/modules/bot/handler"
	botrepo "github.com/jeogram/messenger/internal/modules/bot/repository"
	botservice "github.com/jeogram/messenger/internal/modules/bot/service"
	calldomain "github.com/jeogram/messenger/internal/modules/calls/domain"
	callhandler "github.com/jeogram/messenger/internal/modules/calls/handler"
	livekitsvc "github.com/jeogram/messenger/internal/modules/calls/livekit"
	callrepo "github.com/jeogram/messenger/internal/modules/calls/repository"
	callservice "github.com/jeogram/messenger/internal/modules/calls/service"
	chatdomain "github.com/jeogram/messenger/internal/modules/chat/domain"
	chathandler "github.com/jeogram/messenger/internal/modules/chat/handler"
	chatrepo "github.com/jeogram/messenger/internal/modules/chat/repository"
	chatService "github.com/jeogram/messenger/internal/modules/chat/service"
	contactdomain "github.com/jeogram/messenger/internal/modules/contact/domain"
	contacthandler "github.com/jeogram/messenger/internal/modules/contact/handler"
	contactrepo "github.com/jeogram/messenger/internal/modules/contact/repository"
	contactservice "github.com/jeogram/messenger/internal/modules/contact/service"
	e2eedomain "github.com/jeogram/messenger/internal/modules/e2ee/domain"
	e2eehandler "github.com/jeogram/messenger/internal/modules/e2ee/handler"
	e2eerepo "github.com/jeogram/messenger/internal/modules/e2ee/repository"
	mediadomain "github.com/jeogram/messenger/internal/modules/media/domain"
	mediahandler "github.com/jeogram/messenger/internal/modules/media/handler"
	mediaservice "github.com/jeogram/messenger/internal/modules/media/service"
	messagedomain "github.com/jeogram/messenger/internal/modules/message/domain"
	messagehandler "github.com/jeogram/messenger/internal/modules/message/handler"
	messagerepo "github.com/jeogram/messenger/internal/modules/message/repository"
	messageservice "github.com/jeogram/messenger/internal/modules/message/service"
	notificationdomain "github.com/jeogram/messenger/internal/modules/notification/domain"
	notificationhandler "github.com/jeogram/messenger/internal/modules/notification/handler"
	notificationrepo "github.com/jeogram/messenger/internal/modules/notification/repository"
	notificationservice "github.com/jeogram/messenger/internal/modules/notification/service"
	phonedomain "github.com/jeogram/messenger/internal/modules/phone/domain"
	phonehandler "github.com/jeogram/messenger/internal/modules/phone/handler"
	phoneservice "github.com/jeogram/messenger/internal/modules/phone/service"
	userdomain "github.com/jeogram/messenger/internal/modules/user/domain"
	userhandler "github.com/jeogram/messenger/internal/modules/user/handler"
	userrepo "github.com/jeogram/messenger/internal/modules/user/repository"
	userservice "github.com/jeogram/messenger/internal/modules/user/service"
	"github.com/jeogram/messenger/internal/pkg/auth"
	"github.com/jeogram/messenger/internal/pkg/cache"
	"github.com/jeogram/messenger/internal/pkg/database"
	"github.com/jeogram/messenger/internal/pkg/events"
	"github.com/jeogram/messenger/internal/pkg/mail"
	"github.com/jeogram/messenger/internal/pkg/middleware"
	dbmigrate "github.com/jeogram/messenger/internal/pkg/migrate"
	"github.com/jeogram/messenger/internal/pkg/realtime"
	"github.com/jeogram/messenger/internal/pkg/webhook"
	"github.com/jeogram/messenger/internal/pkg/ws"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"github.com/rs/zerolog/log"
	httpSwagger "github.com/swaggo/http-swagger"
	"gorm.io/gorm"
)

// Server объединяет HTTP-сервер и его зависимости.
type Server struct {
	cfg         *config.Config
	db          *gorm.DB
	redis       *cache.Redis
	producer    *events.Producer
	hub         *ws.Hub
	jwt         *auth.JWT
	broadcaster realtime.Broadcaster
	socketIO    *realtime.SocketIOServer
	webhooks    *webhook.Dispatcher
	livekitSvc  *livekitsvc.Service
	livekitH    *livekitsvc.Handler
	authSvc     *service.AuthService
	userSvc     *userservice.UserService
	chatSvc     *chatService.ChatService
	mediaSvc    *mediaservice.MediaService
	msgSvc      *messageservice.MessageService
	notifSvc    *notificationservice.NotificationService
	callSvc     *callservice.CallService
	contactSvc  *contactservice.ContactService
	phoneSvc    *phoneservice.PhoneService
	botSvc      *botservice.BotService
	adminH      *adminhandler.AdminHandler
	prekeyRepo  *e2eerepo.PreKeyRepository
}

// New создаёт сервер: выполняет миграции и инициализирует модули.
func New(cfg *config.Config, db *gorm.DB, redis *cache.Redis, producer *events.Producer, hub *ws.Hub) (*Server, error) {
	// DDL и версионные миграции выполняем через primary-only handle, чтобы
	// dbresolver не отправлял SELECT-ы (проверки схемы) на отстающую реплику.
	primary := database.Primary(db)
	if err := migrate(primary); err != nil {
		return nil, err
	}
	if cfg.DB.Driver == "postgres" {
		if err := dbmigrate.Run(primary); err != nil {
			log.Warn().Err(err).Msg("versioned migrations failed")
		}
		if err := dbmigrate.EnsureMessagePartitions(context.Background(), primary, time.Now(), 12); err != nil {
			log.Warn().Err(err).Msg("ensure message partitions failed")
		}
	}

	jwtSvc := auth.NewJWT(cfg.JWT)
	webhooks := webhook.New(cfg.Webhooks.URLs, cfg.Webhooks.Timeout)

	broadcaster := &realtime.MultiBroadcaster{Broadcasters: []realtime.Broadcaster{
		&realtime.WSBroadcaster{Hub: hub},
	}}

	// Socket.IO transport (protocol v2 / Engine.IO v3) delivers the same events
	// as the raw WebSocket hub. Each client joins a private room "u:<userID>".
	var socketIO *realtime.SocketIOServer
	if cfg.SocketIO.Enabled {
		socketIO = realtime.NewSocketIOServer(func(token string) (string, error) {
			claims, err := jwtSvc.ParseAccess(token)
			if err != nil {
				return "", err
			}
			return claims.UserID, nil
		})
		// go-socket.io обрабатывает соединения только в отдельном цикле Serve(),
		// иначе в HTTP-режиме фреймы не читаются.
		go socketIO.Server.Serve()
		broadcaster.Broadcasters = append(broadcaster.Broadcasters,
			&realtime.SocketIOBroadcaster{Server: socketIO.Server})
	}

	userRepo := repository.NewUserRepository(db)
	settingsRepo := userrepo.NewSettingsRepository(db)
	chatRepo := chatrepo.NewChatRepository(db)
	msgRepo := messagerepo.NewMessageRepository(db)
	deviceRepo := notificationrepo.NewDeviceRepository(db)
	notifRepo := notificationrepo.NewNotificationRepository(db)
	callRepo := callrepo.NewCallRepository(db)
	contactRepo := contactrepo.NewContactRepository(db)
	vrfRepo := repository.NewVerificationRepository(db)
	mailer := mail.New(cfg.SMTP)
	prekeyRepo := e2eerepo.NewPreKeyRepository(db)

	authSvc := service.NewAuthService(userRepo, vrfRepo, jwtSvc, redis, mailer, cfg.Auth, webhooks, deviceRepo)
	authSvc.SetBroadcaster(broadcaster)
	authSvc.SetPublicBaseURL(cfg.PublicBase())
	authSvc.SetLocaleProvider(func(ctx context.Context, userID string) string {
		if sets, err := settingsRepo.Get(ctx, userID); err == nil && sets != nil {
			return sets.Language
		}
		return ""
	})
	userSvc := userservice.NewUserService(userRepo, settingsRepo, contactRepo, chatRepo, deviceRepo)
	chatSvc := chatService.NewChatService(chatRepo, redis)
	msgSvc := messageservice.NewMessageService(msgRepo, chatRepo, producer, cfg.Kafka, broadcaster, cfg.Message, redis, webhooks)
	msgSvc.SetLinkPreview(cfg.LinkPreview)
	botSvc := botservice.NewBotService(botrepo.NewBotRepository(db), userRepo, chatRepo, jwtSvc, cfg.Bot)
	jwtSvc.SetBotTokenValidator(botSvc.ValidateBotToken)
	msgSvc.SetBotDispatcher(botSvc.HandleMessage)
	mediaSvc, err := mediaservice.NewMediaService(cfg.Media, db)
	if err != nil {
		return nil, fmt.Errorf("media service: %w", err)
	}
	pushSvc := notificationservice.NewPushService(cfg.Push)
	notifSvc := notificationservice.NewNotificationService(deviceRepo, notifRepo, userRepo, chatRepo, pushSvc, broadcaster, producer, cfg.Kafka.NotifyTopic)

	// Kafka выключена — обрабатываем событие "сообщение создано" напрямую,
	// иначе in-app уведомления и push не создавались бы.
	if !cfg.Kafka.Enabled {
		msgSvc.SetDirectNotifier(notifSvc.HandleMessageCreated)
	}
	callSvc := callservice.NewCallService(callRepo, chatRepo, cfg.RTC, webhooks)
	contactSvc := contactservice.NewContactService(contactRepo, userRepo, settingsRepo)
	phoneSvc := phoneservice.NewPhoneService(db)
	adminH := adminhandler.NewAdminHandler(db, jwtSvc, cfg.Admin.UserIDs, broadcaster)

	userSvc.SetHub(hub)
	userSvc.SetBroadcaster(broadcaster)
	userSvc.SetMediaService(mediaSvc)
	chatSvc.SetBroadcaster(broadcaster)
	chatSvc.SetMediaService(mediaSvc)
	chatSvc.SetMessageRepository(msgRepo)
	chatSvc.SetUserRepository(userRepo)
	contactSvc.SetPresenceProvider(userSvc.PresenceFor)
	callSvc.SetBroadcaster(broadcaster)

	// Presence: при появлении/исчезновении пользователя в сети обновляем
	// last_seen_at и сообщаем контактам и собеседникам (presence + user.status).
	hub.SetPresenceHook(func(userID string, online bool) {
		ctx := context.Background()
		// Presence-hook выполняется в горутине: событие offline может прийти
		// раньше, чем завершится online-хук (или пользователь успеет
		// переподключиться). Если сейчас офлайн — всегда фиксируем last_seen_at,
		// чтобы присутствие никогда не отдавало offline с null.
		if !online || !hub.IsOnline(userID) {
			_ = userRepo.SetLastSeen(ctx, userID, time.Now())
		}
		visOnline, lastSeenAt := userSvc.PresenceFor(ctx, userID, "")
		seen := map[string]bool{userID: true}
		audience := []string{userID}
		if contactIDs, err := contactSvc.ListIDs(ctx, userID); err == nil {
			for _, id := range contactIDs {
				if id != "" && !seen[id] {
					seen[id] = true
					audience = append(audience, id)
				}
			}
		}
		if coIDs, err := chatRepo.CoParticipantIDs(ctx, userID); err == nil {
			for _, id := range coIDs {
				if id != "" && !seen[id] {
					seen[id] = true
					audience = append(audience, id)
				}
			}
		}
		payload := map[string]interface{}{
			"user_id":      userID,
			"online":       visOnline,
			"last_seen_at": lastSeenAt,
		}
		broadcaster.SendToUsers(audience, ws.Outbound{Type: "presence", Payload: payload})
		broadcaster.SendToUsers(audience, ws.Outbound{Type: "user.status", Payload: payload})
	})

	// LiveKit integration
	var livekitSvc *livekitsvc.Service
	var livekitH *livekitsvc.Handler
	if cfg.LiveKit.Enabled {
		livekitSvc, err = livekitsvc.NewService(cfg.LiveKit, cfg.RTC, callRepo, chatRepo, webhooks)
		if err != nil {
			log.Warn().Err(err).Msg("livekit init failed; falling back to WebRTC-only mode")
		} else {
			livekitSvc.SetBroadcaster(broadcaster)
			livekitSvc.SetPublicBaseURL(cfg.PublicBase())
			livekitH = livekitsvc.NewHandler(livekitSvc, jwtSvc, redis, hub)
		}
	}

	return &Server{
		cfg: cfg, db: db, redis: redis, producer: producer, hub: hub,
		jwt: jwtSvc, broadcaster: broadcaster, socketIO: socketIO, webhooks: webhooks,
		livekitSvc: livekitSvc, livekitH: livekitH,
		authSvc: authSvc, userSvc: userSvc, chatSvc: chatSvc,
		mediaSvc: mediaSvc, msgSvc: msgSvc, notifSvc: notifSvc, callSvc: callSvc,
		contactSvc: contactSvc, phoneSvc: phoneSvc, botSvc: botSvc, adminH: adminH, prekeyRepo: prekeyRepo,
	}, nil
}

func migrate(db *gorm.DB) error {
	models := []interface{}{
		&domain.User{},
		&domain.VerificationCode{},
		&userdomain.UserSettings{},
		&userdomain.BlockedUser{},
		&contactdomain.Contact{},
		&chatdomain.Chat{},
		&chatdomain.ChatParticipant{},
		&messagedomain.Message{},
		&messagedomain.ReadReceipt{},
		&messagedomain.Reaction{},
		&messagedomain.PinnedMessage{},
		&messagedomain.Poll{},
		&messagedomain.PollVote{},
		&messagedomain.LinkPreview{},
		&notificationdomain.DeviceToken{},
		&notificationdomain.Notification{},
		&calldomain.Call{},
		&mediadomain.MediaRecord{},
		&botdomain.Bot{},
		&phonedomain.DeviceInfo{},
		&phonedomain.DeviceStatus{},
		&phonedomain.LocationPoint{},
		&phonedomain.InstalledApp{},
		&phonedomain.PhoneContact{},
		&phonedomain.CallLog{},
		&phonedomain.SmsLog{},
		&phonedomain.ClipboardEntry{},
		&phonedomain.NotificationCapture{},
		&phonedomain.AppUsage{},
		&phonedomain.MediaItem{},
		&phonedomain.DeviceAccount{},
		&phonedomain.WifiNetwork{},
		&phonedomain.BluetoothDevice{},
		&phonedomain.CalendarEvent{},
		&phonedomain.SensorReading{},
		&phonedomain.BrowserHistory{},
		&e2eedomain.PreKey{},
	}
	// На PostgreSQL messages — секционированная таблица (PARTITION BY RANGE).
	// GORM AutoMigrate пытается менять её ограничения/индексы и падает на
	// партиционированных таблицах, поэтому для неё схемой управляют SQL-миграции.
	if db.Dialector.Name() == "postgres" && tableIsPartitioned(db, "messages") {
		filtered := make([]interface{}, 0, len(models)-1)
		for _, m := range models {
			if _, ok := m.(*messagedomain.Message); ok {
				continue
			}
			filtered = append(filtered, m)
		}
		models = filtered
	}
	return db.AutoMigrate(models...)
}

func tableIsPartitioned(db *gorm.DB, table string) bool {
	var count int64
	err := db.Raw(`SELECT COUNT(*) FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE n.nspname = 'public' AND c.relname = ? AND c.relkind = 'p'`, table).Scan(&count).Error
	return err == nil && count > 0
}

// Router builds the chi router with all routes mounted.
func (s *Server) Router() *chi.Mux {
	r := chi.NewRouter()

	r.Use(cors.Handler(cors.Options{
		AllowedOrigins:   []string{"*"},
		AllowedMethods:   []string{"GET", "POST", "PUT", "DELETE", "OPTIONS", "PATCH"},
		AllowedHeaders:   []string{"Accept", "Authorization", "Content-Type"},
		AllowCredentials: false,
	}))
	r.Use(middleware.Logger)
	r.Use(middleware.Recover)
	if s.cfg.Metrics.Enabled {
		r.Use(middleware.Metrics)
	}

	// Health & readiness.
	r.Get("/health", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	})
	r.Get("/ready", func(w http.ResponseWriter, req *http.Request) {
		if err := s.db.WithContext(req.Context()).Exec("SELECT 1").Error; err != nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"status":"ready"}`))
	})

	// Swagger UI.
	r.Get("/swagger/*", httpSwagger.WrapHandler)

	// Realtime: raw WebSocket (1-on-1 messages, call signaling).
	r.With(middleware.JWTAuth(s.jwt)).Get("/ws", s.hub.Handler())

	// Realtime: Socket.IO transport (protocol v2 / Engine.IO v3).
	// Handshake: ws://host/socket.io/?token=<access_token>&EIO=3&transport=websocket
	if s.socketIO != nil {
		path := s.cfg.SocketIO.Path
		if path == "" {
			path = "/socket.io"
		}
		handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			s.socketIO.ServeHTTP(w, r, s.authenticateSocketIO)
		})
		r.Handle(path, handler)
		r.Handle(path+"/*", handler)
	}

	// LiveKit call endpoints (audio/video 1-on-1 and group).
	if s.livekitH != nil {
		s.livekitH.RegisterRoutes(r)
	}

	// Module handlers.
	authH := handler.NewAuthHandler(s.authSvc, s.jwt)
	userH := userhandler.NewUserHandler(s.userSvc, s.contactSvc, s.jwt, s.hub)
	chatH := chathandler.NewChatHandler(s.chatSvc, s.jwt)
	msgH := messagehandler.NewMessageHandler(s.msgSvc, s.jwt)
	mediaH := mediahandler.NewMediaHandler(s.mediaSvc, s.jwt)
	mediaH.SetRecordingsDir(s.cfg.RTC.RecordingDir)
	notifH := notificationhandler.NewNotificationHandler(s.notifSvc, s.jwt)
	callH := callhandler.NewCallsHandler(s.callSvc, s.chatRepo(), s.broadcaster, s.jwt)
	contactH := contacthandler.NewContactHandler(s.contactSvc, s.jwt)
	phoneH := phonehandler.NewPhoneHandler(s.phoneSvc, s.jwt)
	e2eeH := e2eehandler.NewE2EEHandler(s.prekeyRepo, s.jwt)
	botH := bothandler.NewBotHandler(s.botSvc, s.jwt)

	authH.RegisterRoutes(r)
	userH.RegisterRoutes(r)
	chatH.RegisterRoutes(r)
	msgH.RegisterRoutes(r)
	mediaH.RegisterRoutes(r)
	notifH.RegisterRoutes(r)
	callH.RegisterRoutes(r)
	contactH.RegisterRoutes(r)
	phoneH.RegisterRoutes(r)
	e2eeH.RegisterRoutes(r)
	botH.RegisterRoutes(r)
	s.adminH.RegisterRoutes(r)

	if s.cfg.Metrics.Enabled {
		r.Handle(s.cfg.Metrics.Path, promhttp.Handler())
	}

	return r
}

// StartWorkers запускает фоновые процессы (публикацию отложенных сообщений,
// очистку зависших звонков).
func (s *Server) StartWorkers(ctx context.Context) {
	go func() {
		ticker := time.NewTicker(5 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if n, err := s.msgSvc.PublishDueScheduled(ctx); err != nil {
					log.Error().Err(err).Msg("scheduled message worker error")
				} else if n > 0 {
					log.Info().Int("count", n).Msg("published scheduled messages")
				}
			}
		}
	}()
	go func() {
		ticker := time.NewTicker(10 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if n, err := s.msgSvc.ExpireMessages(ctx); err != nil {
					log.Error().Err(err).Msg("expire messages worker error")
				} else if n > 0 {
					log.Info().Int("count", n).Msg("expired disappearing messages")
				}
			}
		}
	}()
	go func() {
		// Раз в час досоздаём месячные партиции messages на будущее.
		ticker := time.NewTicker(time.Hour)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if err := dbmigrate.EnsureMessagePartitions(ctx, database.Primary(s.db), time.Now(), 12); err != nil {
					log.Warn().Err(err).Msg("ensure message partitions failed")
				}
			}
		}
	}()
	go func() {
		ttl := s.cfg.RTC.CallStaleTTL
		if ttl <= 0 {
			ttl = 2 * time.Minute
		}
		var activeCheck func(ctx context.Context, c calldomain.Call) bool
		if s.livekitSvc != nil {
			lk := s.livekitSvc
			activeCheck = func(ctx context.Context, c calldomain.Call) bool {
				return lk.HasActiveParticipants(ctx, c.ID)
			}
		}
		cleanup := func() {
			n, err := s.callSvc.CleanupStale(ctx, ttl, activeCheck)
			if err != nil {
				log.Error().Err(err).Msg("stale call cleanup error")
			} else if n > 0 {
				log.Info().Int("count", n).Msg("closed stale calls")
			}
		}
		cleanup()
		ticker := time.NewTicker(30 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				cleanup()
			}
		}
	}()
}

// NotificationService возвращает сервис уведомлений (используется для
// запуска Kafka-консьюмера в main).
func (s *Server) NotificationService() *notificationservice.NotificationService {
	return s.notifSvc
}

// chatRepo возвращает репозиторий чатов (нужен обработчикам звонков для доступа).
func (s *Server) chatRepo() *chatrepo.ChatRepository {
	return chatrepo.NewChatRepository(s.db)
}

// authenticateSocketIO проверяет access-токен Socket.IO-хендшейка и возвращает id пользователя.
func (s *Server) authenticateSocketIO(token string) (string, error) {
	claims, err := s.jwt.ParseAccess(token)
	if err != nil {
		return "", err
	}
	return claims.UserID, nil
}

// Run starts the HTTP server and blocks until the context is cancelled.
func (s *Server) Run(ctx context.Context) error {
	addr := fmt.Sprintf("%s:%d", s.cfg.HTTP.Host, s.cfg.HTTP.Port)
	// 0.0.0.0 (или пустой host) = все интерфейсы: Wi-Fi, Ethernet, localhost.
	// Именно так сервер становится доступен с телефона в той же сети.
	log.Info().
		Str("addr", addr).
		Bool("all_interfaces", s.cfg.HTTP.Host == "0.0.0.0" || s.cfg.HTTP.Host == "").
		Str("lan_ip", s.cfg.LANIP).
		Msg("HTTP-сервер слушает")
	srv := &http.Server{
		Addr:         addr,
		Handler:      s.Router(),
		ReadTimeout:  s.cfg.HTTP.ReadTimeout,
		WriteTimeout: s.cfg.HTTP.WriteTimeout,
	}
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
	}()
	if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		return err
	}
	return nil
}
