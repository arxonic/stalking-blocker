package bot

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/gotd/td/tg"

	"github.com/arxonic/stalking-blocker/internal/scoring"
	"github.com/arxonic/stalking-blocker/internal/store"
)

const helpText = `Команды (пишите их в «Избранное»):
/stats — сводка и последние заблокированные
/test <имя> — проверить, сработают ли правила на имя
/block <id> — заблокировать аккаунт из карантина
/allow <id> — доверять аккаунту: разблокировать, если заблокирован, и включить уведомления из чата
/forget <id> — забыть решение по аккаунту: следующее сообщение от него будет проверено заново
/import — взять из чёрного списка Telegram аккаунты, которые вы блокировали раньше, если имя подходит под правила: их фото начнут узнаваться
/import <id> — взять из чёрного списка конкретный аккаунт, даже если имя не подходит
/help — эта справка`

// handleCommand выполняет команду из «Избранного». Неизвестные команды
// молча игнорируются: «/» в «Избранном» может быть и вашей заметкой.
func (b *Bot) handleCommand(ctx context.Context, text string) {
	cmd, args, _ := strings.Cut(strings.TrimSpace(text), " ")
	args = strings.TrimSpace(args)

	var reply string
	var err error
	switch strings.ToLower(cmd) {
	case "/help", "/start":
		reply = helpText
	case "/stats":
		reply, err = b.cmdStats(ctx)
	case "/test":
		reply = b.cmdTest(args)
	case "/block":
		reply, err = b.cmdBlock(ctx, args)
	case "/allow", "/unblock":
		reply, err = b.cmdAllow(ctx, args)
	case "/import":
		reply, err = b.cmdImport(ctx, args)
	case "/forget":
		reply, err = b.cmdForget(ctx, args)
	default:
		return
	}
	if err != nil {
		reply = "Ошибка: " + err.Error()
	}
	if reply != "" {
		b.notify(ctx, reply)
	}
}

func (b *Bot) cmdStats(ctx context.Context) (string, error) {
	st, err := b.store.Stats(ctx)
	if err != nil {
		return "", err
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, "Заблокировано: %d\nНа проверке: %d\nДоверенных: %d\nСохранено сообщений: %d\nИзвестных его фото: %d\n",
		st.Blocked, st.Quarantine, st.Allowed, st.Messages, st.BlockedAvatars)
	if b.cfg.DryRun {
		sb.WriteString("Режим dry_run: блокировки отключены\n")
	}

	for _, sec := range []struct {
		title  string
		status store.Status
	}{
		{"Ждут решения", store.StatusQuarantine},
		{"Последние заблокированные", store.StatusBlocked},
	} {
		accs, err := b.store.Recent(ctx, sec.status, 10)
		if err != nil {
			return "", err
		}
		if len(accs) == 0 {
			continue
		}
		fmt.Fprintf(&sb, "\n%s:\n", sec.title)
		for _, a := range accs {
			t := targetFromAccount(&a)
			fmt.Fprintf(&sb, "• %s%s — id %d — %d баллов — %s\n",
				t.name(), usernamesSuffix(t), t.ID, a.Score, a.UpdatedAt.Local().Format("02.01 15:04"))
		}
	}
	return sb.String(), nil
}

func (b *Bot) cmdTest(name string) string {
	if name == "" {
		return "Использование: /test <имя>"
	}
	return ExplainName(b.names.Match(name), name, b.cfg.Scoring.BlockThreshold, b.cfg.Scoring.QuarantineThreshold)
}

func (b *Bot) cmdBlock(ctx context.Context, args string) (string, error) {
	acc, err := b.accountArg(ctx, args, "/block")
	if err != nil {
		return "", err
	}
	if acc.Status == store.StatusBlocked {
		return fmt.Sprintf("%d уже заблокирован.", acc.UserID), nil
	}
	if acc.AccessHash == 0 {
		return "", fmt.Errorf("для %d нет данных для блокировки: заблокируйте его вручную в Telegram", acc.UserID)
	}
	res := scoring.Result{
		Score:   acc.Score,
		Reasons: []scoring.Reason{{Text: "вручную (/block); ранее: " + acc.Reasons}},
	}
	t := targetFromAccount(acc)
	// Фото из карантина уже в базе, но у аккаунта, которому раньше
	// доверяли, их нет: пробуем скачать в любом случае.
	probe := t
	probe.HasPhoto = true
	avatars, err := b.fetchAvatars(ctx, probe)
	if err != nil {
		b.log.Warn("фото профиля не скачаны", "user_id", t.ID, "err", err)
	}
	// Ответ придёт отдельным отчётом из block.
	return "", b.block(ctx, t, res, avatars)
}

