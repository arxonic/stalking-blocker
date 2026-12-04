package store

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func TestStore(t *testing.T) {
	ctx := context.Background()
	s, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	if a, err := s.GetAccount(ctx, 1); err != nil || a != nil {
		t.Fatalf("пустая база: %v, %v", a, err)
	}

	for _, a := range []Account{
		{UserID: 7_500_000_000, AccessHash: 11, FirstName: "Илья", LastName: "Хард", Status: StatusBlocked, Score: 95},
		{UserID: 7_100_000_000, AccessHash: 12, FirstName: "Хардюшоночек", Status: StatusBlocked, Score: 90},
		{UserID: 100, AccessHash: 13, Status: StatusAllowed},
		{UserID: 8_000_000_000, AccessHash: 14, FirstName: "Пётр", Status: StatusQuarantine, Score: 45},
	} {
		if err := s.SaveAccount(ctx, a); err != nil {
			t.Fatal(err)
		}
	}

	a, err := s.GetAccount(ctx, 7_500_000_000)
	if err != nil || a == nil || a.LastName != "Хард" || a.Status != StatusBlocked {
		t.Fatalf("GetAccount: %+v, %v", a, err)
	}

	if id, err := s.MinBlockedID(ctx); err != nil || id != 7_100_000_000 {
		t.Errorf("MinBlockedID = %d, %v", id, err)
	}

	date := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	msgs := []Message{
		{UserID: 7_500_000_000, MsgID: 1, Date: date, Text: "Почему ты молчишь?"},
		{UserID: 7_500_000_000, MsgID: 1, Date: date, Text: "дубликат игнорируется"},
		{UserID: 7_500_000_000, MsgID: 2, Date: date, MediaType: "messageMediaPhoto", MediaPath: "/data/media/1.jpg"},
		{UserID: 8_000_000_000, MsgID: 3, Date: date, Text: "Привет, это я"},
	}
	for _, m := range msgs {
		if err := s.SaveMessage(ctx, m); err != nil {
			t.Fatal(err)
		}
	}
	if ok, _ := s.HasMessage(ctx, 7_500_000_000, 2); !ok {
		t.Error("HasMessage: сообщение 2 должно быть")
	}

	for _, a := range []Avatar{
		{UserID: 7_500_000_000, PhotoID: 1, Hash: 0xFFFF_0000_FFFF_0000, Path: "/data/media/a1.jpg"},
		{UserID: 7_500_000_000, PhotoID: 1, Hash: 1}, // дубликат игнорируется
		{UserID: 7_100_000_000, PhotoID: 2, Hash: 0x8000_0000_0000_0001},
		{UserID: 8_000_000_000, PhotoID: 3, Hash: 42}, // карантин — не «его» фото
	} {
		if err := s.SaveAvatar(ctx, a); err != nil {
			t.Fatal(err)
		}
	}
	if own, err := s.AvatarsOf(ctx, 8_000_000_000); err != nil || len(own) != 1 || own[0].Hash != 42 {
		t.Errorf("AvatarsOf = %+v, %v", own, err)
	}
	avatars, err := s.BlockedAvatars(ctx)
	if err != nil || len(avatars) != 2 {
		t.Fatalf("BlockedAvatars = %+v, %v", avatars, err)
	}
	for _, a := range avatars {
		if a.PhotoID == 2 && a.Hash != 0x8000_0000_0000_0001 {
			t.Errorf("хэш со старшим битом испорчен: %x", a.Hash)
		}
		if a.PhotoID == 1 && a.Hash != 0xFFFF_0000_FFFF_0000 {
			t.Errorf("дубликат перезаписал хэш: %x", a.Hash)
		}
	}

	if err := s.SetStatus(ctx, 7_500_000_000, StatusAllowed); err != nil {
		t.Fatal(err)
	}
	if err := s.SetStatus(ctx, 42, StatusAllowed); err == nil {
		t.Error("SetStatus для неизвестного аккаунта должен вернуть ошибку")
	}
	if id, _ := s.MinBlockedID(ctx); id != 7_100_000_000 {
		t.Errorf("MinBlockedID после разблокировки = %d", id)
	}

	if avatars, _ := s.BlockedAvatars(ctx); len(avatars) != 1 {
		t.Errorf("после /allow фото аккаунта не должны считаться «его»: %+v", avatars)
	}

	st, err := s.Stats(ctx)
	if err != nil || st.Blocked != 1 || st.Quarantine != 1 || st.Allowed != 2 || st.Messages != 3 || st.BlockedAvatars != 1 {
		t.Errorf("Stats = %+v, %v", st, err)
	}

	if err := s.DeleteAccount(ctx, 100); err != nil {
		t.Fatal(err)
	}
	if a, _ := s.GetAccount(ctx, 100); a != nil {
		t.Error("DeleteAccount: аккаунт остался")
	}

	if err := s.AddEvent(ctx, 1, "blocked", "test"); err != nil {
		t.Fatal(err)
	}
}
