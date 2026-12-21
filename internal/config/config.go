package config

import (
	"fmt"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/joho/godotenv"
)

// Config holds all application configuration loaded from environment variables.
type Config struct {
	App      AppConfig
	HTTP     HTTPConfig
	DB       DBConfig
	Postgres PostgresConfig
	Redis    RedisConfig
	Kafka    KafkaConfig
	JWT      JWTConfig
	Media    MediaConfig
	Push     PushConfig
	Metrics  MetricsConfig
	Admin    AdminConfig
	RTC      RTCConfig
	LiveKit  LiveKitConfig
	SocketIO SocketIOConfig
	Message  MessageConfig
	SMTP     SMTPConfig
	Auth     AuthConfig
	Webhooks WebhookConfig
	// LinkPreview controls OpenGraph link previews fetched for text messages.
	LinkPreview LinkPreviewConfig
	// Bot controls bot token behaviour.
	Bot BotConfig
	// LANIP — IPv4-адрес этого компьютера в Wi-Fi/LAN. Если задан, публичные
	// адреса (медиа, LiveKit) с localhost автоматически переписываются на него,
	// чтобы телефон/другой ПК в той же сети мог их открыть.
	LANIP string
	// PublicBaseURL — один постоянный адрес сервиса для клиентов
	// (например, https://jeogram.example.com или http://192.168.1.50:8080).
	// Если задан, он используется в ссылках на медиа, Swagger и в баннере,
	// поэтому мобильный клиент можно собрать один раз.
	PublicBaseURL string
}

// SocketIOConfig holds Socket.IO transport settings (realtime alternative to
// the raw WebSocket endpoint /ws).
type SocketIOConfig struct {
	Enabled bool
	Path    string
}

// SMTPConfig holds SMTP credentials used to send verification/password-reset codes.
type SMTPConfig struct {
	Enabled  bool
	Host     string
	Port     int
	User     string
	Password string
	From     string
	// SSL включает implicit TLS (обычно порт 465). Для порта 587 используется
	// STARTTLS автоматически, если сервер его поддерживает.
	SSL bool
}

// AuthConfig holds authentication behaviour (email verification, OTP, etc.).
type AuthConfig struct {
	RequireEmailVerified bool
	OTPLength            int
	CodeTTL              time.Duration
}

// WebhookConfig holds outbound webhook subscriber URLs.
type WebhookConfig struct {
	// URLs is the list of subscriber endpoints that receive event notifications.
	URLs []string
	// Timeout is the per-request HTTP timeout for delivering an event.
	Timeout time.Duration
}

// AdminConfig holds the list of user IDs that are granted admin access.
type AdminConfig struct {
	UserIDs []string
}

// LinkPreviewConfig controls fetching and caching of OpenGraph link previews.
type LinkPreviewConfig struct {
	Enabled      bool
	Timeout      time.Duration
	AllowPrivate bool
	MaxBytes     int64
}

// BotConfig controls bot access tokens.
type BotConfig struct {
	TokenTTL time.Duration
}

type AppConfig struct {
	Name    string
	Env     string
	Version string
}

type HTTPConfig struct {
	Host         string
	Port         int
	ReadTimeout  time.Duration
	WriteTimeout time.Duration
}

type DBConfig struct {
	Driver     string // postgres | sqlite
	SQLitePath string
}

type PostgresConfig struct {
	Host     string
	Port     int
	User     string
	Password string
	DBName   string
	SSLMode  string
	// Replicas is an optional list of read-replica addresses ("host" or
	// "host:port"). When non-empty, SELECTs are routed to replicas via
	// gorm dbresolver while all writes go to the primary.
	Replicas []string
}

func (p PostgresConfig) DSN() string {
	return p.dsnFor(p.Host, p.Port)
}

func (p PostgresConfig) dsnFor(host string, port int) string {
	return fmt.Sprintf("host=%s port=%d user=%s password=%s dbname=%s sslmode=%s",
		host, port, p.User, p.Password, p.DBName, p.SSLMode)
}