func (b *Bot) cmdAllow(ctx context.Context, args string) (string, error) {
	id, err := parseID(args, "/allow")
	if err != nil {
		return "", err
	}
	acc, err := b.store.GetAccount(ctx, id)
	if err != nil {
		return "", err
	}
	if acc == nil {
		// Аккаунт ещё не писал: просто запоминаем, что ему можно.
		err := b.store.SaveAccount(ctx, store.Account{UserID: id, Status: store.StatusAllowed, Reasons: "вручную (/allow)"})
		if err != nil {
			return "", err
		}
		b.event(ctx, id, "allowed", "вручную, до первого сообщения")
		return fmt.Sprintf("Готово: сообщения от %d не будут проверяться.", id), nil
	}

	reply := fmt.Sprintf("Готово: %s (id %d) больше не проверяется.", targetFromAccount(acc).name(), id)
	if acc.Status == store.StatusBlocked {
		if acc.AccessHash == 0 {
			return "", fmt.Errorf("для %d нет данных для разблокировки: разблокируйте вручную в Telegram", id)
		}
		peer := &tg.InputPeerUser{UserID: acc.UserID, AccessHash: acc.AccessHash}
		if _, err := b.api.ContactsUnblock(ctx, &tg.ContactsUnblockRequest{ID: peer}); err != nil {
			return "", fmt.Errorf("разблокировка: %w", err)
		}
		reply = fmt.Sprintf("Готово: %s (id %d) разблокирован и больше не проверяется. Сохранённая переписка осталась в базе.",
			targetFromAccount(acc).name(), id)
	}
	if err := b.store.SetStatus(ctx, id, store.StatusAllowed); err != nil {
		return "", err
	}
	b.event(ctx, id, "allowed", "вручную (/allow), было: "+string(acc.Status))
	return reply + b.unmute(ctx, acc), nil
}

// unmute включает уведомления из чата, который программа могла заглушить
// (аккаунт был в карантине), и возвращает приписку к ответу на команду.
func (b *Bot) unmute(ctx context.Context, acc *store.Account) string {
	if acc.Status != store.StatusQuarantine && acc.Status != store.StatusBlocked {
		return ""
	}
	const manual = "\nВключить уведомления из чата не удалось: включите их вручную."
	if acc.AccessHash == 0 {
		return manual
	}
	peer := &tg.InputPeerUser{UserID: acc.UserID, AccessHash: acc.AccessHash}
	if err := b.setMuted(ctx, peer, false); err != nil {
		b.log.Warn("не удалось включить уведомления", "user_id", acc.UserID, "err", err)
		return manual
	}
	return "\nУведомления из чата включены."
}

func (b *Bot) cmdForget(ctx context.Context, args string) (string, error) {
	acc, err := b.accountArg(ctx, args, "/forget")
	if err != nil {
		return "", err
	}
	if acc.Status == store.StatusBlocked {
		return "", fmt.Errorf("%d заблокирован: чтобы разблокировать, используйте /allow %d", acc.UserID, acc.UserID)
	}
	if err := b.store.DeleteAccount(ctx, acc.UserID); err != nil {
		return "", err
	}
	b.event(ctx, acc.UserID, "forgotten", "вручную (/forget), было: "+string(acc.Status))
	return fmt.Sprintf("Решение по %d (%s) забыто: следующее сообщение от него будет проверено заново.\n"+
		"Если вы ему когда-то писали, он снова попадёт в доверенные — сначала удалите чат с ним у себя.",
		acc.UserID, acc.Status) + b.unmute(ctx, acc), nil
}

func (b *Bot) accountArg(ctx context.Context, args, cmd string) (*store.Account, error) {
	id, err := parseID(args, cmd)
	if err != nil {
		return nil, err
	}
	acc, err := b.store.GetAccount(ctx, id)
	if err != nil {
		return nil, err
	}
	if acc == nil {
		return nil, fmt.Errorf("аккаунта %d нет в базе: команда работает для тех, кто уже писал", id)
	}
	return acc, nil
}

func parseID(args, cmd string) (int64, error) {
	id, err := strconv.ParseInt(strings.TrimSpace(args), 10, 64)
	if err != nil || id <= 0 {
		return 0, fmt.Errorf("использование: %s <id>", cmd)
	}
	return id, nil
}

