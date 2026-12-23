package repository

import (
	"context"
	"errors"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jeogram/messenger/internal/modules/message/domain"
	"github.com/jeogram/messenger/internal/pkg/ids"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// ErrMessageNotFound indicates a missing message.
var ErrMessageNotFound = errors.New("message not found")

// MessageRepository persists messages.
type MessageRepository struct {
	db *gorm.DB
}

func NewMessageRepository(db *gorm.DB) *MessageRepository {
	return &MessageRepository{db: db}
}

func (r *MessageRepository) Create(ctx context.Context, m *domain.Message) error {
	if m.ID == "" {
		m.ID = uuid.NewString()
	}
	if m.CreatedAt.IsZero() {
		m.CreatedAt = time.Now()
	}
	return r.db.WithContext(ctx).Create(m).Error
}

func (r *MessageRepository) Get(ctx context.Context, id string) (*domain.Message, error) {
	if !ids.Valid(id) {
		return nil, ErrMessageNotFound
	}
	var m domain.Message
	err := r.db.WithContext(ctx).Where("id = ? AND deleted_at IS NULL", id).First(&m).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrMessageNotFound
	}
	if err != nil {
		return nil, err
	}
	if m.ExpiresAt != nil && !m.ExpiresAt.After(time.Now()) {
		return nil, ErrMessageNotFound
	}
	return &m, nil
}

func (r *MessageRepository) List(ctx context.Context, chatID string, limit, offset int) ([]domain.Message, error) {
	var msgs []domain.Message
	now := time.Now()
	err := r.db.WithContext(ctx).
		Where("chat_id = ? AND deleted_at IS NULL AND (expires_at IS NULL OR expires_at > ?)", chatID, now).
		Order("created_at DESC").
		Limit(limit).Offset(offset).
		Find(&msgs).Error
	return msgs, err
}

func (r *MessageRepository) Update(ctx context.Context, m *domain.Message) error {
	return r.db.WithContext(ctx).Save(m).Error
}

func (r *MessageRepository) CountUnread(ctx context.Context, chatID, userID string) (int64, error) {
	var count int64
	err := r.db.WithContext(ctx).
		Raw(`SELECT COUNT(*) FROM messages m
			 WHERE m.chat_id = ? AND m.sender_id <> ? AND m.deleted_at IS NULL
			 AND NOT EXISTS (
				SELECT 1 FROM message_reads mr
				WHERE mr.message_id = m.id AND mr.user_id = ?)`,
			chatID, userID, userID).
		Scan(&count).Error
	return count, err
}

// SaveReadReceipts records per-user read receipts for messages idempotently.
func (r *MessageRepository) SaveReadReceipts(ctx context.Context, userID string, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	now := time.Now()
	rows := make([]domain.ReadReceipt, 0, len(ids))
	for _, id := range ids {
		rows = append(rows, domain.ReadReceipt{MessageID: id, UserID: userID, ReadAt: now})
	}
	return r.db.WithContext(ctx).
		Clauses(clause.OnConflict{DoNothing: true}).
		CreateInBatches(rows, 100).Error
}

