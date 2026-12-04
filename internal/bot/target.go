package bot

import (
	"strings"

	"github.com/gotd/td/tg"

	"github.com/arxonic/stalking-blocker/internal/store"
)

// target — аккаунт, о котором принимается решение. Собирается либо из
// tg.User (пришло сообщение), либо из базы (команда /block или /allow).
type target struct {
	ID         int64
	AccessHash int64
	FirstName  string
	LastName   string
	Usernames  []string
	Phone      string
	HasPhoto   bool
	PhotoID    int64 // текущее фото профиля, 0 — нет или неизвестно
}

func targetFromUser(u *tg.User) target {
	t := target{
		ID:         u.ID,
		AccessHash: u.AccessHash,
		FirstName:  u.FirstName,
		LastName:   u.LastName,
		Phone:      u.Phone,
	}
	if u.Username != "" {
		t.Usernames = append(t.Usernames, u.Username)
	}
	for _, un := range u.Usernames {
		if un.Username != "" && un.Username != u.Username {
			t.Usernames = append(t.Usernames, un.Username)
		}
	}
	if p, ok := u.Photo.(*tg.UserProfilePhoto); ok {
		t.HasPhoto, t.PhotoID = true, p.PhotoID
	}
	return t
}

func targetFromAccount(a *store.Account) target {
	t := target{
		ID:         a.UserID,
		AccessHash: a.AccessHash,
		FirstName:  a.FirstName,
		LastName:   a.LastName,
		Phone:      a.Phone,
		HasPhoto:   a.HasPhoto,
	}
	for _, un := range strings.Split(a.Username, ", ") {
		if un != "" {
			t.Usernames = append(t.Usernames, un)
		}
	}
	return t
}

func (t target) peer() *tg.InputPeerUser {
	return &tg.InputPeerUser{UserID: t.ID, AccessHash: t.AccessHash}
}

// nameFields — то, что проверяется правилами для имён.
func (t target) nameFields() []string {
	return append([]string{t.FirstName, t.LastName}, t.Usernames...)
}

func (t target) name() string {
	if n := strings.TrimSpace(t.FirstName + " " + t.LastName); n != "" {
		return n
	}
	return "(без имени)"
}

func (t target) account(status store.Status, score int, reasons string) store.Account {
	return store.Account{
		UserID:     t.ID,
		AccessHash: t.AccessHash,
		FirstName:  t.FirstName,
		LastName:   t.LastName,
		Username:   strings.Join(t.Usernames, ", "),
		Phone:      t.Phone,
		HasPhoto:   t.HasPhoto,
		Status:     status,
		Score:      score,
		Reasons:    reasons,
	}
}
