package scoring

import (
	"testing"

	"github.com/arxonic/stalking-blocker/internal/matcher"
)

func newTestScorer(t *testing.T) *Scorer {
	t.Helper()
	m, err := matcher.New([]matcher.Rule{
		{Name: "корень «хард»", Patterns: []string{"хард"}, Exceptions: []string{"richard"}, Score: 80},
		{Name: "имя Илья", Patterns: []string{"илья", "илюх", "илюш"}, Score: 15},
	})
	if err != nil {
		t.Fatal(err)
	}
	s, err := New(Config{
		BlockThreshold:        80,
		QuarantineThreshold:   40,
		NewAccountScore:       20,
		NoPhotoScore:          10,
		KnownPhotoScore:       80,
		KnownPhotoMaxDistance: 10,
	}, m)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

const (
	hisPhoto   uint64 = 0xA5A5_F0F0_0FF0_3C3C
	otherPhoto uint64 = 0x1234_5678_9ABC_DEF0
)

func TestVerdicts(t *testing.T) {
	s := newTestScorer(t)
	known := Knowledge{
		MinBlockedID:  7_000_000_000,
		BlockedPhotos: []KnownPhoto{{UserID: 7_000_000_000, Hash: hisPhoto}},
	}

	tests := []struct {
		name string
		c    Candidate
		want Verdict
	}{
		{
			name: "имя с корнем — блок сразу",
			c:    Candidate{UserID: 1, FirstName: "Илья", LastName: "Хард", HasPhoto: true},
			want: Block,
		},
		{
			name: "username с корнем — блок",
			c:    Candidate{UserID: 1, FirstName: "Вася", Usernames: []string{"x4rd_2026"}, HasPhoto: true},
			want: Block,
		},
		{
			name: "обычный человек со старым аккаунтом и своим фото",
			c:    Candidate{UserID: 100, FirstName: "Мария", HasPhoto: true, Photos: []uint64{otherPhoto}},
			want: Allow,
		},
		{
			name: "новый аккаунт без фото — ещё не повод",
			c:    Candidate{UserID: 7_100_000_000, FirstName: "Аноним"},
			want: Allow,
		},
		{
			name: "новый аккаунт без фото, Илья — карантин",
			c:    Candidate{UserID: 7_100_000_000, FirstName: "Илюша"},
			want: Quarantine,
		},
		{
			name: "нейтральное имя, но его фото после пережатия — блок",
			c: Candidate{UserID: 7_200_000_000, FirstName: "Пётр", HasPhoto: true,
				Photos: []uint64{otherPhoto, hisPhoto ^ 0b1011}}, // отличие в 3 бита
			want: Block,
		},
		{
			name: "похожее, но другое фото — не повод",
			c: Candidate{UserID: 100, FirstName: "Пётр", HasPhoto: true,
				Photos: []uint64{hisPhoto ^ 0xFFFF}}, // отличие в 16 бит
			want: Allow,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := s.Evaluate(tt.c, known)
			if res.Verdict != tt.want {
				t.Errorf("вердикт %v, ожидался %v; баллы %d: %s", res.Verdict, tt.want, res.Score, res.Summary())
			}
		})
	}
}

func TestOwnPhotoIsNotKnown(t *testing.T) {
	s := newTestScorer(t)
	res := s.Evaluate(
		Candidate{UserID: 5, FirstName: "Кто-то", HasPhoto: true, Photos: []uint64{hisPhoto}},
		Knowledge{BlockedPhotos: []KnownPhoto{{UserID: 5, Hash: hisPhoto}}},
	)
	if res.Score != 0 {
		t.Errorf("своё же фото не должно давать баллы: %s", res.Summary())
	}
}

func TestNewAccountNeedsThreshold(t *testing.T) {
	s := newTestScorer(t)
	res := s.Evaluate(Candidate{UserID: 9_000_000_000, FirstName: "Кто-то", HasPhoto: true}, Knowledge{})
	if res.Score != 0 {
		t.Errorf("без заблокированных аккаунтов «новый аккаунт» не должен срабатывать: %s", res.Summary())
	}
}

func TestConfigValidation(t *testing.T) {
	m, _ := matcher.New([]matcher.Rule{{Patterns: []string{"хард"}, Score: 1}})
	if _, err := New(Config{BlockThreshold: 50, QuarantineThreshold: 60}, m); err == nil {
		t.Error("порог карантина выше порога блокировки должен быть ошибкой")
	}
}