// ReadReceipts returns reader user ids for the given messages.
func (r *MessageRepository) ReadReceipts(ctx context.Context, ids []string) (map[string][]string, error) {
	out := make(map[string][]string, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	var rows []domain.ReadReceipt
	if err := r.db.WithContext(ctx).
		Where("message_id IN ?", ids).
		Order("read_at ASC, user_id ASC").
		Find(&rows).Error; err != nil {
		return nil, err
	}
	for _, row := range rows {
		out[row.MessageID] = append(out[row.MessageID], row.UserID)
	}
	for id, readers := range out {
		sort.Strings(readers)
		out[id] = dedupeStrings(readers)
	}
	return out, nil
}

// FilterIDsInChat keeps only ids of non-deleted messages belonging to chatID.
func (r *MessageRepository) FilterIDsInChat(ctx context.Context, chatID string, ids []string) ([]string, error) {
	if len(ids) == 0 {
		return []string{}, nil
	}
	var found []string
	if err := r.db.WithContext(ctx).Model(&domain.Message{}).
		Where("chat_id = ? AND id IN ? AND deleted_at IS NULL", chatID, ids).
		Pluck("id", &found).Error; err != nil {
		return nil, err
	}
	seen := make(map[string]bool, len(found))
	out := make([]string, 0, len(found))
	for _, id := range found {
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out, nil
}

// LastMessage returns the latest visible message in a chat, or nil when empty.
func (r *MessageRepository) LastMessage(ctx context.Context, chatID string) (*domain.Message, error) {
	var m domain.Message
	err := r.db.WithContext(ctx).
		Where("chat_id = ? AND deleted_at IS NULL", chatID).
		Order("created_at DESC").
		First(&m).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &m, nil
}

func dedupeStrings(in []string) []string {
	if len(in) == 0 {
		return in
	}
	out := in[:1]
	for _, s := range in[1:] {
		if s != out[len(out)-1] {
			out = append(out, s)
		}
	}
	return out
}

// --- Реакции ---

func (r *MessageRepository) UpsertReaction(ctx context.Context, react *domain.Reaction) error {
	react.CreatedAt = time.Now()
	var existing domain.Reaction
	err := r.db.WithContext(ctx).Where("message_id = ? AND user_id = ? AND emoji = ?", react.MessageID, react.UserID, react.Emoji).First(&existing).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return r.db.WithContext(ctx).Create(react).Error
	}
	if err != nil {
		return err
	}
	return nil
}

func (r *MessageRepository) DeleteReaction(ctx context.Context, messageID, userID, emoji string) error {
	return r.db.WithContext(ctx).
		Where("message_id = ? AND user_id = ? AND emoji = ?", messageID, userID, emoji).
		Delete(&domain.Reaction{}).Error
}

// ReactionsSummary возвращает агрегированные реакции по эмодзи.
func (r *MessageRepository) ReactionsSummary(ctx context.Context, messageID string) ([]domain.ReactionSummary, error) {
	var reactions []domain.Reaction
	if err := r.db.WithContext(ctx).Where("message_id = ?", messageID).Find(&reactions).Error; err != nil {
		return nil, err
	}
	byEmoji := map[string]*domain.ReactionSummary{}
	for _, react := range reactions {
		s, ok := byEmoji[react.Emoji]
		if !ok {
			s = &domain.ReactionSummary{Emoji: react.Emoji}
			byEmoji[react.Emoji] = s
		}
		s.Count++
		s.Users = append(s.Users, react.UserID)
	}
	out := make([]domain.ReactionSummary, 0, len(byEmoji))
	for _, s := range byEmoji {
		sort.Strings(s.Users)
		s.Users = dedupeStrings(s.Users)
		s.Count = len(s.Users)
		out = append(out, *s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Emoji < out[j].Emoji })
	return out, nil
}

// --- Закреплённые сообщения ---

func (r *MessageRepository) Pin(ctx context.Context, chatID, messageID, userID string) error {
	pm := domain.PinnedMessage{ChatID: chatID, MessageID: messageID, PinnedBy: userID, CreatedAt: time.Now()}
	return r.db.WithContext(ctx).Save(&pm).Error
}

func (r *MessageRepository) Unpin(ctx context.Context, chatID, messageID string) error {
	return r.db.WithContext(ctx).
		Where("chat_id = ? AND message_id = ?", chatID, messageID).
		Delete(&domain.PinnedMessage{}).Error
}

func (r *MessageRepository) IsPinned(ctx context.Context, messageID string) (bool, error) {
	var count int64
	err := r.db.WithContext(ctx).Model(&domain.PinnedMessage{}).Where("message_id = ?", messageID).Count(&count).Error
	return count > 0, err
}

// --- Поиск сообщений ---

func (r *MessageRepository) SearchInChat(ctx context.Context, chatID, query string, limit int) ([]domain.Message, error) {
	var msgs []domain.Message
	now := time.Now()
	q := r.db.WithContext(ctx).
		Where("chat_id = ? AND deleted_at IS NULL AND (expires_at IS NULL OR expires_at > ?)", chatID, now)
	if r.db.Dialector.Name() == "postgres" {
		q = q.Where("search_vector @@ websearch_to_tsquery('simple', ?)", query)
	} else {
		q = q.Where("text LIKE ?", "%"+query+"%")
	}
	err := q.Order("created_at DESC").Limit(limit).Find(&msgs).Error
	return msgs, err
}

func (r *MessageRepository) SearchGlobal(ctx context.Context, userID, query string, limit int) ([]domain.Message, error) {
	var msgs []domain.Message
	now := time.Now()
	q := r.db.WithContext(ctx).
		Joins("JOIN chat_participants cp ON cp.chat_id = messages.chat_id").
		Where("cp.user_id = ? AND messages.deleted_at IS NULL AND (messages.expires_at IS NULL OR messages.expires_at > ?)", userID, now)
	if r.db.Dialector.Name() == "postgres" {
		q = q.Where("messages.search_vector @@ websearch_to_tsquery('simple', ?)", query)
	} else {
		q = q.Where("messages.text LIKE ?", "%"+query+"%")
	}
	err := q.Order("messages.created_at DESC").Limit(limit).Find(&msgs).Error
	return msgs, err
}

// ExpireMessages помечает истёкшие исчезающие сообщения удалёнными для всех и
// возвращает их список для realtime-уведомления.
func (r *MessageRepository) ExpireMessages(ctx context.Context, now time.Time) ([]domain.Message, error) {
	var msgs []domain.Message
	if err := r.db.WithContext(ctx).
		Where("expires_at IS NOT NULL AND expires_at <= ? AND deleted_for_all_at IS NULL", now).
		Limit(500).Find(&msgs).Error; err != nil {
		return nil, err
	}
	if len(msgs) == 0 {
		return msgs, nil
	}
	ids := make([]string, 0, len(msgs))
	for i := range msgs {
		ids = append(ids, msgs[i].ID)
		msgs[i].DeletedForAllAt = &now
		msgs[i].DeletedAt = &now
	}
	if err := r.db.WithContext(ctx).Model(&domain.Message{}).
		Where("id IN ?", ids).
		Updates(map[string]interface{}{"deleted_for_all_at": now, "deleted_at": now}).Error; err != nil {
		return nil, err
	}
	return msgs, nil
}

// --- Опросы ---

func (r *MessageRepository) CreatePoll(ctx context.Context, p *domain.Poll) error {
	if p.ID == "" {
		p.ID = uuid.NewString()
	}
	if p.CreatedAt.IsZero() {
		p.CreatedAt = time.Now()
	}
	return r.db.WithContext(ctx).Create(p).Error
}

func (r *MessageRepository) GetPoll(ctx context.Context, id string) (*domain.Poll, error) {
	if !ids.Valid(id) {
		return nil, ErrMessageNotFound
	}
	var p domain.Poll
	if err := r.db.WithContext(ctx).Where("id = ?", id).First(&p).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrMessageNotFound
		}
		return nil, err
	}
	return &p, nil
}