// ReplicaDSNs builds connection strings for configured read replicas.
func (p PostgresConfig) ReplicaDSNs() []string {
	out := make([]string, 0, len(p.Replicas))
	for _, raw := range p.Replicas {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		if strings.HasPrefix(raw, "postgres://") || strings.HasPrefix(raw, "postgresql://") {
			out = append(out, raw)
			continue
		}
		host, port := raw, p.Port
		if h, portStr, err := net.SplitHostPort(raw); err == nil {
			host = h
			if n, perr := strconv.Atoi(portStr); perr == nil && n > 0 {
				port = n
			}
		}
		out = append(out, p.dsnFor(host, port))
	}
	return out
}

type RedisConfig struct {
	Enabled  bool
	Host     string
	Port     int
	Password string
	DB       int
}

func (r RedisConfig) Addr() string { return fmt.Sprintf("%s:%d", r.Host, r.Port) }

type KafkaConfig struct {
	Enabled       bool
	Brokers       []string
	ConsumerGroup string
	MessageTopic  string
	NotifyTopic   string
}

type JWTConfig struct {
	AccessSecret  string
	RefreshSecret string
	AccessTTL     time.Duration
	RefreshTTL    time.Duration
	Issuer        string
}

type MediaConfig struct {
	UploadDir   string
	MaxFileSize int64
	BaseURL     string
	TenorAPIKey string
	// S3/MinIO object storage (optional). When S3Enabled=false files are
	// stored on local disk under UploadDir.
	S3Enabled   bool
	S3Endpoint  string
	S3AccessKey string
	S3SecretKey string
	S3Bucket    string
	S3UseSSL    bool
	S3Region    string
	// Image processing: re-encode images to strip EXIF metadata, downscale
	// oversized images and generate thumbnails.
	StripEXIF       bool
	ImageMaxDim     int
	ThumbnailMaxDim int
	ImageQuality    int
}

type MetricsConfig struct {
	Enabled bool
	Path    string
}

type PushConfig struct {
	Enabled        bool
	FCMServerKey   string
	FCMOAuthToken  string
	APNsKeyID      string
	APNsTeamID     string
	APNsKeyPath    string
	APNsBundleID   string
	APNsProduction bool
}

// RTCConfig holds WebRTC STUN/TURN servers used by calls.
type RTCConfig struct {
	STUNServers      []string
	TURNServers      []string
	TURNUser         string
	TURNPassword     string
	RecordingEnabled bool
	RecordingDir     string
	CallStaleTTL     time.Duration
}

// LiveKitConfig holds LiveKit server configuration for audio/video calls.
type LiveKitConfig struct {
	Enabled    bool
	ServerURL  string
	PublicURL  string
	APIKey     string
	APISecret  string
	RoomPrefix string
}

// MessageConfig holds message edit/delete-for-all behaviour.
type MessageConfig struct {
	DeleteForAllWindow time.Duration
	EditWindow         time.Duration
}

