// Команда blocker автоматически блокирует в Telegram новые аккаунты
// преследователя и сохраняет переписку как доказательство.
//
//	blocker login        — войти в аккаунт по QR-коду (один раз)
//	blocker login code   — войти по коду из Telegram или SMS
//	blocker run          — работать постоянно
//	blocker test "Имя"   — проверить, сработают ли правила на имя
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/gotd/contrib/middleware/floodwait"
	gotdlog "github.com/gotd/log"
	"github.com/gotd/log/logslog"
	"github.com/gotd/td/session"
	"github.com/gotd/td/telegram"
	"github.com/gotd/td/telegram/auth"
	"github.com/gotd/td/telegram/auth/qrlogin"
	"github.com/gotd/td/telegram/dcs"
	"github.com/gotd/td/telegram/updates"
	"github.com/gotd/td/telegram/updates/hook"
	"github.com/gotd/td/tg"
	"github.com/gotd/td/transport"

	"github.com/arxonic/stalking-blocker/internal/bot"
	"github.com/arxonic/stalking-blocker/internal/config"
	"github.com/arxonic/stalking-blocker/internal/store"
)

const usage = `Использование:
  blocker login        войти в аккаунт Telegram по QR-коду (один раз)
  blocker login code   войти по коду из Telegram или SMS
  blocker run          запустить блокировщик
  blocker test "Имя"   проверить правила для имени

Переменные окружения: TG_API_ID, TG_API_HASH, TG_PHONE,
TG_TRANSPORT (websocket или tcp, по умолчанию websocket),
CONFIG (по умолчанию config.yaml), DATA_DIR (по умолчанию data), LOG_LEVEL.`

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, usage)
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	log := newLogger()
	cfg, err := config.Load(envOr("CONFIG", "config.yaml"))
	if err != nil {
		fmt.Fprintln(os.Stderr, "Ошибка в настройках:", err)
		os.Exit(1)
	}

	switch os.Args[1] {
	case "run":
		err = run(ctx, cfg, log)
	case "login":
		method := "qr"
		if len(os.Args) > 2 {
			method = os.Args[2]
		}
		if method != "qr" && method != "code" {
			fmt.Fprintln(os.Stderr, usage)
			os.Exit(2)
		}
		err = login(ctx, cfg, method)
	case "test":
		err = testNames(cfg, os.Args[2:])
	default:
		fmt.Fprintln(os.Stderr, usage)
		os.Exit(2)
	}
	if err != nil && !errors.Is(err, context.Canceled) {
		fmt.Fprintln(os.Stderr, "Ошибка:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, cfg *config.Config, log *slog.Logger) error {
	if err := cfg.RequireTelegram(); err != nil {
		return err
	}
	if _, err := os.Stat(cfg.SessionPath()); errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("нет сессии %s: сначала войдите командой login", cfg.SessionPath())
	}
	st, err := store.Open(cfg.DBPath())
	if err != nil {
		return fmt.Errorf("база данных: %w", err)
	}
	defer st.Close()

	dispatcher := tg.NewUpdateDispatcher()
	gaps := updates.New(updates.Config{
		Handler: telegram.UpdateHandlerFunc(func(ctx context.Context, u tg.UpdatesClass) error {
			logUpdates(ctx, log, "обновление передано обработчику", u)
			return dispatcher.Handle(ctx, u)
		}),
		Logger: gotdLogger("updates", slog.LevelWarn),
	})
	waiter := floodwait.NewWaiter().WithCallback(func(_ context.Context, w floodwait.FloodWait) {
		log.Warn("Telegram просит подождать (FLOOD_WAIT)", "method", w.Name, "duration", w.Duration)
	})
	client := newClient(cfg, telegram.Options{
		UpdateHandler: telegram.UpdateHandlerFunc(func(ctx context.Context, u tg.UpdatesClass) error {
			logUpdates(ctx, log, "обновление от Telegram", u)
			return gaps.Handle(ctx, u)
		}),
		Middlewares: []telegram.Middleware{waiter, hook.UpdateHook(gaps.Handle)},
	})

	return waiter.Run(ctx, func(ctx context.Context) error {
		return client.Run(ctx, func(ctx context.Context) error {
			status, err := client.Auth().Status(ctx)
			if err != nil {
				return err
			}
			if !status.Authorized {
				return errors.New("сессия недействительна (возможно, завершена в настройках Telegram): войдите заново командой login")
			}
			self, err := client.Self(ctx)
			if err != nil {
				return err
			}
			b, err := bot.New(client.API(), st, cfg, log, self.ID)
			if err != nil {
				return err
			}
			dispatcher.OnNewMessage(b.OnNewMessage)
			go b.Work(ctx)

			log.Info("блокировщик запущен", "user_id", self.ID, "dry_run", cfg.DryRun, "transport", cfg.Telegram.Transport)
			return gaps.Run(ctx, client.API(), self.ID, updates.AuthOptions{
				OnStart: func(context.Context) { b.Enqueue(b.Startup) },
			})
		})
	})
}

