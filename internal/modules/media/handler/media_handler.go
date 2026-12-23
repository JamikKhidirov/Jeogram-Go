package handler

import (
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/jeogram/messenger/internal/modules/media/domain"
	"github.com/jeogram/messenger/internal/modules/media/service"
	"github.com/jeogram/messenger/internal/pkg/auth"
	"github.com/jeogram/messenger/internal/pkg/middleware"
	"github.com/jeogram/messenger/internal/pkg/response"
)

// MediaHandler handles uploads and static serving of media.
type MediaHandler struct {
	svc           *service.MediaService
	jwt           *auth.JWT
	recordingsDir string
}

func NewMediaHandler(svc *service.MediaService, jwt *auth.JWT) *MediaHandler {
	return &MediaHandler{svc: svc, jwt: jwt}
}

// SetRecordingsDir sets the directory containing LiveKit Egress recordings
// served by GET /recordings/{file}.
func (h *MediaHandler) SetRecordingsDir(dir string) {
	h.recordingsDir = strings.TrimSpace(dir)
}

// RegisterRoutes mounts media endpoints.
//
//	@Summary	Upload media (image, voice, video or document)
//	@Tags		media
//	@Accept		multipart/form-data
//	@Produce	json
//	@Param		type	formData	string	true	"image|voice|video|document"
//	@Param		file	formData	file	true	"file to upload"
//	@Success	201	{object}	response.APIResponse
//	@Router		/media/upload [post]
//	@Security	BearerAuth
func (h *MediaHandler) RegisterRoutes(r chi.Router) {
	r.With(middleware.JWTAuth(h.jwt)).Post("/media/upload", h.Upload)
	r.Get("/media/gif/search", h.GIFSearch)
	r.Get("/media/{type}/{file}", h.Serve)
	r.Get("/recordings/{file}", h.ServeRecording)
	r.Get("/media/{id}/download", h.Download)
	r.Get("/media/{id}/thumbnail", h.Thumbnail)
	r.Get("/media/{id}", h.GetByID)
	r.With(middleware.JWTAuth(h.jwt)).Delete("/media/{id}", h.DeleteMedia)
}

