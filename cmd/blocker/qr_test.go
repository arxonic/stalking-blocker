package main

import (
	"strings"
	"testing"

	"rsc.io/qr"
)

// Разбираем отрисованный QR обратно в матрицу и сверяем с исходной.
func TestRenderQR(t *testing.T) {
	code, err := qr.Encode("tg://login?token=AQIDBAUGBwgJCgsMDQ4PEBESExQVFhcYGRobHB0eHw==", qr.L)
	if err != nil {
		t.Fatal(err)
	}
	const quiet = 2
	out := renderQR(code)
	lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
	size := code.Size + 2*quiet
	if want := (size + 1) / 2; len(lines) != want {
		t.Fatalf("строк %d, ожидалось %d", len(lines), want)
	}
	for row, line := range lines {
		line = strings.TrimSuffix(strings.TrimPrefix(line, "\x1b[30;107m"), "\x1b[0m")
		cells := []rune(line)
		if len(cells) != size {
			t.Fatalf("строка %d: ширина %d, ожидалось %d", row, len(cells), size)
		}
		for x, c := range cells {
			top := c == '█' || c == '▀'
			bottom := c == '█' || c == '▄'
			y := row * 2
			if top != code.Black(x-quiet, y-quiet) || bottom != code.Black(x-quiet, y+1-quiet) {
				t.Fatalf("модуль (%d, %d) отрисован неверно: %q", x, y, c)
			}
		}
	}
}
