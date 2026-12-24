package service

import (
	"context"
	"errors"
	"strings"
	"time"

	authdomain "github.com/jeogram/messenger/internal/modules/auth/domain"
	authrepo "github.com/jeogram/messenger/internal/modules/auth/repository"
	chatrepo "github.com/jeogram/messenger/internal/modules/chat/repository"
	contactrepo "github.com/jeogram/messenger/internal/modules/contact/repository"
	mediadomain "github.com/jeogram/messenger/internal/modules/media/domain"
	mediaservice "github.com/jeogram/messenger/internal/modules/media/service"
	notificationdomain "github.com/jeogram/messenger/internal/modules/notification/domain"
	notificationrepo "github.com/jeogram/messenger/internal/modules/notification/repository"
	"github.com/jeogram/messenger/internal/modules/user/domain"
	userrepo "github.com/jeogram/messenger/internal/modules/user/repository"
	"github.com/jeogram/messenger/internal/pkg/realtime"
	"github.com/jeogram/messenger/internal/pkg/ws"
)

// PresenceInfo describes a user's computed presence.
type PresenceInfo struct {
	Online     bool
	LastSeenAt *string
}

// UserService manages profiles and settings.
type UserService struct {
	users       *authrepo.UserRepository
	settings    *userrepo.SettingsRepository
	contacts    *contactrepo.ContactRepository
	chats       *chatrepo.ChatRepository
	devices     *notificationrepo.DeviceRepository
	hub         *ws.Hub
	broadcaster realtime.Broadcaster
	media       *mediaservice.MediaService
}

func NewUserService(users *authrepo.UserRepository, settings *userrepo.SettingsRepository, contacts *contactrepo.ContactRepository, chats *chatrepo.ChatRepository, devices *notificationrepo.DeviceRepository) *UserService {
	return &UserService{users: users, settings: settings, contacts: contacts, chats: chats, devices: devices}
}

// SetHub attaches the raw WebSocket hub used for online checks and events.
func (s *UserService) SetHub(hub *ws.Hub) { s.hub = hub }

// SetBroadcaster attaches a realtime broadcaster used for profile events.
func (s *UserService) SetBroadcaster(b realtime.Broadcaster) { s.broadcaster = b }

// SetMediaService attaches the media service used for avatar uploads.
func (s *UserService) SetMediaService(m *mediaservice.MediaService) { s.media = m }

// presenceForUser computes presence respecting online_visible and invisible status.
func (s *UserService) presenceForUser(ctx context.Context, u *authdomain.User) (bool, *string) {
	visible := true
	if s.settings != nil {
		if sets, err := s.settings.Get(ctx, u.ID); err == nil && sets != nil {
			visible = sets.OnlineVisible
		}
	}
	if !visible {
		return false, nil
	}
	online := false
	hidden := false
	if s.hub != nil && s.hub.IsOnline(u.ID) {
		status := s.hub.PresenceStatus(u.ID)
		if status == "invisible" {
			// Пользователь в сети, но скрывает присутствие.
			hidden = true
		} else {
			online = true
		}
	}
	if hidden {
		return false, nil
	}
	if online {
		return true, nil
	}
	var ls *string
	if !u.LastSeenAt.IsZero() {
		v := u.LastSeenAt.UTC().Format(time.RFC3339)
		ls = &v
	}
	return false, ls
}

// PresenceFor returns online and last_seen_at for a target user.
func (s *UserService) PresenceFor(ctx context.Context, targetID, _ string) (bool, *string) {
	u, err := s.users.GetByID(ctx, targetID)
	if err != nil {
		return false, nil
	}
	return s.presenceForUser(ctx, u)
}

// PresenceMap returns presence for a set of user ids.
func (s *UserService) PresenceMap(ctx context.Context, ids []string) map[string]PresenceInfo {
	out := make(map[string]PresenceInfo, len(ids))
	users, err := s.users.GetByIDs(ctx, ids)
	if err != nil {
		for _, id := range ids {
			out[id] = PresenceInfo{}
		}
		return out
	}
	byID := make(map[string]*authdomain.User, len(users))
	for i := range users {
		byID[users[i].ID] = &users[i]
	}
	for _, id := range ids {
		u, ok := byID[id]
		if !ok {
			out[id] = PresenceInfo{}
			continue
		}
		online, ls := s.presenceForUser(ctx, u)
		out[id] = PresenceInfo{Online: online, LastSeenAt: ls}
	}
	return out
}

func (s *UserService) enrichPublicUser(ctx context.Context, u *authdomain.User, p *authdomain.PublicUser) {
	online, ls := s.presenceForUser(ctx, u)
	p.Online = online
	p.LastSeenAt = ls
}

