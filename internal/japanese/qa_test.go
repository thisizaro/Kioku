package japanese

import (
	"slices"
	"testing"
)

// Exact outputs, so extra candidates and each table entry are pinned.
func TestRomajiReadingsExact(t *testing.T) {
	for _, c := range []struct {
		in   string
		want []string
	}{
		{"chīzu", []string{"ちいず", "ちーず"}},
		{"kūki", []string{"くうき", "くーき"}},
		{"tôkyô", []string{"とうきょう", "とうきょお", "とうきょー", "とおきょう", "とおきょお", "とおきょー", "とーきょう", "とーきょお", "とーきょー"}},
		{"  Taberu\t", []string{"たべる"}},
		{"kawaii", []string{"かわいい"}},
		{"kawa", []string{"かわ", "かは"}},
		{"wawa", []string{"わわ", "わは"}},
		{"n", []string{"ん"}},
		{"e", []string{"え"}},
		{"kan'i", []string{"かんい"}},
		{"o-sake", []string{"おさけ", "おーさけ"}},
		{"-", nil}, {"'", nil}, {"taberu🍣", nil}, {"ta be ru", []string{"たべる"}},
	} {
		want := slices.Clone(c.want)
		slices.Sort(want)
		if got := RomajiReadings(c.in); !slices.Equal(got, want) {
			t.Errorf("%q: got %q, want %q", c.in, got, c.want)
		}
	}
}

func TestNormalizeSurfaceEdges(t *testing.T) {
	for in, want := range map[string]string{
		"[探す]": "探す", "［探す］": "探す", "【探す】": "探す", "〈探す〉": "探す", "《探す》": "探す",
		"探す・": "探す", "探す…": "探す", "探す~": "探す", "ね〜": "ね", "ちょっと～": "ちょっと",
		"ん": "ん", "「ん」": "ん", "っ": "っ", "ー": "ー", "〜さん": "〜さん", "すご〜い": "すご〜い",
		"ﾊﾟﾝ": "パン", "が": "が", "ヶ月": "ヶ月", "探す😊": "探す😊", "😊": "😊",
		"・": "", "…": "", "　": "", "探す ": "探す",
	} {
		if got := NormalizeSurface(in); got != want {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
	}
}