// Upload загружает медиафайл и возвращает его id + URL.
// @Summary Загрузить медиа
// @Tags media
// @Accept multipart/form-data
// @Produce json
// @Security BearerAuth
// @Param type formData string true "image|voice|video|document"
// @Param file formData file true "файл"
// @Success 201 {object} response.APIResponse
// @Router /media/upload [post]
func (h *MediaHandler) Upload(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseMultipartForm(32 << 20); err != nil {
		response.WriteError(w, http.StatusBadRequest, "bad_request", "could not parse multipart form")
		return
	}
	mediaType := domain.MediaType(r.FormValue("type"))
	switch mediaType {
	case domain.MediaImage, domain.MediaVoice, domain.MediaVideo, domain.MediaDocument,
		domain.MediaAvatar, domain.MediaGif, domain.MediaSticker:
		// ok
	default:
		response.WriteError(w, http.StatusBadRequest, "bad_request", "type must be one of image|voice|video|document|avatar|gif|sticker")
		return
	}
	file, header, err := r.FormFile("file")
	if err != nil {
		response.WriteError(w, http.StatusBadRequest, "bad_request", "file field is required")
		return
	}
	defer file.Close()
	data, err := io.ReadAll(file)
	if err != nil {
		response.WriteError(w, http.StatusInternalServerError, "internal_error", "could not read file")
		return
	}
	owner := middleware.UserID(r)
	rec, err := h.svc.Save(r.Context(), owner, mediaType, header.Header.Get("Content-Type"), header.Filename, data)
	if err != nil {
		response.WriteError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	response.WriteCreated(w, map[string]interface{}{
		"id": rec.ID, "url": rec.URL, "type": string(rec.Type),
		"thumbnail_url": rec.ThumbnailURL, "width": rec.Width, "height": rec.Height,
		"size": rec.Size, "content_type": rec.ContentType,
	})
}

// Serve отдаёт загруженный медиафайл по URL.
// @Summary Отдать медиафайл
// @Tags media
// @Produce application/octet-stream
// @Param type path string true "image|voice|video|document"
// @Param file path string true "имя файла"
// @Success 200
// @Router /media/{type}/{file} [get]
func (h *MediaHandler) Serve(w http.ResponseWriter, r *http.Request) {
	mediaType := chi.URLParam(r, "type")
	file := chi.URLParam(r, "file")
	key := mediaType + "/" + file
	data, err := h.svc.LoadByKey(r.Context(), key)
	if err != nil {
		response.WriteError(w, http.StatusNotFound, "not_found", "media not found")
		return
	}
	writeMediaBytes(w, data, contentTypeForKey(key))
}

// ServeRecording отдаёт готовую запись звонка (MP4) из RTC_RECORDING_DIR.
// Поддерживает Range-запросы для воспроизведения видео на клиентах.
// @Summary Получить запись звонка
// @Tags media
// @Produce video/mp4
// @Param file path string true "имя файла записи (например jeogram_<call_id>.mp4)"
// @Success 200
// @Router /recordings/{file} [get]
func (h *MediaHandler) ServeRecording(w http.ResponseWriter, r *http.Request) {
	file := chi.URLParam(r, "file")
	if h.recordingsDir == "" || file == "" || file == "." || file == ".." ||
		strings.ContainsAny(file, `/\`) || filepath.Base(file) != file {
		response.WriteError(w, http.StatusNotFound, "not_found", "recording not found")
		return
	}
	full := filepath.Join(h.recordingsDir, file)
	rel, err := filepath.Rel(h.recordingsDir, full)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		response.WriteError(w, http.StatusNotFound, "not_found", "recording not found")
		return
	}
	f, err := os.Open(full)
	if err != nil {
		response.WriteError(w, http.StatusNotFound, "not_found", "recording not found")
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || info.IsDir() {
		response.WriteError(w, http.StatusNotFound, "not_found", "recording not found")
		return
	}
	w.Header().Set("Content-Type", "video/mp4")
	w.Header().Set("Content-Disposition", contentDisposition("inline", file))
	w.Header().Set("Cache-Control", "private, max-age=3600")
	http.ServeContent(w, r, file, info.ModTime(), f)
}

// GetByID отдаёт файл по id (inline, с корректным Content-Type) и метаданные.
//
//	@Summary	Получить файл по id
//	@Tags		media
//	@Produce	application/octet-stream
//	@Param		id	path		string	true	"id медиафайла"
//	@Success	200
//	@Router		/media/{id} [get]
func (h *MediaHandler) GetByID(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	rec, err := h.svc.Get(r.Context(), id)
	if err != nil {
		response.WriteError(w, http.StatusNotFound, "not_found", "media not found")
		return
	}
	data, err := h.svc.LoadByURL(r.Context(), rec.URL)
	if err != nil {
		response.WriteError(w, http.StatusNotFound, "not_found", "media not found")
		return
	}
	ct := rec.ContentType
	if ct == "" {
		ct = contentTypeForKey(rec.StorageKey)
	}
	writeMediaBytes(w, data, ct)
}

// Download отдаёт файл по id как вложение (Content-Disposition: attachment).
// @Summary Скачать файл по id
// @Tags media
// @Produce application/octet-stream
// @Param id path string true "id медиафайла"
// @Success 200
// @Router /media/{id}/download [get]
func (h *MediaHandler) Download(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	rec, err := h.svc.Get(r.Context(), id)
	if err != nil {
		response.WriteError(w, http.StatusNotFound, "not_found", "media not found")
		return
	}
	data, err := h.svc.LoadByURL(r.Context(), rec.URL)
	if err != nil {
		response.WriteError(w, http.StatusNotFound, "not_found", "media not found")
		return
	}
	w.Header().Set("Content-Disposition", contentDisposition("attachment", rec.Filename))
	writeMediaBytes(w, data, rec.ContentType)
}

// Thumbnail отдаёт превью (для image/video — сам файл; для документов — 404).
// @Summary Получить превью/миниатюру
// @Tags media
// @Produce application/octet-stream
// @Param id path string true "id медиафайла"
// @Success 200
// @Router /media/{id}/thumbnail [get]
func (h *MediaHandler) Thumbnail(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	rec, err := h.svc.Get(r.Context(), id)
	if err != nil {
		response.WriteError(w, http.StatusNotFound, "not_found", "media not found")
		return
	}
	if rec.Type != domain.MediaImage && rec.Type != domain.MediaVideo &&
		rec.Type != domain.MediaAvatar && rec.Type != domain.MediaGif &&
		rec.Type != domain.MediaSticker && rec.Type != domain.MediaDocument {
		response.WriteError(w, http.StatusNotFound, "not_found", "no thumbnail for this media type")
		return
	}
	data, err := h.svc.LoadThumbnail(r.Context(), rec)
	if err != nil {
		response.WriteError(w, http.StatusNotFound, "not_found", "media not found")
		return
	}
	ct := rec.ContentType
	if rec.ThumbnailKey != "" {
		ct = contentTypeForKey(rec.ThumbnailKey)
	}
	writeMediaBytes(w, data, ct)
}

func contentTypeForKey(key string) string {
	ext := strings.ToLower(filepath.Ext(key))
	if ct := mime.TypeByExtension(ext); ct != "" {
		return ct
	}
	switch ext {
	case ".webp":
		return "image/webp"
	case ".mkv":
		return "video/x-matroska"
	}
	return "application/octet-stream"
}

func contentDisposition(kind, filename string) string {
	filename = strings.TrimSpace(filename)
	filename = strings.NewReplacer("\r", "", "\n", "", "\x00", "").Replace(filename)
	if filename == "" {
		filename = "download"
	}
	value := mime.FormatMediaType(kind, map[string]string{"filename": filename})
	if value == "" {
		return kind + `; filename="download"`
	}
	return value
}

func writeMediaBytes(w http.ResponseWriter, data []byte, contentType string) {
	if contentType != "" {
		w.Header().Set("Content-Type", contentType)
	}
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	_, _ = w.Write(data)
}

// GIFSearch ищет GIF через Tenor (требует TENOR_API_KEY).
// @Summary Поиск GIF
// @Tags media
// @Produce json
// @Param q query string true "поисковый запрос"
// @Param limit query int false "лимит"
// @Success 200 {object} response.APIResponse
// @Router /media/gif/search [get]
// @Security BearerAuth
func (h *MediaHandler) GIFSearch(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query().Get("q")
	if query == "" {
		query = r.URL.Query().Get("query")
	}
	if query == "" {
		response.WriteError(w, http.StatusBadRequest, "bad_request", "query parameter 'q' is required")
		return
	}
	if h.svc == nil || !h.svc.GIFSearchEnabled() {
		response.WriteError(w, http.StatusServiceUnavailable, "gif_search_unavailable", "GIF search is not configured (TENOR_API_KEY)")
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	results, err := h.svc.SearchGIF(r.Context(), query, limit)
	if err != nil {
		response.WriteError(w, http.StatusBadGateway, "gif_search_failed", err.Error())
		return
	}
	response.WriteOK(w, map[string]interface{}{"results": results})
}

// DeleteMedia удаляет файл и его метаданные (только владелец или админ).
// @Summary Удалить медиафайл
// @Tags media
// @Produce json
// @Security BearerAuth
// @Param id path string true "id медиафайла"
// @Success 200 {object} response.APIResponse
// @Router /media/{id} [delete]
func (h *MediaHandler) DeleteMedia(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	userID := middleware.UserID(r)
	rec, err := h.svc.Get(r.Context(), id)
	if err != nil {
		response.WriteError(w, http.StatusNotFound, "not_found", "media not found")
		return
	}
	if rec.OwnerID != userID {
		response.WriteError(w, http.StatusForbidden, "forbidden", "not owner")
		return
	}
	if err := h.svc.Delete(r.Context(), id); err != nil {
		response.WriteError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	response.WriteOK(w, map[string]string{"status": "deleted"})
}
