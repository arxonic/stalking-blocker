// Package bot — работа с Telegram: оценка новых собеседников, блокировка,
// сохранение доказательств и команды в «Избранном».
package bot

import (
	"context"
	"fmt"
	"log/slog"
	"math"
	"strings"

	"github.com/gotd/td/telegram/message"
	"github.com/gotd/td/tg"

	"github.com/arxonic/stalking-blocker/internal/config"
	"github.com/arxonic/stalking-blocker/internal/matcher"
	"github.com/arxonic/stalking-blocker/internal/scoring"
	"github.com/arxonic/stalking-blocker/internal/store"
)

// Служебные аккаунты Telegram (уведомления о входе и т. п.).
const (
	telegramServiceID = 777000
	telegramNotifyID  = 42777
)

// Bot обрабатывает входящие личные сообщения.
type Bot struct {
	api    *tg.Client
	sender *message.Sender
	store  *store.Store
	names  *matcher.Matcher
	scorer *scoring.Scorer
	cfg    *config.Config
	log    *slog.Logger
	selfID int64

	// jobs — очередь задач для единственного воркера (Work). Вся работа
	// идёт последовательно и вне цикла обновлений gotd: ответы на наши же
	// запросы возвращаются через этот цикл, и если бы он ждал нас,
	// а мы — его, программа бы зависла.
	jobs chan func(context.Context)

	// avatarCache — фото, уже скачанные для оценки, по ID аккаунта.
	// Используется только из воркера, поэтому без блокировок.
	avatarCache map[int64]cachedAvatars
}

// New создаёт бота для аккаунта selfID.
func New(api *tg.Client, st *store.Store, cfg *config.Config, log *slog.Logger, selfID int64) (*Bot, error) {
	names, err := cfg.Matcher()
	if err != nil {
		return nil, err
	}
	scorer, err := cfg.Scorer()
	if err != nil {
		return nil, err
	}
	return &Bot{
		api:    api,
		sender: message.NewSender(api),
		store:  st,
		names:  names,
		scorer: scorer,
		cfg:    cfg,
		log:    log,
		selfID: selfID,
		jobs:   make(chan func(context.Context), 1024),

		avatarCache: make(map[int64]cachedAvatars),
	}, nil
}

// Work выполняет задачи из очереди, пока не отменён ctx.
func (b *Bot) Work(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case job := <-b.jobs:
			job(ctx)
		}
	}
}

// Enqueue ставит задачу в очередь, не блокируя вызывающего.
func (b *Bot) Enqueue(job func(context.Context)) {
	select {
	case b.jobs <- job:
	default:
		b.log.Error("очередь переполнена, задача пропущена; чат будет проверен при следующем запуске")
	}
}

// OnNewMessage — обработчик новых сообщений в личке и в «Избранном».
// Только разбирает обновление и ставит работу в очередь.
func (b *Bot) OnNewMessage(_ context.Context, e tg.Entities, u *tg.UpdateNewMessage) error {
	msg, ok := u.Message.(*tg.Message)
	if !ok {
		return nil
	}
	peer, ok := msg.PeerID.(*tg.PeerUser)
	if !ok {
		return nil // группы и каналы пока не обрабатываем
	}
	b.log.Debug("новое сообщение в личке", "peer_id", peer.UserID, "out", msg.Out, "msg_id", msg.ID)

	if peer.UserID == b.selfID {
		// «Избранное». Флаг out здесь не проверяем: все сообщения в нём
		// ваши. Пересланное сюда командой не считается.
		text := strings.TrimSpace(msg.Message)
		if _, fwd := msg.GetFwdFrom(); !fwd && strings.HasPrefix(text, "/") {
			cmd, _, _ := strings.Cut(text, " ")
			b.log.Info("получена команда", "command", cmd)
			b.Enqueue(func(ctx context.Context) { b.handleCommand(ctx, text) })
		}
		return nil
	}
	if msg.Out {
		return nil
	}

	user := e.Users[peer.UserID]
	b.Enqueue(func(ctx context.Context) {
		if user == nil || user.Min {
			// Короткие обновления приходят без данных об отправителе.
			var err error
			if user, err = b.fetchSender(ctx, msg.ID, peer.UserID); err != nil {
				b.log.Error("не удалось получить отправителя", "user_id", peer.UserID, "err", err)
				return
			}
		}
		if err := b.handleIncoming(ctx, user, msg); err != nil {
			b.log.Error("ошибка обработки сообщения", "user_id", user.ID, "err", err)
		}
	})
	return nil
}

