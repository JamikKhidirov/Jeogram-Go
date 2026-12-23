package service

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"testing"

	"github.com/jeogram/messenger/internal/config"
	"github.com/jeogram/messenger/internal/modules/media/domain"
	"github.com/jeogram/messenger/internal/testutil"
)

func tinyPNGBytes(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 4, 4))
	for y := 0; y < 4; y++ {
		for x := 0; x < 4; x++ {
			img.Set(x, y, color.RGBA{R: 255, G: 0, B: 0, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	return buf.Bytes()
}

func TestMediaServiceSaveSniffsOctetStreamImage(t *testing.T) {
	db := testutil.NewTestDB(t)
	if err := db.AutoMigrate(&domain.MediaRecord{}); err != nil {
		t.Fatalf("migrate media: %v", err)
	}
	cfg := config.MediaConfig{
		UploadDir:       t.TempDir(),
		MaxFileSize:     1 << 20,
		BaseURL:         "http://localhost:8080/media",
		StripEXIF:       true,
		ImageMaxDim:     256,
		ThumbnailMaxDim: 128,
		ImageQuality:    80,
	}
	svc, err := NewMediaService(cfg, db)
	if err != nil {
		t.Fatalf("NewMediaService: %v", err)
	}
	rec, err := svc.Save(context.Background(), "00000000-0000-0000-0000-000000000001", domain.MediaImage, "application/octet-stream", "photo.png", tinyPNGBytes(t))
	if err != nil {
		t.Fatalf("Save with generic content type: %v", err)
	}
	if rec.ContentType != "image/png" {
		t.Fatalf("ContentType = %q, want image/png", rec.ContentType)
	}
	if rec.ID == "" || rec.URL == "" || rec.Size == 0 {
		t.Fatalf("unexpected media record: %+v", rec)
	}
}
