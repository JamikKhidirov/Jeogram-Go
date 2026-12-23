package service

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jeogram/messenger/internal/config"
	"github.com/jeogram/messenger/internal/modules/media/domain"
	"github.com/jeogram/messenger/internal/modules/media/repository"
	"gorm.io/gorm"
)

// MediaService stores uploaded files (local disk or S3/MinIO), processes images
// (EXIF stripping, downscale, thumbnails) and tracks metadata by UUID.
type MediaService struct {
	cfg        config.MediaConfig
	repo       *repository.MediaRepository
	httpClient *http.Client
	storage    objectStorage
}

// NewMediaService builds a MediaService.
func NewMediaService(cfg config.MediaConfig, db *gorm.DB) (*MediaService, error) {
	store, err := newObjectStorage(context.Background(), cfg)
	if err != nil {
		return nil, err
	}
	return &MediaService{cfg: cfg, repo: repository.NewMediaRepository(db), httpClient: &http.Client{Timeout: 10 * time.Second}, storage: store}, nil
}

// StorageKind сообщает тип хранилища ("local" или "s3").
func (s *MediaService) StorageKind() string {
	if s.storage == nil {
		return "local"
	}
	return s.storage.Kind()
}

// Save validates, processes and persists an uploaded file, returning metadata (with id).
func (s *MediaService) Save(ctx context.Context, ownerID string, mediaType domain.MediaType, contentType, filename string, data []byte) (*domain.MediaRecord, error) {
	contentType = strings.ToLower(strings.TrimSpace(strings.Split(contentType, ";")[0]))
	// Browsers and multipart clients often send application/octet-stream (or
	// no Content-Type at all) for the form part. Sniff the actual bytes so
	// valid images/audio/video/documents are not rejected just because the
	// part header was generic.
	if contentType == "" || contentType == "application/octet-stream" {
		detected := strings.ToLower(strings.TrimSpace(strings.Split(http.DetectContentType(data), ";")[0]))
		if detected != "" && detected != "application/octet-stream" {
			contentType = detected
		}
	}
	ext := strings.ToLower(filepath.Ext(filename))
	if !allowed(s.AllowedTypes(mediaType), contentType) {
		return nil, fmt.Errorf("unsupported content type %q for %s", contentType, mediaType)
	}
	if !allowed(s.AllowedExts(mediaType), ext) {
		return nil, fmt.Errorf("unsupported extension %q for %s", ext, mediaType)
	}
	if int64(len(data)) > s.cfg.MaxFileSize {
		return nil, fmt.Errorf("file too large: max %d bytes", s.cfg.MaxFileSize)
	}

	id := uuid.NewString()
	var (
		thumbData []byte
		thumbExt  string
		thumbCT   string
		width     int
		height    int
	)
	isImage := mediaType == domain.MediaImage || mediaType == domain.MediaAvatar || mediaType == domain.MediaGif || mediaType == domain.MediaSticker
	if isImage {
		if processed, ok := processImage(data, contentType, s.cfg); ok {
			data = processed.Main
			contentType = processed.ContentType
			if processed.Ext != "" {
				ext = processed.Ext
			}
			width, height = processed.Width, processed.Height
			thumbData, thumbExt, thumbCT = processed.Thumbnail, processed.ThumbnailExt, processed.ThumbContentTy
		} else {
			width, height = imageDimensions(data)
		}
	}
	stored := fmt.Sprintf("%s%s", id, ext)
	key := fmt.Sprintf("%s/%s", mediaType, stored)
	if err := s.storage.Put(ctx, key, data, contentType); err != nil {
		return nil, err
	}
	base := strings.TrimRight(s.cfg.BaseURL, "/")
	rec := &domain.MediaRecord{
		OwnerID:     ownerID,
		Type:        mediaType,
		ContentType: contentType,
		Filename:    filename,
		URL:         base + "/" + key,
		StorageKey:  key,
		Width:       width,
		Height:      height,
		Size:        int64(len(data)),
		CreatedAt:   time.Now(),
	}
	if len(thumbData) > 0 && thumbExt != "" {
		thumbKey := fmt.Sprintf("%s/%s.thumb%s", mediaType, id, thumbExt)
		if err := s.storage.Put(ctx, thumbKey, thumbData, thumbCT); err == nil {
			rec.ThumbnailKey = thumbKey
			rec.ThumbnailURL = base + "/" + thumbKey
		}
	}
	if s.repo != nil {
		if err := s.repo.Create(ctx, rec); err != nil {
			_ = s.storage.Delete(ctx, key)
			if rec.ThumbnailKey != "" {
				_ = s.storage.Delete(ctx, rec.ThumbnailKey)
			}
			return nil, err
		}
	}
	return rec, nil
}

// Get returns media metadata by id.
func (s *MediaService) Get(ctx context.Context, id string) (*domain.MediaRecord, error) {
	if s.repo == nil {
		return nil, repository.ErrMediaNotFound
	}
	return s.repo.Get(ctx, id)
}

// Delete removes the media record and the underlying file(s).
func (s *MediaService) Delete(ctx context.Context, id string) error {
	if s.repo == nil {
		return repository.ErrMediaNotFound
	}
	rec, err := s.repo.Get(ctx, id)
	if err != nil {
		return err
	}
	key := rec.StorageKey
	if key == "" {
		key, _ = s.KeyForURL(rec.URL)
	}
	if key != "" {
		_ = s.storage.Delete(ctx, key)
	}
	if rec.ThumbnailKey != "" {
		_ = s.storage.Delete(ctx, rec.ThumbnailKey)
	}
	return s.repo.Delete(ctx, id)
}