// Load reads configuration from environment (optionally from a .env file).
func Load() (*Config, error) {
	_ = godotenv.Load()

	cfg := &Config{
		App: AppConfig{
			Name:    getEnv("APP_NAME", "jeogram"),
			Env:     getEnv("APP_ENV", "development"),
			Version: getEnv("APP_VERSION", "1.0.0"),
		},
		HTTP: HTTPConfig{
			Host:         getEnv("HTTP_HOST", "0.0.0.0"),
			Port:         getEnvInt("HTTP_PORT", 8080),
			ReadTimeout:  getEnvDuration("HTTP_READ_TIMEOUT", 15*time.Second),
			WriteTimeout: getEnvDuration("HTTP_WRITE_TIMEOUT", 15*time.Second),
		},
		Postgres: PostgresConfig{
			Host:     getEnv("POSTGRES_HOST", "localhost"),
			Port:     getEnvInt("POSTGRES_PORT", 5432),
			User:     getEnv("POSTGRES_USER", "jeogram"),
			Password: getEnv("POSTGRES_PASSWORD", "jeogram"),
			DBName:   getEnv("POSTGRES_DB", "jeogram"),
			SSLMode:  getEnv("POSTGRES_SSLMODE", "disable"),
			Replicas: getEnvSlice("POSTGRES_REPLICAS", getEnvSlice("POSTGRES_REPLICA_HOSTS", nil)),
		},
		DB: DBConfig{
			Driver:     getEnv("DB_DRIVER", "postgres"),
			SQLitePath: getEnv("SQLITE_PATH", "./jeogram.db"),
		},
		Redis: RedisConfig{
			Enabled:  getEnvBool("REDIS_ENABLED", true),
			Host:     getEnv("REDIS_HOST", "localhost"),
			Port:     getEnvInt("REDIS_PORT", 6379),
			Password: getEnv("REDIS_PASSWORD", ""),
			DB:       getEnvInt("REDIS_DB", 0),
		},
		Kafka: KafkaConfig{
			Enabled:       getEnvBool("KAFKA_ENABLED", true),
			Brokers:       getEnvSlice("KAFKA_BROKERS", []string{"localhost:9092"}),
			ConsumerGroup: getEnv("KAFKA_CONSUMER_GROUP", "jeogram-notifications"),
			MessageTopic:  getEnv("KAFKA_MESSAGE_TOPIC", "message.created"),
			NotifyTopic:   getEnv("KAFKA_NOTIFY_TOPIC", "user.notifications"),
		},
		JWT: JWTConfig{
			AccessSecret:  getEnv("JWT_ACCESS_SECRET", "change-me-access"),
			RefreshSecret: getEnv("JWT_REFRESH_SECRET", "change-me-refresh"),
			AccessTTL:     getEnvDuration("JWT_ACCESS_TTL", time.Hour),
			RefreshTTL:    getEnvDuration("JWT_REFRESH_TTL", 7*24*time.Hour),
			Issuer:        getEnv("JWT_ISSUER", "jeogram"),
		},
		Media: MediaConfig{
			UploadDir:       getEnv("MEDIA_UPLOAD_DIR", "./uploads"),
			MaxFileSize:     getEnvInt64("MEDIA_MAX_FILE_SIZE", 25<<20), // 25MB
			BaseURL:         getEnv("MEDIA_BASE_URL", "http://localhost:8080/media"),
			TenorAPIKey:     getEnv("TENOR_API_KEY", ""),
			S3Enabled:       getEnvBool("MEDIA_S3_ENABLED", false),
			S3Endpoint:      getEnv("MEDIA_S3_ENDPOINT", ""),
			S3AccessKey:     getEnv("MEDIA_S3_ACCESS_KEY", ""),
			S3SecretKey:     getEnv("MEDIA_S3_SECRET_KEY", ""),
			S3Bucket:        getEnv("MEDIA_S3_BUCKET", "jeogram-media"),
			S3UseSSL:        getEnvBool("MEDIA_S3_USE_SSL", false),
			S3Region:        getEnv("MEDIA_S3_REGION", "us-east-1"),
			StripEXIF:       getEnvBool("MEDIA_STRIP_EXIF", true),
			ImageMaxDim:     getEnvInt("MEDIA_IMAGE_MAX_DIMENSION", 2048),
			ThumbnailMaxDim: getEnvInt("MEDIA_THUMBNAIL_DIMENSION", 320),
			ImageQuality:    getEnvInt("MEDIA_IMAGE_QUALITY", 82),
		},
		Metrics: MetricsConfig{
			Enabled: getEnvBool("METRICS_ENABLED", true),
			Path:    getEnv("METRICS_PATH", "/metrics"),
		},
		Admin: AdminConfig{
			UserIDs: getEnvSlice("ADMIN_USER_IDS", nil),
		},
		RTC: RTCConfig{
			STUNServers:      getEnvSlice("RTC_STUN_SERVERS", []string{"stun:stun.l.google.com:19302"}),
			TURNServers:      getEnvSlice("RTC_TURN_SERVERS", nil),
			TURNUser:         getEnv("RTC_TURN_USER", ""),
			TURNPassword:     getEnv("RTC_TURN_PASSWORD", ""),
			RecordingEnabled: getEnvBool("RTC_RECORDING_ENABLED", false),
			RecordingDir:     getEnv("RTC_RECORDING_DIR", "./recordings"),
			CallStaleTTL:     getEnvDuration("RTC_CALL_STALE_TTL", 2*time.Minute),
		},
		LiveKit: LiveKitConfig{
			Enabled:    getEnvBool("LIVEKIT_ENABLED", false),
			ServerURL:  getEnv("LIVEKIT_SERVER_URL", "http://localhost:7880"),
			PublicURL:  getEnv("LIVEKIT_PUBLIC_URL", "ws://localhost:7880"),
			APIKey:     getEnv("LIVEKIT_API_KEY", "devkey"),
			APISecret:  getEnv("LIVEKIT_API_SECRET", "secret"),
			RoomPrefix: getEnv("LIVEKIT_ROOM_PREFIX", "jeogram_"),
		},
		SocketIO: SocketIOConfig{
			Enabled: getEnvBool("SOCKETIO_ENABLED", true),
			Path:    getEnv("SOCKETIO_PATH", "/socket.io"),
		},
		Message: MessageConfig{
			DeleteForAllWindow: getEnvDuration("MESSAGE_DELETE_FOR_ALL_WINDOW", 24*time.Hour),
			EditWindow:         getEnvDuration("MESSAGE_EDIT_WINDOW", 24*time.Hour),
		},
		SMTP: SMTPConfig{
			Enabled:  getEnvBool("SMTP_ENABLED", false),
			Host:     getEnv("SMTP_HOST", "smtp.gmail.com"),
			Port:     getEnvInt("SMTP_PORT", 587),
			User:     getEnv("SMTP_USER", ""),
			Password: getEnv("SMTP_PASSWORD", ""),
			From:     getEnv("SMTP_FROM", ""),
			SSL:      getEnvBool("SMTP_SSL", false),
		},
		Auth: AuthConfig{
			RequireEmailVerified: getEnvBool("AUTH_REQUIRE_EMAIL_VERIFIED", false),
			OTPLength:            getEnvInt("AUTH_OTP_LENGTH", 6),
			CodeTTL:              getEnvDuration("AUTH_CODE_TTL", 10*time.Minute),
		},
		Webhooks: WebhookConfig{
			URLs:    getEnvSlice("WEBHOOK_URLS", nil),
			Timeout: getEnvDuration("WEBHOOK_TIMEOUT", 5*time.Second),
		},
		LinkPreview: LinkPreviewConfig{
			Enabled:      getEnvBool("LINK_PREVIEW_ENABLED", true),
			Timeout:      getEnvDuration("LINK_PREVIEW_TIMEOUT", 4*time.Second),
			AllowPrivate: getEnvBool("LINK_PREVIEW_ALLOW_PRIVATE", false),
			MaxBytes:     getEnvInt64("LINK_PREVIEW_MAX_BYTES", 512<<10),
		},
		Bot: BotConfig{
			TokenTTL: getEnvDuration("BOT_TOKEN_TTL", 365*24*time.Hour),
		},
		LANIP:         strings.TrimSpace(getEnv("LAN_IP", "")),
		PublicBaseURL: strings.TrimRight(strings.TrimSpace(getEnv("PUBLIC_BASE_URL", "")), "/"),
	}

	// SMTP_FROM по умолчанию = SMTP_USER (для Gmail адрес отправителя должен
	// совпадать с аккаунтом). Gmail-пароли приложений часто копируют с пробелами
	// вида «xxxx xxxx xxxx xxxx» — убираем пробелы.
	if cfg.SMTP.From == "" {
		if cfg.SMTP.User != "" {
			cfg.SMTP.From = cfg.SMTP.User
		} else {
			cfg.SMTP.From = "no-reply@jeogram.local"
		}
	}
	if strings.Contains(strings.ToLower(cfg.SMTP.Host), "gmail.com") {
		cfg.SMTP.Password = strings.ReplaceAll(cfg.SMTP.Password, " ", "")
	}

	// Если задан LAN_IP — подставляем его в публичные URL вместо localhost,
	// иначе с телефона не откроются загруженные картинки и LiveKit.
	cfg.ApplyLAN(cfg.LANIP)
	// PUBLIC_BASE_URL — канонический адрес сервиса (домен или постоянный IP).
	cfg.ApplyPublicBaseURL()

	if cfg.App.Env == "production" && (cfg.JWT.AccessSecret == "change-me-access" || cfg.JWT.RefreshSecret == "change-me-refresh") {
		return nil, fmt.Errorf("jwt secrets must be set in production")
	}
	return cfg, nil
}

