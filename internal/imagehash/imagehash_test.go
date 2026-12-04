package imagehash

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"math"
	"testing"
)

// portrait рисует условный «портрет»: фон-градиент и несколько фигур.
func portrait(size int, seed float64) image.Image {
	img := image.NewRGBA(image.Rect(0, 0, size, size))
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			fx, fy := float64(x)/float64(size), float64(y)/float64(size)
			v := 0.5 + 0.5*math.Sin(seed*fx*6+fy*3)
			// «Лицо» — светлый круг, смещение зависит от seed.
			dx, dy := fx-0.5-0.1*math.Sin(seed), fy-0.4
			if dx*dx+dy*dy < 0.04 {
				v = 0.9
			}
			if fy > 0.75 && math.Abs(fx-0.5) < 0.3 { // «плечи»
				v = 0.2 + 0.1*seed/10
			}
			c := uint8(v * 255)
			img.Set(x, y, color.RGBA{c, uint8(float64(c) * 0.8), uint8(255 - c/2), 255})
		}
	}
	return img
}

// recompress имитирует Telegram: JPEG с потерями и другой размер.
func recompress(t *testing.T, img image.Image, size, quality int) image.Image {
	t.Helper()
	src := img.Bounds()
	scaled := image.NewRGBA(image.Rect(0, 0, size, size))
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			scaled.Set(x, y, img.At(src.Min.X+x*src.Dx()/size, src.Min.Y+y*src.Dy()/size))
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, scaled, &jpeg.Options{Quality: quality}); err != nil {
		t.Fatal(err)
	}
	out, err := jpeg.Decode(&buf)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestSamePhotoRecompressed(t *testing.T) {
	orig := portrait(640, 3)
	h1 := DHash(recompress(t, orig, 640, 90))
	h2 := DHash(recompress(t, orig, 160, 40))
	if d := Distance(h1, h2); d > 6 {
		t.Errorf("одно фото после пережатия: расстояние %d, ожидалось ≤ 6", d)
	}
}

func TestDifferentPhotos(t *testing.T) {
	h1 := DHash(recompress(t, portrait(640, 3), 640, 90))
	h2 := DHash(recompress(t, portrait(640, 7), 640, 90))
	if d := Distance(h1, h2); d < 15 {
		t.Errorf("разные фото: расстояние %d, ожидалось ≥ 15", d)
	}
}

func TestDistance(t *testing.T) {
	if Distance(0, 0) != 0 || Distance(0, math.MaxUint64) != 64 || Distance(0b1011, 0b0001) != 2 {
		t.Error("Distance считает неверно")
	}
}