// trusted возвращает причину, по которой аккаунт не проверяется, или "".
func (b *Bot) trusted(u *tg.User) string {
	switch {
	case u.Self || u.ID == b.selfID:
		return "это вы"
	case u.Contact || u.MutualContact:
		return "в контактах"
	case u.Bot:
		return "бот"
	case u.Support || u.Verified || u.ID == telegramServiceID || u.ID == telegramNotifyID:
		return "служебный"
	case u.Deleted:
		return "удалён"
	}
	return ""
}

// handleIncoming принимает решение по входящему сообщению.
func (b *Bot) handleIncoming(ctx context.Context, u *tg.User, msg *tg.Message) error {
	if why := b.trusted(u); why != "" {
		b.log.Info("сообщение не проверяется", "user_id", u.ID, "reason", why)
		return nil
	}
	t := targetFromUser(u)
	acc, err := b.store.GetAccount(ctx, t.ID)
	if err != nil {
		return err
	}
	if acc != nil {
		switch acc.Status {
		case store.StatusAllowed:
			b.log.Info("сообщение не проверяется", "user_id", t.ID, "reason", "доверенный: "+acc.Reasons)
			return nil
		case store.StatusBlocked:
			// Сообщение успело прийти до блокировки — сохраняем.
			b.log.Info("сообщение от заблокированного сохранено", "user_id", t.ID)
			_, err := b.saveMessage(ctx, t.ID, msg)
			return err
		case store.StatusQuarantine:
			b.log.Info("сообщение от аккаунта в карантине, повторная оценка", "user_id", t.ID)
			if _, err := b.saveMessage(ctx, t.ID, msg); err != nil {
				b.log.Error("не удалось сохранить сообщение", "user_id", t.ID, "err", err)
			}
			if b.cfg.DryRun {
				return nil
			}
			// Могли смениться имя или фото, а заблокированных — прибавиться.
			hashes, err := b.photoHashes(ctx, t)
			if err != nil {
				return err
			}
			res, err := b.evaluate(ctx, t, hashes)
			if err != nil {
				return err
			}
			if res.Verdict == scoring.Block {
				return b.block(ctx, t, res, nil)
			}
			return nil
		}
	}

	// Если вы уже переписывались, это не новый аккаунт преследователя.
	out, err := b.hasOutgoing(ctx, t.peer())
	if err != nil {
		return fmt.Errorf("проверка истории: %w", err)
	}
	if out {
		b.log.Info("сообщение не проверяется", "user_id", t.ID,
			"reason", "в чате есть ваши сообщения; аккаунт запомнен как доверенный (сбросить: /forget id)")
		return b.store.SaveAccount(ctx, store.Account{
			UserID: t.ID, AccessHash: t.AccessHash, Status: store.StatusAllowed, Reasons: "есть ваши сообщения в чате",
		})
	}

	avatars, err := b.fetchAvatars(ctx, t)
	if err != nil {
		b.log.Warn("фото профиля не проверены", "user_id", t.ID, "err", err)
	}
	res, err := b.evaluate(ctx, t, hashesOf(avatars))
	if err != nil {
		return err
	}
	b.log.Info("оценка", "user_id", t.ID, "name", t.name(), "score", res.Score, "verdict", res.Verdict.String(), "reasons", res.Summary())

	switch res.Verdict {
	case scoring.Block:
		if b.cfg.DryRun {
			return b.quarantine(ctx, t, res, avatars, true)
		}
		return b.block(ctx, t, res, avatars)
	case scoring.Quarantine:
		return b.quarantine(ctx, t, res, avatars, false)
	}
	return nil // фото обычных людей не сохраняются
}

