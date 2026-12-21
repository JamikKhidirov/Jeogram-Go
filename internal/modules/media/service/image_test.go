package service

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/jeogram/messenger/internal/config"
)

func makeJPEGWithEXIF(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{R: uint8(x), G: uint8(y), B: 128, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 95}); err != nil {
		t.Fatalf("encode jpeg: %v", err)
	}
	raw := buf.Bytes()
	// Вставляем фиктивный APP1 EXIF-сегмент сразу после SOI (FF D8).
	payload := append([]byte("Exif\x00\x00"), []byte("secret-gps-metadata")...)
	segLen := len(payload) + 2
	app1 := append([]byte{0xFF, 0xE1, byte(segLen >> 8), byte(segLen & 0xFF)}, payload...)
	out := append([]byte{}, raw[:2]...)
	out = append(out, app1...)
	out = append(out, raw[2:]...)
	if !bytes.Contains(out, []byte("secret-gps-metadata")) {
		t.Fatal("test setup: EXIF marker missing")
	}
	return out
}

func TestProcessImageStripsEXIFAndBuildsThumbnail(t *testing.T) {
	data := makeJPEGWithEXIF(t, 120, 80)
	cfg := config.MediaConfig{StripEXIF: true, ImageMaxDim: 64, ThumbnailMaxDim: 32, ImageQuality: 80}
	res, ok := processImage(data, "image/jpeg", cfg)
	if !ok {
		t.Fatal("processImage returned ok=false")
	}
	if bytes.Contains(res.Main, []byte("secret-gps-metadata")) {
		t.Error("EXIF metadata was not stripped from main image")
	}
	if res.Width != 64 || res.Height != 42 {
		t.Errorf("unexpected downscaled dimensions: %dx%d", res.Width, res.Height)
	}
	if len(res.Thumbnail) == 0 {
		t.Fatal("thumbnail was not generated")
	}
	tc, _, err := image.DecodeConfig(bytes.NewReader(res.Thumbnail))
	if err != nil {
		t.Fatalf("decode thumbnail: %v", err)
	}
	if tc.Width != 32 || tc.Height != 21 {
		t.Errorf("unexpected thumbnail dimensions: %dx%d", tc.Width, tc.Height)
	}
}

func TestProcessImagePNGThumbnailKeepsFormat(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 20, 10))
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	res, ok := processImage(buf.Bytes(), "image/png", config.MediaConfig{StripEXIF: true, ThumbnailMaxDim: 10})
	if !ok {
		t.Fatal("processImage failed for png")
	}
	if res.ContentType != "image/png" || res.ThumbContentTy != "image/png" {
		t.Errorf("unexpected content types: %q / %q", res.ContentType, res.ThumbContentTy)
	}
	if res.Width != 20 || res.Height != 10 {
		t.Errorf("unexpected dims: %dx%d", res.Width, res.Height)
	}
}

func TestLocalStorageRejectsTraversal(t *testing.T) {
	dir := t.TempDir()
	ls := &localStorage{dir: dir}
	if err := ls.Put(context.Background(), "../escape.txt", []byte("x"), "text/plain"); err == nil {
		t.Fatal("expected traversal error")
	}
	if err := ls.Put(context.Background(), "image/a.jpg", []byte("data"), "image/jpeg"); err != nil {
		t.Fatalf("Put: %v", err)
	}
	got, err := ls.Get(context.Background(), "image/a.jpg")
	if err != nil || string(got) != "data" {
		t.Fatalf("Get: %q err=%v", got, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "image", "a.jpg")); err != nil {
		t.Fatalf("file not on disk: %v", err)
	}
	if err := ls.Delete(context.Background(), "image/a.jpg"); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if err := ls.Delete(context.Background(), "image/missing.jpg"); err != nil {
		t.Fatalf("Delete missing should be ignored: %v", err)
	}
}
