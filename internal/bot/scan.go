package bot

import (
	"context"
	"fmt"
	"time"

	"github.com/gotd/td/tg"
)

// Startup проверяет пропущенные чаты и сообщает в «Избранное», что
// программа запущена: заодно это проверка, что отправка работает.
func (b *Bot) Startup(ctx context.Context) {
	checked := b.scanDialogs(ctx)
	text := fmt.Sprintf("✅ Блокировщик запущен.\nПроверено чатов с новыми сообщениями за %d дн.: %d.\nКоманды: /help",
		b.cfg.StartupScanDays, checked)
	if b.cfg.DryRun {
		text += "\n\nРежим dry_run: никого не блокирую, только сообщаю."
	}
	b.notify(ctx, text)
}

// scanDialogs проверяет чаты, куда писали, пока программа не работала:
// основной список и архив (туда попадают новые чаты от незнакомцев, если
// включена соответствующая настройка приватности). Возвращает число
// проверенных чатов.
func (b *Bot) scanDialogs(ctx context.Context) int {
	if b.cfg.StartupScanDays == 0 {
		return 0
	}
	since := time.Now().AddDate(0, 0, -b.cfg.StartupScanDays)
	checked := 0
	for _, folder := range []int{0, 1} {
		res, err := b.api.MessagesGetDialogs(ctx, &tg.MessagesGetDialogsRequest{
			OffsetPeer: &tg.InputPeerEmpty{},
			Limit:      100,
			FolderID:   folder,
		})
		if err != nil {
			b.log.Error("не удалось получить список чатов", "folder", folder, "err", err)
			continue
		}
		dialogs, messages, users := unpackDialogs(res)

		type key struct {
			userID int64
			msgID  int
		}
		top := make(map[key]*tg.Message)
		for _, mc := range messages {
			if m, ok := mc.(*tg.Message); ok {
				if p, ok := m.PeerID.(*tg.PeerUser); ok {
					top[key{p.UserID, m.ID}] = m
				}
			}
		}
		byID := make(map[int64]*tg.User)
		for _, uc := range users {
			if u, ok := uc.(*tg.User); ok {
				byID[u.ID] = u
			}
		}

		for _, dc := range dialogs {
			d, ok := dc.(*tg.Dialog)
			if !ok {
				continue
			}
			p, ok := d.Peer.(*tg.PeerUser)
			if !ok {
				continue
			}
			m, u := top[key{p.UserID, d.TopMessage}], byID[p.UserID]
			if m == nil || u == nil || m.Out || time.Unix(int64(m.Date), 0).Before(since) {
				continue
			}
			checked++
			if err := b.handleIncoming(ctx, u, m); err != nil {
				b.log.Error("ошибка проверки чата", "user_id", u.ID, "err", err)
			}
		}
	}
	b.log.Info("проверка чатов при запуске завершена", "checked", checked, "days", b.cfg.StartupScanDays)
	return checked
}

func unpackDialogs(res tg.MessagesDialogsClass) ([]tg.DialogClass, []tg.MessageClass, []tg.UserClass) {
	switch r := res.(type) {
	case *tg.MessagesDialogs:
		return r.Dialogs, r.Messages, r.Users
	case *tg.MessagesDialogsSlice:
		return r.Dialogs, r.Messages, r.Users
	}
	return nil, nil, nil
}
