// Package imagehash считает перцептивный хэш картинки (dHash): одно и то же
// фото после пережатия, изменения размера или яркости даёт почти тот же
// хэш, а разные фото — сильно отличающиеся.
package imagehash

import (
	"image"
	"math/bits"
)

// DHash — 64-битный разностный хэш. Картинка уменьшается до 9×8 в оттенках
// серого, и каждый бит говорит, темнее ли клетка соседней справа.
func DHash(img image.Image) uint64 {
	const w, h = 9, 8
	var sum [h][w]float64
	var cnt [h][w]int

	b := img.Bounds()
	bw, bh := b.Dx(), b.Dy()
	if bw == 0 || bh == 0 {
		return 0
	}
	ycc, isYCbCr := img.(*image.YCbCr)
	for y := b.Min.Y; y < b.Max.Y; y++ {
		cy := (y - b.Min.Y) * h / bh
		for x := b.Min.X; x < b.Max.X; x++ {
			cx := (x - b.Min.X) * w / bw
			var lum float64
			if isYCbCr {
				lum = float64(ycc.Y[ycc.YOffset(x, y)])
			} else {
				r, g, bl, _ := img.At(x, y).RGBA()
				lum = (0.299*float64(r) + 0.587*float64(g) + 0.114*float64(bl)) / 257
			}
			sum[cy][cx] += lum
			cnt[cy][cx]++
		}
	}

	var hash uint64
	bit := 0
	for y := 0; y < h; y++ {
		for x := 0; x < w-1; x++ {
			left := sum[y][x] / float64(max(cnt[y][x], 1))
			right := sum[y][x+1] / float64(max(cnt[y][x+1], 1))
			if left < right {
				hash |= 1 << bit
			}
			bit++
		}
	}
	return hash
}

// Distance — число различающихся бит (0 — одинаковые, 64 — противоположные).
// У одного фото после пережатия обычно 0–5, у разных фото — около 32.
func Distance(a, b uint64) int {
	return bits.OnesCount64(a ^ b)
}