// evaluate считает баллы с учётом того, что уже есть в базе.
func (b *Bot) evaluate(ctx context.Context, t target, photoHashes []uint64) (scoring.Result, error) {
	minID, err := b.store.MinBlockedID(ctx)
	if err != nil {
		return scoring.Result{}, err
	}
	avatars, err := b.store.BlockedAvatars(ctx)
	if err != nil {
		return scoring.Result{}, err
	}
	known := make([]scoring.KnownPhoto, len(avatars))
	for i, a := range avatars {
		known[i] = scoring.KnownPhoto{UserID: a.UserID, Hash: a.Hash}
	}
	return b.scorer.Evaluate(scoring.Candidate{
		UserID:    t.ID,
		FirstName: t.FirstName,
		LastName:  t.LastName,
		Usernames: t.Usernames,
		HasPhoto:  t.HasPhoto,
		Photos:    photoHashes,
	}, scoring.Knowledge{MinBlockedID: minID, BlockedPhotos: known}), nil
}

// block блокирует аккаунт, сохраняет переписку и фото и присылает отчёт.
// avatars — фото, скачанные при оценке (nil, если уже сохранены).
func (b *Bot) block(ctx context.Context, t target, res scoring.Result, avatars []avatar) error {
	peer := t.peer()
	if _, err := b.api.ContactsBlock(ctx, &tg.ContactsBlockRequest{ID: peer}); err != nil {
		return fmt.Errorf("блокировка %d: %w", t.ID, err)
	}
	b.log.Info("заблокирован", "user_id", t.ID, "name", t.name(), "score", res.Score)

	var notes []string
	if b.cfg.Actions.ReportSpam {
		if _, err := b.api.MessagesReportSpam(ctx, peer); err != nil {
			b.log.Warn("жалоба не отправлена", "user_id", t.ID, "err", err)
			notes = append(notes, "жалобу отправить не удалось")
		} else {
			notes = append(notes, "отправлена жалоба на спам")
		}
	}
	if b.cfg.Actions.Archive {
		if _, err := b.api.FoldersEditPeerFolders(ctx, []tg.InputFolderPeer{{Peer: peer, FolderID: 1}}); err != nil {
			b.log.Warn("не удалось архивировать чат", "user_id", t.ID, "err", err)
		} else {
			notes = append(notes, "чат перенесён в архив")
		}
	}

	if err := b.store.SaveAccount(ctx, t.account(store.StatusBlocked, res.Score, res.Summary())); err != nil {
		b.log.Error("не удалось записать аккаунт в базу", "user_id", t.ID, "err", err)
	}
	b.event(ctx, t.ID, "blocked", res.Summary())
	photos := b.persistAvatars(ctx, t.ID, avatars)

	saved, err := b.saveHistory(ctx, t)
	if err != nil {
		b.log.Error("не удалось сохранить переписку", "user_id", t.ID, "err", err)
		notes = append(notes, "переписку сохранить не удалось: "+err.Error())
	}
	b.notify(ctx, formatBlocked(t, res, saved, photos, notes))
	return nil
}

// quarantine сохраняет аккаунт и переписку, выключает уведомления из чата
// и спрашивает вас, что делать.
func (b *Bot) quarantine(ctx context.Context, t target, res scoring.Result, avatars []avatar, dryRun bool) error {
	var notes []string
	// В режиме dry_run программа ничего не меняет в аккаунте.
	if b.cfg.Actions.MuteQuarantine && !b.cfg.DryRun {
		if err := b.setMuted(ctx, t.peer(), true); err != nil {
			b.log.Warn("не удалось выключить уведомления", "user_id", t.ID, "err", err)
			notes = append(notes, "выключить уведомления не удалось")
		} else {
			b.log.Info("уведомления выключены", "user_id", t.ID)
			notes = append(notes, "уведомления из чата выключены")
		}
	}

	reasons := res.Summary()
	if dryRun {
		reasons = "dry-run, был бы заблокирован: " + reasons
	}
	if err := b.store.SaveAccount(ctx, t.account(store.StatusQuarantine, res.Score, reasons)); err != nil {
		return err
	}
	b.event(ctx, t.ID, "quarantine", reasons)
	photos := b.persistAvatars(ctx, t.ID, avatars)

	saved, err := b.saveHistory(ctx, t)
	if err != nil {
		b.log.Error("не удалось сохранить переписку", "user_id", t.ID, "err", err)
	}
	b.notify(ctx, formatQuarantine(t, res, saved, photos, dryRun, notes))
	return nil
}

