package matcher

import "testing"

var testRules = []Rule{
	{
		Name:     "корень «хард»",
		Patterns: []string{"хард"},
		Exceptions: []string{
			"рихард", "герхард", "бернхард", "эберхард", "леонхард", "райнхард",
			"richard", "gerhard", "bernhard", "eberhard", "leonhard", "reinhard",
		},
		Score: 80,
	},
	{
		Name:     "имя Илья",
		Patterns: []string{"илья", "илюх", "илюш"},
		Score:    15,
	},
}

func TestHardRoot(t *testing.T) {
	m, err := New(testRules)
	if err != nil {
		t.Fatal(err)
	}
	match := []string{
		// Уже встречавшиеся имена.
		"Хардюшоночек",
		"Илья Хард",
		"Илюха хард",
		// Регистр, повторы, разделители, невидимые символы, эмодзи.
		"ХАРД",
		"Хаааррррд",
		"Х.а.р.д",
		"Х а р д",
		"х_а-р/д",
		"Ха​рд",
		"Х🖤а🖤р🖤д",
		// Латинские двойники и смешанные алфавиты.
		"Xapд",
		"Хaрд",
		"Хaрd",
		// Транслит и leet.
		"Hard",
		"HARD",
		"Xard",
		"Khard",
		"H4rd",
		"h@rd",
		"ilya_hard",
		"boss_hard",
		// «Красивые» шрифты.
		"𝐇𝐚𝐫𝐝",
		"𝓗𝓪𝓻𝓭",
		"Ｈａｒｄ",
		"ʜᴀʀᴅ",
		"Ⓗⓐⓡⓓ",
		// Исключение не спасает, если корень есть отдельно.
		"Richard Hard",
		"Рихард Хардов",
	}
	for _, name := range match {
		if !hasRule(m.Match(name), "корень «хард»") {
			t.Errorf("%q: ожидалось совпадение", name)
		}
	}

	noMatch := []string{
		"Иван", "Мария Харитонова", "Ричард", "Richard", "Рихард", "Gerhard",
		"Леонхард Эйлер", "Чардынцев", "Шардаков", "Эдуард", "Леонард", "Bernhard",
	}
	for _, name := range noMatch {
		if hasRule(m.Match(name), "корень «хард»") {
			t.Errorf("%q: ложное срабатывание", name)
		}
	}
}

func TestIlya(t *testing.T) {
	m, err := New(testRules)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"Илья", "Илюха", "Илюша", "Ilya", "Ilyukha", "Ilyusha", "ИЛЬЯ"} {
		if !hasRule(m.Match(name), "имя Илья") {
			t.Errorf("%q: ожидалось совпадение", name)
		}
	}
	for _, name := range []string{"Иван", "Лиля", "Ульяна"} {
		if hasRule(m.Match(name), "имя Илья") {
			t.Errorf("%q: ложное срабатывание", name)
		}
	}
}

func TestEachRuleOnce(t *testing.T) {
	m, err := New(testRules)
	if err != nil {
		t.Fatal(err)
	}
	hits := m.Match("Илья", "Хард", "ilya_hard")
	if len(hits) != 2 {
		t.Fatalf("ожидалось 2 правила, получено %d: %+v", len(hits), hits)
	}
	if got := hits[0].Score + hits[1].Score; got != 95 {
		t.Errorf("сумма баллов %d, ожидалось 95", got)
	}
}

func TestNewValidates(t *testing.T) {
	if _, err := New(nil); err == nil {
		t.Error("пустой список правил должен быть ошибкой")
	}
	if _, err := New([]Rule{{Name: "x"}}); err == nil {
		t.Error("правило без шаблонов должно быть ошибкой")
	}
	if _, err := New([]Rule{{Name: "x", Patterns: []string{"!!!"}}}); err == nil {
		t.Error("шаблон без букв должен быть ошибкой")
	}
}

func hasRule(hits []Hit, rule string) bool {
	for _, h := range hits {
		if h.Rule == rule {
			return true
		}
	}
	return false
}
