package bot

import (
	"fmt"
	"strings"

	"github.com/arxonic/stalking-blocker/internal/matcher"
	"github.com/arxonic/stalking-blocker/internal/scoring"
)

func formatBlocked(t target, res scoring.Result, saved, photos int, notes []string) string {
	var sb strings.Builder
	sb.WriteString("🚫 Заблокирован\n\n")
	writeAccount(&sb, t)
	writeReasons(&sb, res)
	writeSaved(&sb, saved, photos)
	for _, n := range notes {
		fmt.Fprintf(&sb, "%s\n", capitalize(n))
	}
	fmt.Fprintf(&sb, "\nЕсли это ошибка: /allow %d", t.ID)
	return sb.String()
}

func formatQuarantine(t target, res scoring.Result, saved, photos int, dryRun bool, notes []string) string {
	var sb strings.Builder
	if dryRun {
		sb.WriteString("🧪 Был бы заблокирован (dry_run включён)\n\n")
	} else {
		sb.WriteString("⚠️ Подозрительный аккаунт, не заблокирован\n\n")
	}
	writeAccount(&sb, t)
	writeReasons(&sb, res)
	writeSaved(&sb, saved, photos)
	for _, n := range notes {
		fmt.Fprintf(&sb, "%s\n", capitalize(n))
	}
	fmt.Fprintf(&sb, "\nЗаблокировать: /block %d\nДоверять: /allow %d", t.ID, t.ID)
	return sb.String()
}

func writeAccount(sb *strings.Builder, t target) {
	fmt.Fprintf(sb, "Имя: %s\n", t.name())
	if len(t.Usernames) > 0 {
		fmt.Fprintf(sb, "Username: @%s\n", strings.Join(t.Usernames, ", @"))
	}
	if t.Phone != "" {
		fmt.Fprintf(sb, "Телефон: +%s\n", t.Phone)
	}
	fmt.Fprintf(sb, "ID: %d\n", t.ID)
}

func writeReasons(sb *strings.Builder, res scoring.Result) {
	fmt.Fprintf(sb, "\nБаллы: %d\n", res.Score)
	for _, r := range res.Reasons {
		if r.Score != 0 {
			fmt.Fprintf(sb, "• %s +%d\n", r.Text, r.Score)
		} else {
			fmt.Fprintf(sb, "• %s\n", r.Text)
		}
	}
}

func writeSaved(sb *strings.Builder, messages, photos int) {
	fmt.Fprintf(sb, "\nСохранено сообщений: %d", messages)
	if photos > 0 {
		fmt.Fprintf(sb, ", фото профиля: %d", photos)
	}
	sb.WriteString("\n")
}

func usernamesSuffix(t target) string {
	if len(t.Usernames) == 0 {
		return ""
	}
	return " (@" + t.Usernames[0] + ")"
}

func capitalize(s string) string {
	r := []rune(s)
	if len(r) == 0 {
		return s
	}
	return strings.ToUpper(string(r[0])) + string(r[1:])
}

// ExplainName объясняет, как правила для имён оценивают строку.
// Используется командой /test и консольной командой test.
func ExplainName(hits []matcher.Hit, name string, blockThreshold, quarantineThreshold int) string {
	if len(hits) == 0 {
		return fmt.Sprintf("«%s»: правила для имён не сработали (0 баллов).", name)
	}
	var sb strings.Builder
	total := 0
	fmt.Fprintf(&sb, "«%s»:\n", name)
	for _, h := range hits {
		fmt.Fprintf(&sb, "• %s (шаблон «%s») +%d\n", h.Rule, h.Pattern, h.Score)
		total += h.Score
	}
	verdict := "сам по себе не повод"
	switch {
	case total >= blockThreshold:
		verdict = "блокировка"
	case total >= quarantineThreshold:
		verdict = "на проверку"
	}
	fmt.Fprintf(&sb, "Итого за имя: %d → %s\n(при реальном сообщении добавятся баллы за новый аккаунт и фото)", total, verdict)
	return sb.String()
}
