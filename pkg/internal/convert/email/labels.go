package email

import (
	"strings"

	"golang.org/x/text/language"

	"github.com/gotenberg/litho/pkg/internal/numfmt"
	"github.com/gotenberg/litho/pkg/models"
)

// labels are the words of the block in one language. Each label ends with
// the punctuation its language puts there.
type labels struct {
	from, to, cc, date, attachments string
	// noSubject stands for an empty subject.
	noSubject string
}

// english is the labels of a language the table lacks.
var english = labels{"From:", "To:", "Cc:", "Date:", "Attachments:", "(No subject)"}

// translations are the labels by language, and by script for Chinese.
var translations = map[string]labels{
	"en": english,
	"cs": {"Od:", "Komu:", "Kopie:", "Datum:", "Přílohy:", "(Bez předmětu)"},
	"da": {"Fra:", "Til:", "Cc:", "Dato:", "Vedhæftede filer:", "(Intet emne)"},
	"de": {"Von:", "An:", "Cc:", "Datum:", "Anhänge:", "(Kein Betreff)"},
	"es": {"De:", "Para:", "Cc:", "Fecha:", "Adjuntos:", "(Sin asunto)"},
	"fi": {"Lähettäjä:", "Vastaanottaja:", "Kopio:", "Päivämäärä:", "Liitteet:", "(Ei aihetta)"},
	"fr": {"De\u00A0:", "À\u00A0:", "Cc\u00A0:", "Date\u00A0:", "Pièces jointes\u00A0:", "(Sans objet)"},
	"it": {"Da:", "A:", "Cc:", "Data:", "Allegati:", "(Nessun oggetto)"},
	"ja": {"差出人:", "宛先:", "Cc:", "日時:", "添付ファイル:", "(件名なし)"},
	"ko": {"보낸 사람:", "받는 사람:", "참조:", "날짜:", "첨부 파일:", "(제목 없음)"},
	"nb": {"Fra:", "Til:", "Kopi:", "Dato:", "Vedlegg:", "(Uten emne)"},
	"nl": {"Van:", "Aan:", "Cc:", "Datum:", "Bijlagen:", "(Geen onderwerp)"},
	"pl": {"Od:", "Do:", "DW:", "Data:", "Załączniki:", "(Bez tematu)"},
	"pt": {"De:", "Para:", "Cc:", "Data:", "Anexos:", "(Sem assunto)"},
	"ru": {"От:", "Кому:", "Копия:", "Дата:", "Вложения:", "(Без темы)"},
	"sv": {"Från:", "Till:", "Kopia:", "Datum:", "Bilagor:", "(Inget ämne)"},
	"tr": {"Kimden:", "Kime:", "Bilgi:", "Tarih:", "Ekler:", "(Konu yok)"},
	"uk": {"Від:", "Кому:", "Копія:", "Дата:", "Вкладення:", "(Без теми)"},
	// Chinese by script, as its regions share one.
	"zh-Hans": {"发件人：", "收件人：", "抄送：", "日期：", "附件：", "(无主题)"},
	"zh-Hant": {"寄件者：", "收件者：", "副本：", "日期：", "附件：", "(無主旨)"},
}

// words returns the labels of the language of loc and that language's tag,
// the English ones for a language the table lacks.
func words(loc models.Locale) (labels, string) {
	tag, err := language.Parse(string(loc))
	if err != nil {
		return english, "en"
	}
	base, _ := tag.Base()
	key := base.String()
	switch key {
	case "zh":
		script, _ := tag.Script()
		key += "-" + script.String()
	case "no", "nn":
		key = "nb"
	}
	if l, ok := translations[key]; ok {
		return l, key
	}
	return english, "en"
}

// Byte sizes of the units a file's size is shown in.
const (
	kilobyte = 1 << 10
	megabyte = 1 << 20
)

// fileSize returns n bytes as loc writes it, in kilobytes or megabytes of
// powers of 1024, as mail applications count them.
func fileSize(n int64, loc models.Locale) string {
	code, unit, v := "0", "B", float64(n)
	switch {
	case n >= megabyte:
		code, unit, v = "0.0", "MB", v/megabyte
	case n >= kilobyte:
		unit, v = "KB", v/kilobyte
	}
	if strings.HasPrefix(string(loc), "fr-") {
		unit = strings.Replace(unit, "B", "o", 1)
	}
	f, err := numfmt.Parse(code)
	if err != nil {
		return ""
	}
	return f.WithLocale(loc).Apply(numfmt.Value{Number: v}).Text + "\u00A0" + unit
}