func (r *MessageRepository) GetPollByMessage(ctx context.Context, messageID string) (*domain.Poll, error) {
	var p domain.Poll
	if err := r.db.WithContext(ctx).Where("message_id = ?", messageID).First(&p).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrMessageNotFound
		}
		return nil, err
	}
	return &p, nil
}

func (r *MessageRepository) ListPollsByMessageIDs(ctx context.Context, messageIDs []string) (map[string]*domain.Poll, error) {
	out := make(map[string]*domain.Poll, len(messageIDs))
	if len(messageIDs) == 0 {
		return out, nil
	}
	var polls []domain.Poll
	if err := r.db.WithContext(ctx).Where("message_id IN ?", messageIDs).Find(&polls).Error; err != nil {
		return nil, err
	}
	for i := range polls {
		p := polls[i]
		out[p.MessageID] = &p
	}
	return out, nil
}

func (r *MessageRepository) ListPollVotes(ctx context.Context, pollIDs []string) ([]domain.PollVote, error) {
	var votes []domain.PollVote
	if len(pollIDs) == 0 {
		return votes, nil
	}
	err := r.db.WithContext(ctx).Where("poll_id IN ?", pollIDs).Find(&votes).Error
	return votes, err
}

func (r *MessageRepository) AddPollVote(ctx context.Context, vote *domain.PollVote) error {
	vote.CreatedAt = time.Now()
	return r.db.WithContext(ctx).
		Clauses(clause.OnConflict{DoNothing: true}).
		Create(vote).Error
}