// KeyForURL resolves a stored public URL back to its storage key.
func (s *MediaService) KeyForURL(url string) (string, error) {
	trimmed := strings.TrimPrefix(url, strings.TrimRight(s.cfg.BaseURL, "/")+"/")
	if trimmed == url || trimmed == "" {
		return "", fmt.Errorf("invalid media url")
	}
	trimmed = strings.TrimLeft(trimmed, "/")
	if strings.Contains(trimmed, "..") {
		return "", fmt.Errorf("path traversal denied")
	}
	return trimmed, nil
}

// LoadByKey reads an object from storage by key.
func (s *MediaService) LoadByKey(ctx context.Context, key string) ([]byte, error) {
	if key == "" || strings.Contains(key, "..") {
		return nil, fmt.Errorf("invalid media key")
	}
	return s.storage.Get(ctx, strings.TrimLeft(key, "/"))
}

// LoadByURL reads an object from storage by its public URL.
func (s *MediaService) LoadByURL(ctx context.Context, url string) ([]byte, error) {
	key, err := s.KeyForURL(url)
	if err != nil {
		return nil, err
	}
	return s.LoadByKey(ctx, key)
}

// LoadThumbnail reads the thumbnail of a record; if no thumbnail exists it
// falls back to the original file.
func (s *MediaService) LoadThumbnail(ctx context.Context, rec *domain.MediaRecord) ([]byte, error) {
	if rec.ThumbnailKey != "" {
		if data, err := s.LoadByKey(ctx, rec.ThumbnailKey); err == nil {
			return data, nil
		}
	}
	if rec.StorageKey != "" {
		return s.LoadByKey(ctx, rec.StorageKey)
	}
	return s.LoadByURL(ctx, rec.URL)
}

// DeleteByURL removes a stored file and its media record by public URL.
// Missing records/files are ignored so callers can safely replace avatars.
func (s *MediaService) DeleteByURL(ctx context.Context, url string) error {
	if s.repo != nil {
		if rec, err := s.repo.FindByURL(ctx, url); err == nil && rec != nil {
			return s.Delete(ctx, rec.ID)
		}
	}
	if key, err := s.KeyForURL(url); err == nil {
		_ = s.storage.Delete(ctx, key)
	}
	return nil
}

// GIFSearchEnabled reports whether Tenor GIF search is configured.
func (s *MediaService) GIFSearchEnabled() bool { return strings.TrimSpace(s.cfg.TenorAPIKey) != "" }

// SearchGIF queries Tenor for GIFs matching the given query.
func (s *MediaService) SearchGIF(ctx context.Context, query string, limit int) ([]domain.GIFResult, error) {
	if !s.GIFSearchEnabled() {
		return nil, fmt.Errorf("gif search is not configured")
	}
	if limit <= 0 || limit > 50 {
		limit = 20
	}
	client := s.httpClient
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}
	q := url.Values{}
	q.Set("q", query)
	q.Set("key", s.cfg.TenorAPIKey)
	q.Set("client_key", "jeogram")
	q.Set("limit", strconv.Itoa(limit))
	q.Set("media_filter", "gif,tinygif")
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://tenor.googleapis.com/v2/search?"+q.Encode(), nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("tenor search failed: %d", resp.StatusCode)
	}
	var payload struct {
		Results []struct {
			ID                 string `json:"id"`
			ContentDescription string `json:"content_description"`
			MediaFormats       map[string]struct {
				URL string `json:"url"`
				Dim []int  `json:"dims"`
			} `json:"media_formats"`
		} `json:"results"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return nil, err
	}
	out := make([]domain.GIFResult, 0, len(payload.Results))
	for _, r := range payload.Results {
		gif := r.MediaFormats["gif"]
		if gif.URL == "" {
			gif = r.MediaFormats["tinygif"]
		}
		if gif.URL == "" {
			continue
		}
		preview := r.MediaFormats["tinygif"].URL
		if preview == "" {
			preview = r.MediaFormats["gif"].URL
		}
		item := domain.GIFResult{
			ID:          r.ID,
			Title:       r.ContentDescription,
			URL:         gif.URL,
			PreviewURL:  preview,
			ContentType: "image/gif",
		}
		if len(gif.Dim) >= 2 {
			item.Width, item.Height = gif.Dim[0], gif.Dim[1]
		}
		out = append(out, item)
	}
	return out, nil
}

// AllowedTypes returns the allowed MIME types for a media type.
func (s *MediaService) AllowedTypes(m domain.MediaType) []string {
	return domain.AllowedContentTypes[m]
}

// AllowedExts returns the allowed file extensions for a media type.
func (s *MediaService) AllowedExts(m domain.MediaType) []string { return domain.AllowedExtensions[m] }

// BaseURL returns the configured public base URL for media.
func (s *MediaService) BaseURL() string { return s.cfg.BaseURL }

func allowed(list []string, val string) bool {
	for _, v := range list {
		if strings.EqualFold(v, val) {
			return true
		}
	}
	return false
}
