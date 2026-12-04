package bot

import (
	"context"
	"io"
	"log/slog"
	"math"
	"testing"

	"github.com/gotd/td/bin"
	"github.com/gotd/td/tg"
)

const selfID = 1000

func newQueueBot() *Bot {
	return &Bot{
		selfID: selfID,
		log:    slog.New(slog.NewTextHandler(io.Discard, nil)),
		jobs:   make(chan func(context.Context), 10),
	}
}

// Сообщение доходит от диспетчера gotd до очереди бота.
func TestCommandsInSavedMessages(t *testing.T) {
	tests := []struct {
		name string
		msg  *tg.Message
		want int // задач в очереди
	}{
		{"исходящая команда", savedMsg("/stats", true), 1},
		{"команда без флага out", savedMsg("/stats", false), 1},
		{"команда с пробелами", savedMsg("  /test Илья Хард", true), 1},
		{"обычная заметка", savedMsg("купить хлеб", true), 0},
		{"ответ бота", savedMsg("✅ Блокировщик запущен", true), 0},
		{"пересланная команда", forwarded(savedMsg("/stats", false)), 0},
		{"входящее от незнакомца", &tg.Message{ID: 7, PeerID: &tg.PeerUser{UserID: 42}, Message: "привет"}, 1},
		{"исходящее незнакомцу", &tg.Message{ID: 8, Out: true, PeerID: &tg.PeerUser{UserID: 42}, Message: "/stats"}, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b := newQueueBot()
			d := tg.NewUpdateDispatcher()
			d.OnNewMessage(b.OnNewMessage)
			err := d.Handle(context.Background(), &tg.Updates{
				Updates: []tg.UpdateClass{&tg.UpdateNewMessage{Message: tt.msg}},
			})
			if err != nil {
				t.Fatal(err)
			}
			if got := len(b.jobs); got != tt.want {
				t.Errorf("задач в очереди %d, ожидалось %d", got, tt.want)
			}
		})
	}
}

func savedMsg(text string, out bool) *tg.Message {
	m := &tg.Message{ID: 1, PeerID: &tg.PeerUser{UserID: selfID}, Message: text}
	m.SetOut(out)
	return m
}

func forwarded(m *tg.Message) *tg.Message {
	m.SetFwdFrom(tg.MessageFwdHeader{FromID: &tg.PeerUser{UserID: 42}})
	return m
}

// Настройка уходит в Telegram и для «включить звук», где значение — ноль.
func TestMuteSettings(t *testing.T) {
	for _, tc := range []struct {
		muted bool
		want  int
	}{{true, math.MaxInt32}, {false, 0}} {
		var buf bin.Buffer
		in := muteSettings(tc.muted)
		if err := in.Encode(&buf); err != nil {
			t.Fatal(err)
		}
		var out tg.InputPeerNotifySettings
		if err := out.Decode(&buf); err != nil {
			t.Fatal(err)
		}
		got, ok := out.GetMuteUntil()
		if !ok || got != tc.want {
			t.Errorf("muted=%v: mute_until=%d, передано=%v; ожидалось %d", tc.muted, got, ok, tc.want)
		}
	}
}
