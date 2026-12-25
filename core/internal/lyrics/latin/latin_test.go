package latin

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestLines(t *testing.T) {
	for _, c := range []struct {
		name     string
		in, want []string
	}{
		{"Latin lyrics have no reading", []string{"Hello there", "", "♪", "Déjà vu"}, nil},
		{"Russian", []string{"Я тебя люблю", "Ещё, объявление", "ok"}, []string{"Ya tebya lyublyu", "Yeshchyo, obyavleniye", ""}},
		{"Ukrainian by its letters, for the whole song", []string{"Ти є", "Гори"}, []string{"Ty ye", "Hory"}},
		{"an apostrophe inside a Cyrillic word is part of it", []string{"п'ять м’яч", "'мама'"}, []string{"pyat myach", "'mama'"}},
		{"Serbian", []string{"Ђурђевдан је", "Љубав"}, []string{"Đurđevdan je", "Ljubav"}},
		{"Bulgarian", []string{"Българка", "щастие"}, []string{"Balgarka", "shtastie"}},
		{"a Cyrillic alphabet that isn't known is left out", []string{"Қазақстан", "мама"}, nil},
		{"Greek", []string{"Καλημέρα ουρανέ", "Μπαίνω αύριο, ευχαριστώ", "γγ άγγελος"}, []string{"Kalimera ourane", "Baino avrio, efcharisto", "ng angelos"}},
		{"Korean follows the sound changes", []string{
			"안녕하세요 사랑해", "좋아 많이 같이", "합니다 신라 설날", "먹어요 축하 정리", "읽어 없어 oh!",
		}, []string{
			"annyeonghaseyo saranghae", "joa mani gachi", "hamnida silla seollal", "meogeoyo chuka jeongni", "ilgeo eopseo oh!",
		}},
		{"Chinese, with words that read a character differently", []string{"我爱你，中国", "长长的音乐 baby", "银行重新"},
			[]string{"wǒ ài nǐ, zhōng guó", "cháng cháng de yīn yuè baby", "yín háng chóng xīn"}},
		{"Japanese needs a dictionary, so none of it, kanji lines included", []string{"君の名は", "世界"}, nil},
		{"one kana in a Chinese song only takes its own line", []string{"我们の故事", "我们的故事我们的故事我们的故事我们的故事"}, []string{"", "wǒ men de gù shì wǒ men de gù shì wǒ men de gù shì wǒ men de gù shì"}},
		{"Cantonese isn't read as Mandarin", []string{"我哋唔係", "喺度"}, nil},
		{"scripts without vowels or word breaks are left out", []string{"أنا أحبك", "שלום", "สวัสดี", "नमस्ते"}, nil},
		{"a line with a script that isn't read has none", []string{"Привет שלום", "Привет"}, []string{"", "Privet"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			assert.Equal(t, c.want, Lines(c.in))
		})
	}
}
