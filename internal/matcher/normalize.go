package matcher

import (
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// Имя сравнивается с шаблоном в двух представлениях («скелетах»), совпадение
// в любом из них считается совпадением:
//
//   - visual: латинские и прочие буквы-двойники заменяются кириллическими
//     ("Xapд" с латинскими x, a, p превращается в "хард");
//   - translit: всё переводится в латиницу и учитывается leet
//     ("Илья Хард", "ilya_hard", "H4rd", "Khard" дают "...hard").
//
// В обоих представлениях убираются пробелы, знаки, эмодзи и невидимые
// символы, а повторы схлопываются ("Х.а.а.р-д" то же, что "хард").

// confusables сводит буквы, которые NFKC не трогает (греческие, капитель,
// редкая кириллица), к похожим латинским. Регистр важен для visual-скелета.
var confusables = map[rune]rune{
	// Греческие.
	'Α': 'A', 'α': 'a', 'Β': 'B', 'Ε': 'E', 'ε': 'e', 'Η': 'H', 'Ι': 'I', 'ι': 'i',
	'Κ': 'K', 'κ': 'k', 'Μ': 'M', 'Ν': 'N', 'Ο': 'O', 'ο': 'o', 'Ρ': 'P', 'ρ': 'p',
	'Τ': 'T', 'τ': 't', 'Υ': 'Y', 'υ': 'u', 'Χ': 'X', 'χ': 'x', 'Ζ': 'Z',
	// Капитель.
	'ᴀ': 'a', 'ʙ': 'b', 'ᴄ': 'c', 'ᴅ': 'd', 'ᴇ': 'e', 'ғ': 'f', 'ɢ': 'g', 'ʜ': 'h',
	'ɪ': 'i', 'ᴊ': 'j', 'ᴋ': 'k', 'ʟ': 'l', 'ᴍ': 'm', 'ɴ': 'n', 'ᴏ': 'o', 'ᴘ': 'p',
	'ʀ': 'r', 'ꜱ': 's', 'ᴛ': 't', 'ᴜ': 'u', 'ᴠ': 'v', 'ᴡ': 'w', 'ʏ': 'y', 'ᴢ': 'z',
	// Прочее.
	'ɑ': 'a', 'ı': 'i', 'һ': 'h', 'Һ': 'H', 'ԁ': 'd', 'ԛ': 'q', 'ԝ': 'w',
}

// latinToCyrillic — латинские буквы и символы, которые выглядят как кириллические.
var latinToCyrillic = map[rune]rune{
	'A': 'а', 'a': 'а', 'B': 'в', 'C': 'с', 'c': 'с', 'E': 'е', 'e': 'е',
	'H': 'н', 'K': 'к', 'k': 'к', 'M': 'м', 'O': 'о', 'o': 'о', 'P': 'р',
	'p': 'р', 'T': 'т', 'X': 'х', 'x': 'х', 'Y': 'у', 'y': 'у',
	'0': 'о', '3': 'з', '6': 'б', '@': 'а',
}

// cyrillicToLatin — транслитерация. Ни одна буква, кроме «х», не даёт "h",
// иначе «Чардынцев» или «Шард» совпадали бы с "hard".
var cyrillicToLatin = map[rune]string{
	'а': "a", 'б': "b", 'в': "v", 'г': "g", 'д': "d", 'е': "e", 'ж': "z", 'з': "z",
	'и': "i", 'й': "i", 'к': "k", 'л': "l", 'м': "m", 'н': "n", 'о': "o", 'п': "p",
	'р': "r", 'с': "s", 'т': "t", 'у': "u", 'ф': "f", 'х': "h", 'ц': "ts", 'ч': "c",
	'ш': "s", 'щ': "s", 'ъ': "", 'ы': "y", 'ь': "", 'э': "e", 'ю': "yu", 'я': "ya",
	'і': "i", 'ї': "i", 'є': "e", 'ґ': "g", 'ў': "u",
}

// leet — цифры и символы вместо латинских букв.
var leet = map[rune]rune{
	'4': 'a', '@': 'a', '0': 'o', '1': 'i', '3': 'e', '$': 's',
}

// prepare приводит строку к канонической форме: NFKC (раскрывает «жирные»,
// «курсивные», полноширинные и обведённые буквы), замена двойников,
// удаление диакритики.
func prepare(s string) []rune {
	s = norm.NFKC.String(s)
	mapped := strings.Map(func(r rune) rune {
		if c, ok := confusables[r]; ok {
			return c
		}
		return r
	}, s)
	out := make([]rune, 0, len(mapped))
	for _, r := range norm.NFD.String(mapped) {
		if unicode.Is(unicode.Mn, r) {
			continue
		}
		out = append(out, r)
	}
	return out
}

// visualSkeleton: всё, что выглядит как кириллица, становится кириллицей.
func visualSkeleton(s string) string {
	var b strings.Builder
	for _, r := range prepare(s) {
		if c, ok := latinToCyrillic[r]; ok {
			r = c
		}
		r = unicode.ToLower(r)
		if unicode.IsLetter(r) {
			b.WriteRune(r)
		}
	}
	return collapse(b.String())
}

// translitSkeleton: всё переводится в латиницу.
func translitSkeleton(s string) string {
	var b strings.Builder
	for _, r := range prepare(s) {
		r = unicode.ToLower(r)
		if c, ok := leet[r]; ok {
			b.WriteRune(c)
			continue
		}
		if t, ok := cyrillicToLatin[r]; ok {
			b.WriteString(t)
			continue
		}
		if unicode.IsLetter(r) {
			b.WriteRune(r)
		}
	}
	out := b.String()
	// «Х» в латинице пишут как h, x или kh.
	out = strings.ReplaceAll(out, "kh", "h")
	out = strings.ReplaceAll(out, "x", "h")
	return collapse(out)
}

// needsTranslit сообщает, есть ли в строке что-то кроме кириллицы:
// латиница, цифры, leet-символы. Чисто кириллическое имя точно проверяется
// visual-скелетом, а транслит только добавил бы ложные совпадения
// («Лиля» → "lilya" содержит "ilya").
func needsTranslit(s string) bool {
	for _, r := range prepare(s) {
		if _, ok := leet[r]; ok {
			return true
		}
		if unicode.IsLetter(r) && !unicode.Is(unicode.Cyrillic, r) {
			return true
		}
	}
	return false
}

// collapse схлопывает подряд идущие одинаковые буквы: "хаaaррд" → "хард".
func collapse(s string) string {
	var b strings.Builder
	var prev rune = -1
	for _, r := range s {
		if r == prev {
			continue
		}
		b.WriteRune(r)
		prev = r
	}
	return b.String()
}