// ApplyLAN запоминает IP локальной сети и переписывает публичные адреса
// (MEDIA_BASE_URL, LIVEKIT_PUBLIC_URL), если они указывают на localhost.
// Пустой ip игнорируется.
func (c *Config) ApplyLAN(ip string) {
	ip = strings.TrimSpace(ip)
	if ip == "" {
		return
	}
	c.LANIP = ip
	c.Media.BaseURL = replaceHost(c.Media.BaseURL, ip)
	c.LiveKit.PublicURL = replaceHost(c.LiveKit.PublicURL, ip)
}

// ApplyPublicBaseURL фиксирует один публичный адрес сервиса. Если он задан:
//   - MEDIA_BASE_URL становится <PUBLIC_BASE_URL>/media;
//   - Swagger и баннер используют этот адрес;
//   - клиенту достаточно одного BASE_URL, не зависящего от текущего IP.
func (c *Config) ApplyPublicBaseURL() {
	raw := strings.TrimRight(strings.TrimSpace(c.PublicBaseURL), "/")
	if raw == "" {
		return
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return
	}
	c.PublicBaseURL = raw
	c.Media.BaseURL = raw + "/media"
}

// PublicBase возвращает канонический адрес сервиса:
// PUBLIC_BASE_URL, иначе http://<LAN_IP|localhost>:<HTTP_PORT>.
func (c *Config) PublicBase() string {
	if c.PublicBaseURL != "" {
		return c.PublicBaseURL
	}
	host := c.LANIP
	if host == "" {
		host = "localhost"
	}
	return fmt.Sprintf("http://%s:%d", host, c.HTTP.Port)
}

