package domain

import "time"

// LinkPreview — кэшированное OpenGraph-превью ссылки.
type LinkPreview struct {
	URLHash     string     `gorm:"column:url_hash;size:64;primaryKey" json:"-"`
	URL         string     `gorm:"type:text;not null" json:"url"`
	Title       string     `gorm:"type:text" json:"title,omitempty"`
	Description string     `gorm:"type:text" json:"description,omitempty"`
	ImageURL    string     `gorm:"column:image_url;type:text" json:"image_url,omitempty"`
	SiteName    string     `gorm:"column:site_name;type:text" json:"site_name,omitempty"`
	Type        string     `gorm:"size:32" json:"type,omitempty"`
	FetchedAt   time.Time  `json:"fetched_at"`
	ExpiresAt   *time.Time `json:"expires_at,omitempty"`
}

func (LinkPreview) TableName() string { return "link_previews" }