func login(ctx context.Context, cfg *config.Config, method string) error {
	if err := cfg.RequireTelegram(); err != nil {
		return err
	}
	if err := os.MkdirAll(cfg.DataDir, 0o700); err != nil {
		return err
	}
	fmt.Printf("Подключаюсь к Telegram (транспорт: %s)…\n", cfg.Telegram.Transport)
	// Предупреждения библиотеки при входе — ожидаемый шум (например,
	// AUTH_KEY_UNREGISTERED: «сессия ещё не вошла»), и они перебивают
	// подсказки. Показываем только ошибки, а про долгое молчание Telegram
	// сообщаем сами.
	dispatcher := tg.NewUpdateDispatcher()
	loggedIn := qrlogin.OnLoginToken(dispatcher) // сигнал «QR отсканирован»
	client := newClient(cfg, telegram.Options{
		Logger:        gotdLogger("telegram", slog.LevelError),
		UpdateHandler: dispatcher,
	})
	ta := newTerminalAuth(cfg.Telegram.Phone)
	go func() {
		select {
		case <-ta.connected:
		case <-ctx.Done():
		case <-time.After(30 * time.Second):
			fmt.Printf("\nTelegram не отвечает уже 30 секунд. Похоже, соединение блокируется.\n"+
				"Сейчас TG_TRANSPORT=%s; попробуйте другое значение (websocket или tcp) в .env.\n"+
				"Прервать: Ctrl+C.\n", cfg.Telegram.Transport)
		}
	}()
	return client.Run(ctx, func(ctx context.Context) error {
		status, err := client.Auth().Status(ctx)
		if err != nil {
			return fmt.Errorf("проверка сессии: %w", err)
		}
		ta.markConnected()
		if status.Authorized {
			fmt.Println("Вход уже выполнен, повторять не нужно.")
		} else if method == "code" {
			if err := auth.NewFlow(ta, auth.SendCodeOptions{}).Run(ctx, client.Auth()); err != nil {
				return fmt.Errorf("вход: %w", err)
			}
		} else {
			// Вход по QR не зависит от доставки кода: телефон, где Telegram
			// уже открыт, сам подтверждает новое устройство.
			qr := qrlogin.NewQR(client.API(), cfg.Telegram.APIID, cfg.Telegram.APIHash, qrlogin.Options{
				Migrate:  client.MigrateTo,
				Password: ta.Password,
			})
			if _, err := qr.Auth(ctx, loggedIn, showQR); err != nil {
				return fmt.Errorf("вход по QR: %w", err)
			}
		}
		self, err := client.Self(ctx)
		if err != nil {
			return err
		}
		fmt.Printf("\nГотово: вход выполнен как %s %s (id %d).\nСессия сохранена в %s. Теперь запустите: docker compose up -d\n",
			self.FirstName, self.LastName, self.ID, cfg.SessionPath())
		return nil
	})
}

// logUpdates пишет в debug-лог типы обновлений (без содержимого):
// по ним видно, доходят ли сообщения от Telegram до программы.
func logUpdates(ctx context.Context, log *slog.Logger, msg string, u tg.UpdatesClass) {
	if !log.Enabled(ctx, slog.LevelDebug) {
		return
	}
	var types []string
	switch u := u.(type) {
	case *tg.Updates:
		for _, x := range u.Updates {
			types = append(types, x.TypeName())
		}
	case *tg.UpdatesCombined:
		for _, x := range u.Updates {
			types = append(types, x.TypeName())
		}
	case *tg.UpdateShort:
		types = append(types, u.Update.TypeName())
	default:
		types = append(types, u.TypeName())
	}
	log.Debug(msg, "types", strings.Join(types, ","))
}

func testNames(cfg *config.Config, names []string) error {
	if len(names) == 0 {
		return errors.New(`укажите имя: blocker test "Илья Хард"`)
	}
	m, err := cfg.Matcher()
	if err != nil {
		return err
	}
	for _, name := range names {
		fmt.Println(bot.ExplainName(m.Match(name), name, cfg.Scoring.BlockThreshold, cfg.Scoring.QuarantineThreshold))
		fmt.Println()
	}
	return nil
}

// newClient создаёт клиент Telegram с сессией, логгером и выбранным транспортом.
func newClient(cfg *config.Config, opts telegram.Options) *telegram.Client {
	if opts.Logger == nil {
		opts.Logger = gotdLogger("telegram", slog.LevelWarn)
	}
	opts.SessionStorage = &session.FileStorage{Path: cfg.SessionPath()}
	opts.Device = device
	if cfg.Telegram.Transport == "tcp" {
		opts.Resolver = dcs.Plain(dcs.PlainOptions{Protocol: transport.Abridged, Obfuscated: true})
	} else {
		opts.Resolver = dcs.Websocket(dcs.WebsocketOptions{})
	}
	return telegram.NewClient(cfg.Telegram.APIID, cfg.Telegram.APIHash, opts)
}

// device — так сессия называется в «Настройки → Устройства» в Telegram.
var device = telegram.DeviceConfig{
	DeviceModel:   "stalking-blocker",
	SystemVersion: "linux",
	AppVersion:    "1.0",
}

func newLogger() *slog.Logger {
	level := slog.LevelInfo
	if os.Getenv("LOG_LEVEL") == "debug" {
		level = slog.LevelDebug
	}
	return slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: level}))
}

// gotdLogger — внутренние логи библиотеки начиная с уровня level.
func gotdLogger(component string, level slog.Level) gotdlog.Logger {
	h := slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: level})
	return logslog.New(slog.New(h).With("component", component))
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}