// PublicAddress возвращает схему и host[:port] для ссылок и Swagger.
func (c *Config) PublicAddress() (scheme, host string) {
	if c.PublicBaseURL != "" {
		if u, err := url.Parse(c.PublicBaseURL); err == nil && u.Host != "" {
			return u.Scheme, u.Host
		}
	}
	host = c.LANIP
	if host == "" {
		host = "localhost"
	}
	return "http", net.JoinHostPort(host, strconv.Itoa(c.HTTP.Port))
}

// IsLoopbackBind сообщает, что HTTP-сервер слушает только этот компьютер.
// В этом режиме он недоступен с телефона/другого ПК по Wi-Fi.
func (c *Config) IsLoopbackBind() bool {
	switch strings.TrimSpace(c.HTTP.Host) {
	case "localhost", "127.0.0.1", "::1", "[::1]":
		return true
	}
	return false
}

// replaceHost заменяет localhost/127.0.0.1 в URL на указанный хост,
// сохраняя порт и схему.
func replaceHost(raw, host string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return raw
	}
	switch u.Hostname() {
	case "localhost", "127.0.0.1", "::1":
	default:
		return raw
	}
	if port := u.Port(); port != "" {
		u.Host = net.JoinHostPort(host, port)
	} else {
		u.Host = host
	}
	return u.String()
}

func getEnv(key, def string) string {
	if v, ok := os.LookupEnv(key); ok && v != "" {
		return v
	}
	return def
}

func getEnvInt(key string, def int) int {
	if v, ok := os.LookupEnv(key); ok && v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return def
}

func getEnvInt64(key string, def int64) int64 {
	if v, ok := os.LookupEnv(key); ok && v != "" {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil {
			return n
		}
	}
	return def
}

func getEnvBool(key string, def bool) bool {
	if v, ok := os.LookupEnv(key); ok && v != "" {
		if b, err := strconv.ParseBool(v); err == nil {
			return b
		}
	}
	return def
}

func getEnvDuration(key string, def time.Duration) time.Duration {
	if v, ok := os.LookupEnv(key); ok && v != "" {
		if d, err := time.ParseDuration(v); err == nil {
			return d
		}
	}
	return def
}

func getEnvSlice(key string, def []string) []string {
	if v, ok := os.LookupEnv(key); ok && v != "" {
		parts := []string{}
		cur := ""
		for _, r := range v {
			if r == ',' {
				if cur != "" {
					parts = append(parts, cur)
				}
				cur = ""
				continue
			}
			cur += string(r)
		}
		if cur != "" {
			parts = append(parts, cur)
		}
		if len(parts) > 0 {
			return parts
		}
	}
	return def
}