// setMuted выключает уведомления из чата навсегда или включает обратно.
func (b *Bot) setMuted(ctx context.Context, peer tg.InputPeerClass, muted bool) error {
	_, err := b.api.AccountUpdateNotifySettings(ctx, &tg.AccountUpdateNotifySettingsRequest{
		Peer:     &tg.InputNotifyPeer{Peer: peer},
		Settings: muteSettings(muted),
	})
	return err
}

func muteSettings(muted bool) tg.InputPeerNotifySettings {
	var s tg.InputPeerNotifySettings
	if muted {
		s.SetMuteUntil(math.MaxInt32) // так клиенты Telegram выключают звук «навсегда»
	} else {
		// SetMuteUntil выставляет флаг поля и для нуля; без флага Telegram
		// не поменял бы настройку, а 0 означает «звук включён».
		s.SetMuteUntil(0)
	}
	return s
}

func (b *Bot) event(ctx context.Context, userID int64, kind, details string) {
	if err := b.store.AddEvent(ctx, userID, kind, details); err != nil {
		b.log.Error("не удалось записать событие", "user_id", userID, "kind", kind, "err", err)
	}
}

// notify пишет в «Избранное».
func (b *Bot) notify(ctx context.Context, text string) {
	// Ответ не должен выглядеть как команда, иначе бот ответит сам себе.
	if strings.HasPrefix(text, "/") {
		text = "› " + text
	}
	const limit = 4000 // у Telegram лимит 4096 символов
	if r := []rune(text); len(r) > limit {
		text = string(r[:limit]) + "…"
	}
	if _, err := b.sender.Self().Text(ctx, text); err != nil {
		b.log.Error("не удалось отправить сообщение в «Избранное»", "err", err)
	}
}

// hasOutgoing проверяет, есть ли в последних 100 сообщениях чата ваши.
func (b *Bot) hasOutgoing(ctx context.Context, peer tg.InputPeerClass) (bool, error) {
	res, err := b.api.MessagesGetHistory(ctx, &tg.MessagesGetHistoryRequest{Peer: peer, Limit: 100})
	if err != nil {
		return false, err
	}
	msgs, _ := unpackMessages(res)
	for _, m := range msgs {
		if o, ok := m.(interface{ GetOut() bool }); ok && o.GetOut() {
			return true, nil
		}
	}
	return false, nil
}

// fetchSender получает полные данные отправителя через само сообщение.
func (b *Bot) fetchSender(ctx context.Context, msgID int, userID int64) (*tg.User, error) {
	res, err := b.api.MessagesGetMessages(ctx, []tg.InputMessageClass{&tg.InputMessageID{ID: msgID}})
	if err != nil {
		return nil, err
	}
	_, users := unpackMessages(res)
	for _, uc := range users {
		if u, ok := uc.(*tg.User); ok && u.ID == userID {
			return u, nil
		}
	}
	return nil, fmt.Errorf("пользователь %d не найден в ответе", userID)
}

func unpackMessages(res tg.MessagesMessagesClass) ([]tg.MessageClass, []tg.UserClass) {
	switch r := res.(type) {
	case *tg.MessagesMessages:
		return r.Messages, r.Users
	case *tg.MessagesMessagesSlice:
		return r.Messages, r.Users
	case *tg.MessagesChannelMessages:
		return r.Messages, r.Users
	}
	return nil, nil
}
