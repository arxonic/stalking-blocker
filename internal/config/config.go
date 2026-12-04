// Package config загружает настройки из YAML-файла и переменных окружения.
// Секреты (api_id, api_hash, телефон) берутся только из окружения (.env),
// чтобы config.yaml можно было спокойно хранить в git.
package config

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"

	"gopkg.in/yaml.v3"

	"github.com/arxonic/stalking-blocker/internal/matcher"
	"github.com/arxonic/stalking-blocker/internal/scoring"
)

type Config struct {
	Telegram Telegram `yaml:"-"`
	DataDir  string   `yaml:"-"`

	// DryRun: ничего не блокировать, только присылать отчёты
	// «был бы заблокирован». Удобно для первой недели.
	DryRun bool `yaml:"dry_run"`

	Actions  Actions  `yaml:"actions"`
	Evidence Evidence `yaml:"evidence"`

	// StartupScanDays: при запуске проверить чаты, где последнее входящее
	// сообщение пришло не раньше стольких дней назад (пока программа
	// не работала). 0 — не проверять.
	StartupScanDays int `yaml:"startup_scan_days"`

	Scoring Scoring `yaml:"scoring"`
}

type Telegram struct {
	APIID   int
	APIHash string
	Phone   string
	// Transport: "websocket" — через HTTPS до *.web.telegram.org, как
	// Telegram Web (работает, когда прямые соединения к Telegram закрыты);
	// "tcp" — напрямую, с обфускацией, как Telegram Desktop.
	Transport string
}

type Actions struct {
	ReportSpam bool `yaml:"report_spam"`
	Archive    bool `yaml:"archive"`
	// MuteQuarantine выключает уведомления из чатов аккаунтов в карантине.
	MuteQuarantine bool `yaml:"mute_quarantine"`
}

type Evidence struct {
	DownloadMedia bool `yaml:"download_media"`
	MaxMediaMB    int  `yaml:"max_media_mb"`
	HistoryLimit  int  `yaml:"history_limit"`
}

type Scoring struct {
	BlockThreshold      int            `yaml:"block_threshold"`
	QuarantineThreshold int            `yaml:"quarantine_threshold"`
	NameRules           []matcher.Rule `yaml:"name_rules"`
	NewAccount          struct {
		Score int   `yaml:"score"`
		MinID int64 `yaml:"min_id"`
	} `yaml:"new_account"`
	NoPhoto struct {
		Score int `yaml:"score"`
	} `yaml:"no_photo"`
	KnownPhoto struct {
		Score       int `yaml:"score"`
		MaxDistance int `yaml:"max_distance"`
		MaxPhotos   int `yaml:"max_photos"`
	} `yaml:"known_photo"`
}

// Load читает файл, применяет значения по умолчанию и окружение.
func Load(path string) (*Config, error) {
	cfg := defaults()
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("чтение конфига: %w", err)
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true) // опечатка в ключе — ошибка, а не тихо проигнорированная настройка
	if err := dec.Decode(cfg); err != nil {
		return nil, fmt.Errorf("разбор %s: %w", path, err)
	}

	cfg.DataDir = envOr("DATA_DIR", "data")
	cfg.Telegram.APIHash = os.Getenv("TG_API_HASH")
	cfg.Telegram.Phone = os.Getenv("TG_PHONE")
	cfg.Telegram.Transport = envOr("TG_TRANSPORT", "websocket")
	if v := os.Getenv("TG_API_ID"); v != "" {
		id, err := strconv.Atoi(v)
		if err != nil {
			return nil, fmt.Errorf("TG_API_ID должен быть числом: %w", err)
		}
		cfg.Telegram.APIID = id
	}
	return cfg, cfg.validate()
}

func defaults() *Config {
	c := &Config{StartupScanDays: 3}
	c.Actions.Archive = true
	c.Actions.MuteQuarantine = true
	c.Evidence = Evidence{DownloadMedia: true, MaxMediaMB: 50, HistoryLimit: 1000}
	c.Scoring.BlockThreshold = 80
	c.Scoring.QuarantineThreshold = 40
	c.Scoring.NewAccount.Score = 20
	c.Scoring.NoPhoto.Score = 10
	c.Scoring.KnownPhoto.Score = 80
	c.Scoring.KnownPhoto.MaxDistance = 10
	c.Scoring.KnownPhoto.MaxPhotos = 10
	return c
}

func (c *Config) validate() error {
	var errs []error
	if d := c.Scoring.KnownPhoto.MaxDistance; d < 0 || d > 32 {
		errs = append(errs, errors.New("scoring.known_photo.max_distance должен быть от 0 до 32"))
	}
	if c.Scoring.KnownPhoto.MaxPhotos < 1 {
		errs = append(errs, errors.New("scoring.known_photo.max_photos должен быть не меньше 1"))
	}
	if c.Evidence.HistoryLimit < 0 || c.Evidence.MaxMediaMB < 0 || c.StartupScanDays < 0 {
		errs = append(errs, errors.New("лимиты не могут быть отрицательными"))
	}
	if _, err := c.Matcher(); err != nil {
		errs = append(errs, fmt.Errorf("scoring.name_rules: %w", err))
	}
	return errors.Join(errs...)
}

// RequireTelegram проверяет, что заданы данные для входа в Telegram.
func (c *Config) RequireTelegram() error {
	var missing []string
	if c.Telegram.APIID == 0 {
		missing = append(missing, "TG_API_ID")
	}
	if c.Telegram.APIHash == "" {
		missing = append(missing, "TG_API_HASH")
	}
	if len(missing) > 0 {
		return fmt.Errorf("не заданы переменные окружения: %v (возьмите их на https://my.telegram.org)", missing)
	}
	if t := c.Telegram.Transport; t != "websocket" && t != "tcp" {
		return fmt.Errorf("TG_TRANSPORT=%q: допустимо websocket или tcp", t)
	}
	return nil
}

func (c *Config) SessionPath() string { return filepath.Join(c.DataDir, "session.json") }
func (c *Config) DBPath() string      { return filepath.Join(c.DataDir, "blocker.db") }
func (c *Config) MediaDir() string    { return filepath.Join(c.DataDir, "media") }

// Matcher собирает правила для имён.
func (c *Config) Matcher() (*matcher.Matcher, error) {
	return matcher.New(c.Scoring.NameRules)
}

// Scorer собирает оценщик по настройкам.
func (c *Config) Scorer() (*scoring.Scorer, error) {
	m, err := c.Matcher()
	if err != nil {
		return nil, err
	}
	s := c.Scoring
	return scoring.New(scoring.Config{
		BlockThreshold:        s.BlockThreshold,
		QuarantineThreshold:   s.QuarantineThreshold,
		NewAccountScore:       s.NewAccount.Score,
		NewAccountMinID:       s.NewAccount.MinID,
		NoPhotoScore:          s.NoPhoto.Score,
		KnownPhotoScore:       s.KnownPhoto.Score,
		KnownPhotoMaxDistance: s.KnownPhoto.MaxDistance,
	}, m)
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}
