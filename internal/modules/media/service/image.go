package service

import (
	"bytes"
	"image"
	"image/gif"
	"image/jpeg"
	"image/png"

	"github.com/jeogram/messenger/internal/config"
	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
)

// processedImage описывает результат обработки загруженного изображения.
type processedImage struct {
	Main           []byte
	ContentType    string
	Ext            string
	Width          int
	Height         int
	Thumbnail      []byte
	ThumbnailExt   string
	ThumbContentTy string
}

// processImage декодирует изображение, при необходимости перекодирует основной
// файл (это удаляет EXIF и все прочие метаданные), уменьшает слишком большие
// изображения и строит миниатюру. Для GIF/WebP основной файл не перекодируется,
// чтобы не потерять анимацию; миниатюра всё равно генерируется.
func processImage(data []byte, contentType string, cfg config.MediaConfig) (*processedImage, bool) {
	cfgImg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfgImg.Width <= 0 || cfgImg.Height <= 0 {
		return nil, false
	}
	out := &processedImage{
		Main:        data,
		ContentType: contentType,
		Width:       cfgImg.Width,
		Height:      cfgImg.Height,
	}
	reencode := cfg.StripEXIF && (contentType == "image/jpeg" || contentType == "image/png")
	needDownscale := cfg.ImageMaxDim > 0 && (cfgImg.Width > cfg.ImageMaxDim || cfgImg.Height > cfg.ImageMaxDim)
	if reencode || needDownscale {
		src, _, err := image.Decode(bytes.NewReader(data))
		if err != nil {
			return nil, false
		}
		img := src
		b := src.Bounds()
		w, h := b.Dx(), b.Dy()
		if cfg.ImageMaxDim > 0 && (w > cfg.ImageMaxDim || h > cfg.ImageMaxDim) {
			nw, nh := fitDimensions(w, h, cfg.ImageMaxDim)
			img = resizeImage(src, nw, nh)
			w, h = nw, nh
		}
		out.Width, out.Height = w, h
		encoded, ct, ext, err := encodeImage(img, contentType, cfg.ImageQuality)
		if err == nil {
			out.Main, out.ContentType, out.Ext = encoded, ct, ext
		}
	}

	// Миниатюра: декодируем (для GIF берём первый кадр).
	thumbSrc, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return out, true
	}
	b := thumbSrc.Bounds()
	tw, th := b.Dx(), b.Dy()
	if cfg.ThumbnailMaxDim > 0 && (tw > cfg.ThumbnailMaxDim || th > cfg.ThumbnailMaxDim) {
		tw, th = fitDimensions(tw, th, cfg.ThumbnailMaxDim)
		thumbSrc = resizeImage(thumbSrc, tw, th)
	}
	thumbCT := "image/jpeg"
	thumbExt := ".jpg"
	if contentType == "image/png" {
		thumbCT, thumbExt = "image/png", ".png"
	}
	if encoded, _, _, err := encodeImage(thumbSrc, thumbCT, 80); err == nil {
		out.Thumbnail, out.ThumbContentTy, out.ThumbnailExt = encoded, thumbCT, thumbExt
	}
	return out, true
}

func fitDimensions(w, h, maxDim int) (int, int) {
	if w <= maxDim && h <= maxDim {
		return w, h
	}
	if w >= h {
		nh := int(float64(h) * float64(maxDim) / float64(w))
		if nh < 1 {
			nh = 1
		}
		return maxDim, nh
	}
	nw := int(float64(w) * float64(maxDim) / float64(h))
	if nw < 1 {
		nw = 1
	}
	return nw, maxDim
}

func resizeImage(src image.Image, w, h int) image.Image {
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.CatmullRom.Scale(dst, dst.Bounds(), src, src.Bounds(), draw.Over, nil)
	return dst
}

func encodeImage(img image.Image, contentType string, quality int) ([]byte, string, string, error) {
	if quality <= 0 || quality > 100 {
		quality = 82
	}
	var buf bytes.Buffer
	switch contentType {
	case "image/png":
		if err := png.Encode(&buf, img); err != nil {
			return nil, "", "", err
		}
		return buf.Bytes(), "image/png", ".png", nil
	case "image/gif":
		if err := gif.Encode(&buf, img, nil); err != nil {
			return nil, "", "", err
		}
		return buf.Bytes(), "image/gif", ".gif", nil
	default:
		if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: quality}); err != nil {
			return nil, "", "", err
		}
		return buf.Bytes(), "image/jpeg", ".jpg", nil
	}
}

// imageDimensions возвращает размеры изображения без полного декодирования.
func imageDimensions(data []byte) (int, int) {
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return 0, 0
	}
	return cfg.Width, cfg.Height
}