func (r *MessageRepository) DeletePollVote(ctx context.Context, pollID, userID string, optionIndex int) error {
	return r.db.WithContext(ctx).
		Where("poll_id = ? AND user_id = ? AND option_index = ?", pollID, userID, optionIndex).
		Delete(&domain.PollVote{}).Error
}

func (r *MessageRepository) DeleteUserPollVotes(ctx context.Context, pollID, userID string) error {
	return r.db.WithContext(ctx).
		Where("poll_id = ? AND user_id = ?", pollID, userID).
		Delete(&domain.PollVote{}).Error
}

// --- Превью ссылок ---

func (r *MessageRepository) GetLinkPreview(ctx context.Context, urlHash string) (*domain.LinkPreview, error) {
	var p domain.LinkPreview
	if err := r.db.WithContext(ctx).Where("url_hash = ?", urlHash).First(&p).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &p, nil
}

func (r *MessageRepository) UpsertLinkPreview(ctx context.Context, p *domain.LinkPreview) error {
	if p.FetchedAt.IsZero() {
		p.FetchedAt = time.Now()
	}
	return r.db.WithContext(ctx).
		Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "url_hash"}},
			DoUpdates: clause.AssignmentColumns([]string{"url", "title", "description", "image_url", "site_name", "type", "fetched_at", "expires_at"}),
		}).Create(p).Error
}

// ListPinned возвращает закреплённые сообщения чата.
func (r *MessageRepository) ListPinned(ctx context.Context, chatID string, limit int) ([]domain.Message, error) {
	var pins []domain.PinnedMessage
	if err := r.db.WithContext(ctx).
		Where("chat_id = ?", chatID).
		Order("created_at DESC").Limit(limit).
		Find(&pins).Error; err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(pins))
	for _, p := range pins {
		ids = append(ids, p.MessageID)
	}
	if len(ids) == 0 {
		return []domain.Message{}, nil
	}
	byID, err := r.MessagesByIDs(ctx, ids)
	if err != nil {
		return nil, err
	}
	out := make([]domain.Message, 0, len(ids))
	for _, id := range ids {
		if m, ok := byID[id]; ok {
			out = append(out, m)
		}
	}
	return out, nil
}

// DeleteAll мягко удаляет все сообщения чата (очистка истории).
func (r *MessageRepository) DeleteAll(ctx context.Context, chatID string) error {
	return r.db.WithContext(ctx).
		Where("chat_id = ? AND deleted_at IS NULL", chatID).
		Delete(&domain.Message{}).Error
}

// DueScheduled возвращает отложенные сообщения, время публикации которых наступило.
func (r *MessageRepository) DueScheduled(ctx context.Context, now time.Time) ([]domain.Message, error) {
	var msgs []domain.Message
	err := r.db.WithContext(ctx).
		Where("status = ? AND scheduled_at IS NOT NULL AND scheduled_at <= ?", domain.StatusScheduled, now).
		Order("scheduled_at ASC").
		Find(&msgs).Error
	return msgs, err
}

