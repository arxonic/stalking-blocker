// Package matcher ищет в именах заданные корни с учётом попыток обхода:
// латиница вместо кириллицы, транслит, leet, разделители, «красивые» шрифты.
package matcher

import (
	"errors"
	"fmt"
	"strings"
)

// Rule — правило для имени: если хоть один шаблон найден, начисляется Score.
type Rule struct {
	Name       string   `yaml:"name"`
	Patterns   []string `yaml:"patterns"`
	Exceptions []string `yaml:"exceptions"`
	Score      int      `yaml:"score"`
}

// Hit — сработавшее правило.
type Hit struct {
	Rule    string
	Score   int
	Pattern string // шаблон из конфига
	Value   string // поле, в котором он найден (имя, фамилия или username)
}

type skeleton struct {
	visual, translit string
}

type compiledRule struct {
	Rule
	patterns                     []skeleton // по одному на шаблон
	visualExcept, translitExcept []string
}

// Matcher проверяет имена по набору правил.
type Matcher struct {
	rules []compiledRule
}

// New компилирует правила.
func New(rules []Rule) (*Matcher, error) {
	m := &Matcher{}
	for i, r := range rules {
		if r.Name == "" {
			r.Name = fmt.Sprintf("правило %d", i+1)
		}
		if len(r.Patterns) == 0 {
			return nil, fmt.Errorf("%s: нет шаблонов", r.Name)
		}
		cr := compiledRule{Rule: r}
		for _, p := range r.Patterns {
			v, t := visualSkeleton(p), translitSkeleton(p)
			if v == "" && t == "" {
				return nil, fmt.Errorf("%s: шаблон %q пуст после нормализации", r.Name, p)
			}
			cr.patterns = append(cr.patterns, skeleton{visual: v, translit: t})
		}
		for _, e := range r.Exceptions {
			if v := visualSkeleton(e); v != "" {
				cr.visualExcept = append(cr.visualExcept, v)
			}
			if t := translitSkeleton(e); t != "" {
				cr.translitExcept = append(cr.translitExcept, t)
			}
		}
		m.rules = append(m.rules, cr)
	}
	if len(m.rules) == 0 {
		return nil, errors.New("нет ни одного правила для имён")
	}
	return m, nil
}

// Match проверяет каждое поле (имя, фамилию, username) отдельно.
// Каждое правило срабатывает не больше одного раза.
func (m *Matcher) Match(fields ...string) []Hit {
	var hits []Hit
	for _, r := range m.rules {
		if h, ok := r.match(fields); ok {
			hits = append(hits, h)
		}
	}
	return hits
}

func (r compiledRule) match(fields []string) (Hit, bool) {
	for _, f := range fields {
		if strings.TrimSpace(f) == "" {
			continue
		}
		v := strip(visualSkeleton(f), r.visualExcept)
		t := ""
		if needsTranslit(f) {
			t = strip(translitSkeleton(f), r.translitExcept)
		}
		for i, p := range r.patterns {
			if contains(v, p.visual) || contains(t, p.translit) {
				return Hit{Rule: r.Name, Score: r.Score, Pattern: r.Patterns[i], Value: f}, true
			}
		}
	}
	return Hit{}, false
}

// strip вырезает слова-исключения, оставляя на их месте разделитель,
// чтобы из остатков не склеилось новое совпадение.
func strip(s string, exceptions []string) string {
	for _, e := range exceptions {
		s = strings.ReplaceAll(s, e, "|")
	}
	return s
}

func contains(s, sub string) bool {
	return sub != "" && strings.Contains(s, sub)
}
