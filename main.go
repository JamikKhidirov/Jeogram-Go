package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/jeogram/messenger/docs"
	"github.com/jeogram/messenger/internal/config"
	"github.com/jeogram/messenger/internal/pkg/cache"
	"github.com/jeogram/messenger/internal/pkg/database"
	"github.com/jeogram/messenger/internal/pkg/events"
	"github.com/jeogram/messenger/internal/pkg/logger"
	"github.com/jeogram/messenger/internal/pkg/netutil"
	"github.com/jeogram/messenger/internal/pkg/ws"
	appserver "github.com/jeogram/messenger/internal/server"
	"github.com/rs/zerolog/log"
	"gorm.io/gorm"
)

// openDB выбирает драйвер БД в зависимости от конфигурации (postgres или sqlite).
func openDB(ctx context.Context, cfg *config.Config) (*gorm.DB, error) {
	if cfg.DB.Driver == "sqlite" {
		log.Info().Str("path", cfg.DB.SQLitePath).Msg("используется SQLite")
		return database.NewSQLite(cfg.DB.SQLitePath, cfg.App.Env == "development")
	}
	log.Info().Msg("используется PostgreSQL")
	return database.NewPostgres(ctx, cfg.Postgres, cfg.App.Env == "development")
}

// @securityDefinitions.apikey BearerAuth
// @in header
// @name Authorization
// @description Введите токен в формате: Bearer <token>
func init() {
	docs.SwaggerInfo.Title = "Jeogram Messenger API"
	docs.SwaggerInfo.Description = "Профессиональный бэкенд мессенджера на Go (модульный монолит)."
	docs.SwaggerInfo.Version = "1.0"
	docs.SwaggerInfo.Host = "localhost:8080"
	docs.SwaggerInfo.Schemes = []string{"http"}
}

func main() {
	cfg, err := config.Load()
	if err != nil {
		panic(err)
	}
	log.Logger = logger.New(cfg.App.Env, cfg.App.Version)

	// Определяем адрес в Wi-Fi/LAN, если он не указан в .env. Это нужно для
	// ссылок на медиа и LiveKit: с телефона localhost указывает на сам телефон.
	if cfg.LANIP == "" && !netutil.InContainer() {
		cfg.ApplyLAN(netutil.PrimaryIPv4())
	}

	// Предупреждаем, если сервер по ошибке привязан только к loopback.
	if cfg.IsLoopbackBind() {
		log.Warn().
			Str("HTTP_HOST", cfg.HTTP.Host).
			Msg("сервер слушает только localhost — с телефона по Wi-Fi он будет недоступен; установите HTTP_HOST=0.0.0.0")
	}

	// Swagger UI: подставляем публичный адрес (PUBLIC_BASE_URL или LAN-IP),
	// чтобы «Try it out» работал с телефона.
	swaggerScheme, swaggerHost := cfg.PublicAddress()
	docs.SwaggerInfo.Host = swaggerHost
	docs.SwaggerInfo.Schemes = []string{swaggerScheme}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	db, err := openDB(ctx, cfg)
	if err != nil {
		log.Fatal().Err(err).Msg("database connection failed")
	}

	var redis *cache.Redis
	if cfg.Redis.Enabled {
		redis, err = cache.NewRedis(cfg.Redis)
		if err != nil {
			log.Fatal().Err(err).Msg("redis connection failed")
		}
		defer redis.Close()
		log.Info().Msg("connected to redis")
	} else {
		log.Info().Msg("redis отключён (REDIS_ENABLED=false)")
	}

	var producer *events.Producer
	if cfg.Kafka.Enabled {
		events.EnsureTopics(cfg.Kafka)
		producer = events.NewProducer(cfg.Kafka)
		defer producer.Close()
		log.Info().Msg("kafka producer готов")
	} else {
		log.Info().Msg("kafka отключена (KAFKA_ENABLED=false)")
	}

	hub := ws.NewHub()
	go hub.Run()

	server, err := appserver.New(cfg, db, redis, producer, hub)
	if err != nil {
		log.Fatal().Err(err).Msg("failed to build server")
	}

	// Фоновые воркеры (публикация отложенных сообщений и т.п.).
	server.StartWorkers(ctx)

	// Notification microservice (Kafka consumer) inside the monolith.
	// Сервис уведомлений создаётся вместе с сервером — используем тот же.
	if cfg.Kafka.Enabled {
		consumer := events.NewConsumer(cfg.Kafka, cfg.Kafka.MessageTopic)
		go server.NotificationService().Run(ctx, consumer)
	}

	log.Info().Int("port", cfg.HTTP.Port).Msg("starting jeogram server")
	printBanner(cfg)

	if err := server.Run(ctx); err != nil {
		log.Fatal().Err(err).Msg("server stopped with error")
	}
	log.Info().Msg("server shut down gracefully")
}

