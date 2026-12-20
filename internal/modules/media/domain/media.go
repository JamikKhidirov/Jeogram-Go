package domain

// MediaType enumerates supported upload categories.
type MediaType string

const (
	MediaImage    MediaType = "image"
	MediaVoice    MediaType = "voice"
	MediaVideo    MediaType = "video"
	MediaDocument MediaType = "document"
	MediaAvatar   MediaType = "avatar"
	MediaGif      MediaType = "gif"
	MediaSticker  MediaType = "sticker"
)

var imageTypes = []string{"image/jpeg", "image/png", "image/gif", "image/webp"}
var imageExts = []string{".jpg", ".jpeg", ".png", ".gif", ".webp"}

// AllowedContentTypes maps a media type to acceptable MIME types.
var AllowedContentTypes = map[MediaType][]string{
	MediaImage:    imageTypes,
	MediaVoice:    {"audio/mpeg", "audio/wav", "audio/ogg", "audio/webm", "audio/x-m4a"},
	MediaVideo:    {"video/mp4", "video/webm", "video/quicktime", "video/x-matroska"},
	MediaDocument: {"application/pdf", "application/msword", "application/vnd.openxmlformats-officedocument.wordprocessingml.document", "application/vnd.ms-excel", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet", "application/vnd.ms-powerpoint", "application/vnd.openxmlformats-officedocument.presentationml.presentation", "text/plain", "application/zip", "application/octet-stream"},
	MediaAvatar:   imageTypes,
	MediaGif:      {"image/gif", "image/webp"},
	MediaSticker:  {"image/png", "image/webp", "image/gif", "image/jpeg"},
}

// AllowedExtensions maps a media type to acceptable file extensions.
var AllowedExtensions = map[MediaType][]string{
	MediaImage:    imageExts,
	MediaVoice:    {".mp3", ".wav", ".ogg", ".webm", ".m4a"},
	MediaVideo:    {".mp4", ".webm", ".mov", ".mkv"},
	MediaDocument: {".pdf", ".doc", ".docx", ".xls", ".xlsx", ".ppt", ".pptx", ".txt", ".zip"},
	MediaAvatar:   imageExts,
	MediaGif:      {".gif", ".webp"},
	MediaSticker:  {".png", ".webp", ".gif", ".jpg", ".jpeg"},
}

// GIFResult is a single Tenor GIF search result.
type GIFResult struct {
	ID          string `json:"id"`
	Title       string `json:"title"`
	URL         string `json:"url"`
	PreviewURL  string `json:"preview_url,omitempty"`
	Width       int    `json:"width,omitempty"`
	Height      int    `json:"height,omitempty"`
	ContentType string `json:"content_type,omitempty"`
}