// GetProfile returns the current user's profile.
func (s *UserService) GetProfile(ctx context.Context, userID string) (*authdomain.PublicUser, error) {
	u, err := s.users.GetByID(ctx, userID)
	if err != nil {
		return nil, err
	}
	p := authdomain.ToPublic(u)
	s.enrichPublicUser(ctx, u, p)
	return p, nil
}

// GetPublicProfile returns a privacy-safe public profile for any user.
func (s *UserService) GetPublicProfile(ctx context.Context, userID string) (*authdomain.PublicProfile, error) {
	u, err := s.users.GetByID(ctx, userID)
	if err != nil {
		return nil, err
	}
	p := authdomain.ToPublicProfile(u)
	online, ls := s.presenceForUser(ctx, u)
	p.Online = online
	p.LastSeenAt = ls
	return p, nil
}

// UpdateProfile edits display name / avatar / username / bio.
func (s *UserService) UpdateProfile(ctx context.Context, userID string, req domain.UpdateProfileRequest) (*authdomain.PublicUser, error) {
	u, err := s.users.GetByID(ctx, userID)
	if err != nil {
		return nil, err
	}
	fields := make([]string, 0, 4)
	if req.DisplayName != "" {
		u.DisplayName = req.DisplayName
		fields = append(fields, "display_name")
	}
	if req.AvatarURL != "" {
		u.AvatarURL = req.AvatarURL
		fields = append(fields, "avatar_url")
	}
	if req.Username != "" {
		username := strings.TrimSpace(req.Username)
		if username == "" {
			return nil, errors.New("username required")
		}
		if existing, err := s.users.GetByUsername(ctx, username); err == nil {
			if existing.ID != u.ID {
				return nil, authrepo.ErrDuplicateUsername
			}
		} else if !errors.Is(err, authrepo.ErrUserNotFound) {
			return nil, err
		}
		u.Username = username
		fields = append(fields, "username")
	}
	if req.Bio != nil {
		u.Bio = *req.Bio
		fields = append(fields, "bio")
	}
	if err := s.users.Update(ctx, u); err != nil {
		return nil, err
	}
	p := authdomain.ToPublic(u)
	s.enrichPublicUser(ctx, u, p)
	s.notifyProfileUpdated(ctx, userID, fields, p)
	return p, nil
}

// UploadAvatar stores an avatar upload and updates the user's avatar_url.
func (s *UserService) UploadAvatar(ctx context.Context, userID, contentType, filename string, data []byte) (*authdomain.PublicUser, error) {
	if s.media == nil {
		return nil, errors.New("media service unavailable")
	}
	rec, err := s.media.Save(ctx, userID, mediadomain.MediaAvatar, contentType, filename, data)
	if err != nil {
		return nil, err
	}
	u, err := s.users.GetByID(ctx, userID)
	if err != nil {
		_ = s.media.Delete(ctx, rec.ID)
		return nil, err
	}
	old := u.AvatarURL
	u.AvatarURL = rec.URL
	if err := s.users.Update(ctx, u); err != nil {
		_ = s.media.Delete(ctx, rec.ID)
		return nil, err
	}
	if old != "" && old != rec.URL {
		_ = s.media.DeleteByURL(ctx, old)
	}
	p := authdomain.ToPublic(u)
	s.enrichPublicUser(ctx, u, p)
	s.notifyProfileUpdated(ctx, userID, []string{"avatar_url"}, p)
	return p, nil
}

// DeleteAvatar clears the user's avatar and removes the stored file.
func (s *UserService) DeleteAvatar(ctx context.Context, userID string) (*authdomain.PublicUser, error) {
	u, err := s.users.GetByID(ctx, userID)
	if err != nil {
		return nil, err
	}
	if u.AvatarURL != "" {
		if s.media != nil {
			_ = s.media.DeleteByURL(ctx, u.AvatarURL)
		}
		u.AvatarURL = ""
		if err := s.users.Update(ctx, u); err != nil {
			return nil, err
		}
	}
	p := authdomain.ToPublic(u)
	s.enrichPublicUser(ctx, u, p)
	s.notifyProfileUpdated(ctx, userID, []string{"avatar_url"}, p)
	return p, nil
}

// ProfileAudience returns the user plus their contacts and co-participants.
func (s *UserService) ProfileAudience(ctx context.Context, userID string) []string {
	seen := map[string]bool{userID: true}
	out := []string{userID}
	if s.contacts != nil {
		if ids, err := s.contacts.ListIDs(ctx, userID); err == nil {
			for _, id := range ids {
				if !seen[id] {
					seen[id] = true
					out = append(out, id)
				}
			}
		}
	}
	if s.chats != nil {
		if ids, err := s.chats.CoParticipantIDs(ctx, userID); err == nil {
			for _, id := range ids {
				if !seen[id] {
					seen[id] = true
					out = append(out, id)
				}
			}
		}
	}
	return out
}

