// Package scoring складывает баллы по признакам и выносит решение:
// пропустить, отправить на проверку («карантин») или заблокировать.
package scoring

import (
	"fmt"
	"strings"

	"github.com/arxonic/stalking-blocker/internal/imagehash"
	"github.com/arxonic/stalking-blocker/internal/matcher"
)

// Verdict — решение по аккаунту.
type Verdict int

const (
	Allow Verdict = iota
	Quarantine
	Block
)

func (v Verdict) String() string {
	switch v {
	case Block:
		return "block"
	case Quarantine:
		return "quarantine"
	default:
		return "allow"
	}
}

// Config — пороги и веса признаков.
type Config struct {
	BlockThreshold      int
	QuarantineThreshold int

	NewAccountScore int
	// NewAccountMinID: аккаунты с ID не меньше этого считаются новыми.
	// 0 — порог берётся из Knowledge (самый маленький ID среди заблокированных).
	NewAccountMinID int64

	NoPhotoScore int

	KnownPhotoScore int
	// KnownPhotoMaxDistance: насколько хэши фото могут отличаться (из 64 бит),
	// чтобы считаться одним фото. После пережатия обычно 0–5.
	KnownPhotoMaxDistance int
}

// Candidate — аккаунт, который написал впервые.
type Candidate struct {
	UserID    int64
	FirstName string
	LastName  string
	Usernames []string
	HasPhoto  bool
	Photos    []uint64 // хэши фото профиля
}

// KnownPhoto — фото с заблокированного аккаунта.
type KnownPhoto struct {
	UserID int64
	Hash   uint64
}

// Knowledge — то, что уже известно о преследователе из базы.
type Knowledge struct {
	MinBlockedID  int64 // 0, если заблокированных ещё нет
	BlockedPhotos []KnownPhoto
}

// Reason — сработавший признак.
type Reason struct {
	Text  string
	Score int
}

// Result — итог оценки.
type Result struct {
	Score   int
	Reasons []Reason
	Verdict Verdict
}

// Summary — причины одной строкой, для базы и логов.
func (r Result) Summary() string {
	parts := make([]string, len(r.Reasons))
	for i, reason := range r.Reasons {
		parts[i] = reason.Text
		if reason.Score != 0 {
			parts[i] += fmt.Sprintf(" +%d", reason.Score)
		}
	}
	return strings.Join(parts, "; ")
}

// Scorer оценивает кандидатов.
type Scorer struct {
	cfg   Config
	names *matcher.Matcher
}

// New создаёт Scorer.
func New(cfg Config, names *matcher.Matcher) (*Scorer, error) {
	if cfg.BlockThreshold <= 0 {
		return nil, fmt.Errorf("порог блокировки должен быть больше нуля")
	}
	if cfg.QuarantineThreshold <= 0 || cfg.QuarantineThreshold > cfg.BlockThreshold {
		return nil, fmt.Errorf("порог карантина должен быть от 1 до порога блокировки (%d)", cfg.BlockThreshold)
	}
	return &Scorer{cfg: cfg, names: names}, nil
}

// Evaluate считает баллы кандидата.
func (s *Scorer) Evaluate(c Candidate, k Knowledge) Result {
	var res Result
	add := func(score int, format string, args ...any) {
		if score == 0 {
			return
		}
		res.Reasons = append(res.Reasons, Reason{Text: fmt.Sprintf(format, args...), Score: score})
		res.Score += score
	}

	fields := append([]string{c.FirstName, c.LastName}, c.Usernames...)
	for _, h := range s.names.Match(fields...) {
		add(h.Score, "%s («%s»)", h.Rule, h.Value)
	}

	minID := s.cfg.NewAccountMinID
	if minID == 0 {
		minID = k.MinBlockedID
	}
	if minID > 0 && c.UserID >= minID {
		add(s.cfg.NewAccountScore, "новый аккаунт (id ≥ %d)", minID)
	}

	if !c.HasPhoto {
		add(s.cfg.NoPhotoScore, "нет фото")
	}

	if match, dist, ok := s.knownPhoto(c, k.BlockedPhotos); ok {
		add(s.cfg.KnownPhotoScore, "фото как у заблокированного id %d (отличие %d из 64)", match.UserID, dist)
	}

	switch {
	case res.Score >= s.cfg.BlockThreshold:
		res.Verdict = Block
	case res.Score >= s.cfg.QuarantineThreshold:
		res.Verdict = Quarantine
	default:
		res.Verdict = Allow
	}
	return res
}

// knownPhoto ищет среди фото кандидата самое близкое к фото заблокированных.
func (s *Scorer) knownPhoto(c Candidate, known []KnownPhoto) (best KnownPhoto, bestDist int, ok bool) {
	if s.cfg.KnownPhotoScore == 0 {
		return KnownPhoto{}, 0, false
	}
	bestDist = 65
	for _, h := range c.Photos {
		for _, kp := range known {
			if kp.UserID == c.UserID {
				continue
			}
			if d := imagehash.Distance(h, kp.Hash); d < bestDist {
				best, bestDist = kp, d
			}
		}
	}
	return best, bestDist, bestDist <= s.cfg.KnownPhotoMaxDistance
}