// cmdImport переносит в базу аккаунты, которые вы заблокировали вручную до
// появления программы: сохраняет их фото (чтобы узнавать их у новых
// аккаунтов) и оставшуюся переписку.
func (b *Bot) cmdImport(ctx context.Context, args string) (string, error) {
	var onlyID int64
	if args != "" {
		id, err := parseID(args, "/import")
		if err != nil {
			return "", err
		}
		onlyID = id
	}
	users, err := b.blockedUsers(ctx)
	if err != nil {
		return "", fmt.Errorf("чёрный список: %w", err)
	}
	b.notify(ctx, fmt.Sprintf("В чёрном списке Telegram %d аккаунтов. Импортирую, это может занять несколько минут…", len(users)))

	var imported, photos, messages int
	var skipped []target
	for _, u := range users {
		if u.Deleted || (onlyID != 0 && u.ID != onlyID) {
			continue
		}
		t := targetFromUser(u)
		acc, err := b.store.GetAccount(ctx, t.ID)
		if err != nil {
			return "", err
		}
		if acc != nil && acc.Status == store.StatusBlocked {
			continue
		}

		hits := b.names.Match(t.nameFields()...)
		score, reasons := 0, []string{"импорт из чёрного списка Telegram"}
		for _, h := range hits {
			score += h.Score
			reasons = append(reasons, fmt.Sprintf("%s («%s») +%d", h.Rule, h.Value, h.Score))
		}
		if onlyID == 0 && score < b.cfg.Scoring.BlockThreshold {
			skipped = append(skipped, t)
			continue
		}

		summary := strings.Join(reasons, "; ")
		if err := b.store.SaveAccount(ctx, t.account(store.StatusBlocked, score, summary)); err != nil {
			return "", err
		}
		b.event(ctx, t.ID, "imported", summary)
		avatars, err := b.fetchAvatars(ctx, t)
		if err != nil {
			b.log.Warn("фото профиля не скачаны", "user_id", t.ID, "err", err)
		}
		photos += b.persistAvatars(ctx, t.ID, avatars)
		n, err := b.saveHistory(ctx, t)
		if err != nil {
			b.log.Warn("переписка не сохранена", "user_id", t.ID, "err", err)
		}
		messages += n
		imported++
	}

	if onlyID != 0 && imported == 0 {
		return "", fmt.Errorf("аккаунта %d нет в чёрном списке Telegram (или он уже в базе)", onlyID)
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, "Импорт завершён.\nАккаунтов: %d\nФото профиля: %d — теперь они узнаются у новых аккаунтов\nСообщений сохранено: %d\n",
		imported, photos, messages)
	if len(skipped) > 0 {
		fmt.Fprintf(&sb, "\nЕщё %d аккаунтов в чёрном списке не подошли по имени. Если среди них есть его, добавьте по id:\n", len(skipped))
		const limit = 40
		for i, t := range skipped {
			if i == limit {
				fmt.Fprintf(&sb, "…и ещё %d\n", len(skipped)-limit)
				break
			}
			fmt.Fprintf(&sb, "• %s%s — /import %d\n", t.name(), usernamesSuffix(t), t.ID)
		}
	}
	return sb.String(), nil
}

// blockedUsers — все пользователи из чёрного списка Telegram.
func (b *Bot) blockedUsers(ctx context.Context) ([]*tg.User, error) {
	const page = 100
	var out []*tg.User
	for offset := 0; ; offset += page {
		res, err := b.api.ContactsGetBlocked(ctx, &tg.ContactsGetBlockedRequest{Offset: offset, Limit: page})
		if err != nil {
			return nil, err
		}
		var blocked []tg.PeerBlocked
		var users []tg.UserClass
		switch r := res.(type) {
		case *tg.ContactsBlocked:
			blocked, users = r.Blocked, r.Users
		case *tg.ContactsBlockedSlice:
			blocked, users = r.Blocked, r.Users
		}
		byID := make(map[int64]*tg.User, len(users))
		for _, uc := range users {
			if u, ok := uc.(*tg.User); ok {
				byID[u.ID] = u
			}
		}
		for _, pb := range blocked {
			if p, ok := pb.PeerID.(*tg.PeerUser); ok && byID[p.UserID] != nil {
				out = append(out, byID[p.UserID])
			}
		}
		if len(blocked) < page {
			return out, nil
		}
	}
}