// ListMedia возвращает медиа-сообщения чата (изображения и голосовые).
func (r *MessageRepository) ListMedia(ctx context.Context, chatID string, limit int) ([]domain.Message, error) {
	var msgs []domain.Message
	err := r.db.WithContext(ctx).
		Where("chat_id = ? AND deleted_at IS NULL AND type IN ?", chatID, []string{
			string(domain.TypeImage), string(domain.TypeVoice), string(domain.TypeVideo),
			string(domain.TypeDocument), string(domain.TypeGif), string(domain.TypeSticker),
		}).
		Order("created_at DESC").Limit(limit).Find(&msgs).Error
	return msgs, err
}

// ReplyPreview возвращает краткий текст сообщения, на которое идёт ответ.
func (r *MessageRepository) ReplyPreview(ctx context.Context, replyToID string) (string, error) {
	if !ids.Valid(replyToID) {
		return "", nil
	}
	var m domain.Message
	err := r.db.WithContext(ctx).Where("id = ? AND deleted_at IS NULL", replyToID).First(&m).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if m.Type == domain.TypeText {
		return m.Text, nil
	}
	return string(m.Type), nil
}

// --- Оптимизированные пакетные выборки (устраняют N+1 при списках) ---

// ReactionsSummaryBulk агрегирует реакции сразу для набора сообщений.
func (r *MessageRepository) ReactionsSummaryBulk(ctx context.Context, messageIDs []string) (map[string][]domain.ReactionSummary, error) {
	out := make(map[string][]domain.ReactionSummary, len(messageIDs))
	if len(messageIDs) == 0 {
		return out, nil
	}
	var reactions []domain.Reaction
	if err := r.db.WithContext(ctx).Where("message_id IN ?", messageIDs).Find(&reactions).Error; err != nil {
		return nil, err
	}
	groups := map[string]*domain.ReactionSummary{}
	keys := []string{}
	for _, react := range reactions {
		key := react.MessageID + "|" + react.Emoji
		s, ok := groups[key]
		if !ok {
			s = &domain.ReactionSummary{Emoji: react.Emoji}
			groups[key] = s
			keys = append(keys, key)
		}
		s.Count++
		s.Users = append(s.Users, react.UserID)
	}
	for _, key := range keys {
		idx := strings.IndexByte(key, '|')
		msgID := key[:idx]
		s := groups[key]
		sort.Strings(s.Users)
		s.Users = dedupeStrings(s.Users)
		s.Count = len(s.Users)
		out[msgID] = append(out[msgID], *s)
	}
	for msgID := range out {
		sort.Slice(out[msgID], func(i, j int) bool { return out[msgID][i].Emoji < out[msgID][j].Emoji })
	}
	return out, nil
}

// IsPinnedBulk возвращает признак закрепления для набора сообщений.
func (r *MessageRepository) IsPinnedBulk(ctx context.Context, messageIDs []string) (map[string]bool, error) {
	out := make(map[string]bool, len(messageIDs))
	if len(messageIDs) == 0 {
		return out, nil
	}
	var rows []struct {
		MessageID string
	}
	if err := r.db.WithContext(ctx).Model(&domain.PinnedMessage{}).
		Where("message_id IN ?", messageIDs).
		Select("message_id").Find(&rows).Error; err != nil {
		return nil, err
	}
	for _, row := range rows {
		out[row.MessageID] = true
	}
	return out, nil
}

// MessagesByIDs загружает сообщения по ID одним запросом (для превью ответов).
func (r *MessageRepository) MessagesByIDs(ctx context.Context, ids []string) (map[string]domain.Message, error) {
	out := make(map[string]domain.Message, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	var msgs []domain.Message
	if err := r.db.WithContext(ctx).Where("id IN ? AND deleted_at IS NULL", ids).Find(&msgs).Error; err != nil {
		return nil, err
	}
	for i := range msgs {
		if msgs[i].ExpiresAt != nil && !msgs[i].ExpiresAt.After(time.Now()) {
			continue
		}
		out[msgs[i].ID] = msgs[i]
	}
	return out, nil
}
