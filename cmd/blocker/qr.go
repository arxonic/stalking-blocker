package main

import (
	"context"
	"fmt"
	"strings"

	"github.com/gotd/td/telegram/auth/qrlogin"
	"rsc.io/qr"
)

// showQR печатает QR-код для входа. Telegram обновляет токен примерно
// раз в 30 секунд, и тогда функция вызывается снова.
func showQR(_ context.Context, token qrlogin.Token) error {
	code, err := qr.Encode(token.URL(), qr.L)
	if err != nil {
		return err
	}
	fmt.Printf("\nОтсканируйте телефоном: Telegram → Настройки → Устройства → Подключить устройство.\n"+
		"Код действует до %s, потом появится новый — сканируйте последний.\n\n",
		token.Expires().Local().Format("15:04:05"))
	fmt.Print(renderQR(code))
	return nil
}

// renderQR рисует код полублоками (одна строка терминала — два ряда
// модулей) и явно задаёт цвета: чёрное на белом, чтобы код читался
// и в тёмной, и в светлой теме терминала.
func renderQR(code *qr.Code) string {
	const (
		quiet = 2 // белая рамка вокруг кода, в модулях
		start = "\x1b[30;107m"
		reset = "\x1b[0m"
	)
	black := func(x, y int) bool { return code.Black(x-quiet, y-quiet) }
	size := code.Size + 2*quiet

	var sb strings.Builder
	for y := 0; y < size; y += 2 {
		sb.WriteString(start)
		for x := 0; x < size; x++ {
			top, bottom := black(x, y), black(x, y+1)
			switch {
			case top && bottom:
				sb.WriteRune('█')
			case top:
				sb.WriteRune('▀')
			case bottom:
				sb.WriteRune('▄')
			default:
				sb.WriteRune(' ')
			}
		}
		sb.WriteString(reset + "\n")
	}
	return sb.String()
}