func (s *UserService) notifyProfileUpdated(ctx context.Context, userID string, fields []string, user *authdomain.PublicUser) {
	payload := map[string]interface{}{
		"user_id": userID,
		"fields":  fields,
		"user":    user,
	}
	event := ws.Outbound{Type: "profile.updated", Payload: payload}
	audience := s.ProfileAudience(ctx, userID)
	if s.hub != nil {
		s.hub.SendToUsers(audience, event)
		return
	}
	if s.broadcaster != nil {
		s.broadcaster.SendToUsers(audience, event)
	}
}

// GetSettings returns the user's settings, creating defaults if missing.
func (s *UserService) GetSettings(ctx context.Context, userID string) (*domain.UserSettings, error) {
	return s.settings.Get(ctx, userID)
}

// UpdateSettings applies changes to user settings.
func (s *UserService) UpdateSettings(ctx context.Context, userID string, req domain.UpdateSettingsRequest) (*domain.UserSettings, error) {
	sets, err := s.settings.Get(ctx, userID)
	if err != nil {
		return nil, err
	}
	if req.Theme != "" {
		sets.Theme = req.Theme
	}
	if req.Language != "" {
		sets.Language = req.Language
	}
	if req.NotificationsEnabled != nil {
		sets.NotificationsEnabled = *req.NotificationsEnabled
	}
	if req.OnlineVisible != nil {
		sets.OnlineVisible = *req.OnlineVisible
	}
	if err := s.settings.Upsert(ctx, sets); err != nil {
		return nil, err
	}
	return sets, nil
}

// Search finds users by username or display name.
func (s *UserService) Search(ctx context.Context, query string, limit int) ([]authdomain.PublicUser, error) {
	users, err := s.users.Search(ctx, query, limit)
	if err != nil {
		return nil, err
	}
	out := make([]authdomain.PublicUser, 0, len(users))
	for i := range users {
		p := authdomain.ToPublic(&users[i])
		s.enrichPublicUser(ctx, &users[i], p)
		out = append(out, *p)
	}
	return out, nil
}

// Block добавляет пользователя в чёрный список.
func (s *UserService) Block(ctx context.Context, blocker, blocked string) error {
	if blocker == blocked {
		return errors.New("cannot block yourself")
	}
	return s.settings.Block(ctx, blocker, blocked)
}

// Unblock убирает пользователя из чёрного списка.
func (s *UserService) Unblock(ctx context.Context, blocker, blocked string) error {
	return s.settings.Unblock(ctx, blocker, blocked)
}

// ListBlocks возвращает чёрный список пользователя.
func (s *UserService) ListBlocks(ctx context.Context, blocker string) ([]domain.BlockedUser, error) {
	return s.settings.ListBlocks(ctx, blocker)
}

// DeleteAccount удаляет аккаунт пользователя и все связанные данные.
func (s *UserService) DeleteAccount(ctx context.Context, userID string) error {
	if s.contacts != nil {
		if err := s.contacts.DeleteAllForUser(ctx, userID); err != nil {
			return err
		}
	}
	if err := s.settings.DeleteAllForUser(ctx, userID); err != nil {
		return err
	}
	if s.chats != nil {
		if err := s.chats.RemoveUserEverywhere(ctx, userID); err != nil {
			return err
		}
	}
	return s.users.Delete(ctx, userID)
}

// ListDevices возвращает активные устройства пользователя (платформа, модель,
// ОС, IP, время регистрации/обновления) — основа функции «Мои устройства».
func (s *UserService) ListDevices(ctx context.Context, userID string) ([]notificationdomain.DeviceToken, error) {
	return s.devices.TokensForUser(ctx, userID)
}

// RemoveDevice удаляет регистрацию устройства (удалённый выход с устройства).
func (s *UserService) RemoveDevice(ctx context.Context, userID, platform string) error {
	return s.devices.Delete(ctx, userID, platform)
}

// Export возвращает полную выгрузку данных аккаунта (GDPR-экспорт):
// профиль, настройки, контакты и список чатов.
func (s *UserService) Export(ctx context.Context, userID string) (map[string]interface{}, error) {
	profile, err := s.GetProfile(ctx, userID)
	if err != nil {
		return nil, err
	}
	settings, err := s.GetSettings(ctx, userID)
	if err != nil {
		return nil, err
	}
	contacts, err := s.contacts.ListAccepted(ctx, userID)
	if err != nil {
		return nil, err
	}
	chats, err := s.chats.ListForUser(ctx, userID)
	if err != nil {
		return nil, err
	}
	chatIDs := make([]string, 0, len(chats))
	for i := range chats {
		chatIDs = append(chatIDs, chats[i].ID)
	}
	return map[string]interface{}{
		"profile":  profile,
		"settings": settings,
		"contacts": contacts,
		"chat_ids": chatIDs,
	}, nil
}