// printBanner выводит в терминал приветствие с готовыми ссылками на сервисы.
func printBanner(cfg *config.Config) {
	port := cfg.HTTP.Port
	line := "------------------------------------------------------------"
	publicBase := cfg.PublicBase()

	// Список адресов: localhost + все IPv4 интерфейсов (Wi-Fi/LAN).
	// Внутри контейнера интерфейсы — это сеть Docker (172.x), телефону они
	// недоступны, поэтому показываем настроенный LAN_IP хоста.
	inContainer := netutil.InContainer()
	hosts := []string{"localhost"}
	if inContainer {
		if cfg.LANIP != "" {
			hosts = append(hosts, cfg.LANIP)
		}
	} else {
		for _, ip := range netutil.LocalIPv4s() {
			if ip != "localhost" {
				hosts = append(hosts, ip)
			}
		}
	}

	fmt.Fprintln(os.Stdout, line)
	fmt.Fprintln(os.Stdout, "  Jeogram Messenger API — сервер запущен")
	fmt.Fprintln(os.Stdout, line)
	fmt.Fprintf(os.Stdout, "  Слушает:            %s:%d\n", cfg.HTTP.Host, port)
	if cfg.IsLoopbackBind() {
		fmt.Fprintln(os.Stdout, "  ВНИМАНИЕ: только localhost. Для Wi-Fi поставьте HTTP_HOST=0.0.0.0")
	}
	if inContainer && cfg.PublicBaseURL == "" && cfg.LANIP == "" {
		fmt.Fprintln(os.Stdout, "  ВНИМАНИЕ: контейнер без LAN_IP/PUBLIC_BASE_URL — задайте их в .env,")
		fmt.Fprintln(os.Stdout, "            иначе ссылки на медиа будут указывать на localhost.")
	}
	fmt.Fprintln(os.Stdout, line)
	if cfg.PublicBaseURL != "" {
		fmt.Fprintln(os.Stdout, "  ПУБЛИЧНЫЙ АДРЕС (его использует мобильный клиент):")
		fmt.Fprintf(os.Stdout, "    BASE_URL:       %s\n", publicBase)
		fmt.Fprintf(os.Stdout, "    Swagger:        %s/swagger/index.html\n", publicBase)
		fmt.Fprintf(os.Stdout, "    WebSocket:      %s\n", wsBase(publicBase)+"/ws?token=<access_token>")
		fmt.Fprintf(os.Stdout, "    Socket.IO:      %s\n", wsBase(publicBase)+"/socket.io/?token=<access_token>&EIO=3&transport=websocket")
		if cfg.LiveKit.Enabled {
			fmt.Fprintf(os.Stdout, "    LiveKit:        %s\n", cfg.LiveKit.PublicURL)
		}
		fmt.Fprintln(os.Stdout, line)
	}
	primary := netutil.PrimaryIPv4()
	for _, host := range hosts {
		base := fmt.Sprintf("http://%s:%d", host, port)
		label := "локально"
		if host != "localhost" {
			switch {
			case inContainer && host == cfg.LANIP:
				label = "Wi-Fi/LAN (адрес хоста)"
			case host == primary:
				label = "Wi-Fi/LAN (основной)"
			default:
				label = "Wi-Fi/LAN (другой адаптер)"
			}
		}
		fmt.Fprintf(os.Stdout, "  [%s] %s\n", label, host)
		fmt.Fprintf(os.Stdout, "    API / Swagger:  %s/swagger/index.html\n", base)
		fmt.Fprintf(os.Stdout, "    Health:         %s/health\n", base)
		fmt.Fprintf(os.Stdout, "    WebSocket:      ws://%s:%d/ws?token=<access_token>\n", host, port)
		fmt.Fprintf(os.Stdout, "    Socket.IO:      ws://%s:%d/socket.io/?token=<access_token>&EIO=3&transport=websocket\n", host, port)
		if cfg.LiveKit.Enabled {
			fmt.Fprintf(os.Stdout, "    LiveKit:        %s\n", cfg.LiveKit.PublicURL)
		}
		fmt.Fprintln(os.Stdout, "")
	}
	if cfg.Media.BaseURL != "" {
		fmt.Fprintf(os.Stdout, "  MEDIA_BASE_URL:     %s\n", cfg.Media.BaseURL)
	}
	fmt.Fprintln(os.Stdout, line)
	fmt.Fprintln(os.Stdout, "  Открой Swagger UI в браузере, чтобы увидеть все эндпоинты.")
	fmt.Fprintf(os.Stdout, "  Проверка realtime:  go run ./scripts/wsprobe -base %s\n", publicBase)
	fmt.Fprintln(os.Stdout, line)
}

// wsBase превращает http(s)-адрес в ws(s)-адрес.
func wsBase(base string) string {
	switch {
	case strings.HasPrefix(base, "https://"):
		return "wss://" + strings.TrimPrefix(base, "https://")
	case strings.HasPrefix(base, "http://"):
		return "ws://" + strings.TrimPrefix(base, "http://")
	}
	return base
}
