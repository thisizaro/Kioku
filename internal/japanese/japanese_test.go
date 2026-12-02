package japanese

import (
	"slices"
	"testing"
)

func TestNormalizeSurface(t *testing.T) {
	for in, want := range map[string]string{
		"探す":       "探す",
		"「探す。」":    "探す",
		"「探す」。":    "探す",
		"( 探す )":   "探す",
		"『「探す」』！？": "探す",
		"　探す　":     "探す",
		"探す、":      "探す",
		"ＡＮＩＭＥ":    "anime",
		"Anime!":   "anime",
		"ｺｰﾋｰ":     "コーヒー",
		"コーヒー":     "コーヒー",
		"お母さん":     "お母さん",
		"一つ、二つ":    "一つ、二つ",
		"":         "",
		"「」":       "",
		"「 「探す」 」": "探す",
		"。、！":      "",
		"がくせい":    "がくせい",
	} {
		got := NormalizeSurface(in)
		if got != want {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
		if again := NormalizeSurface(got); again != got {
			t.Errorf("%q: not stable, %q then %q", in, got, again)
		}
	}
}

func TestNormalizeReading(t *testing.T) {
	for in, want := range map[string]string{
		"タベル": "たべる", " たべる ": "たべる", "ｺｰﾋｰ": "こーひー", "ヴァイオリン": "ゔぁいおりん",
		"食べる": "食べる", "ヶ": "ゖ", "ァ": "ぁ", "": "",
	} {
		if got := NormalizeReading(in); got != want {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
	}
}

func TestRomajiReadings(t *testing.T) {
	for in, want := range map[string]string{
		"taberu": "たべる", "Taberu": "たべる", "TABERU": "たべる", "onna": "おんな", "konnyaku": "こんにゃく",
		"tōkyō": "とうきょう", "toukyou": "とうきょう", "kitte": "きって", "zasshi": "ざっし", "matcha": "まっちゃ",
		"shin'you": "しんよう", "shinbun": "しんぶん", "hon": "ほん", "ryokou": "りょこう", "sanpo": "さんぽ",
		"okāsan": "おかあさん", "onēsan": "おねえさん", "fuyu": "ふゆ", "konna": "こんな", "anna": "あんな", "minna": "みんな",
	} {
		if got := RomajiReadings(in); !slices.Contains(got, want) {
			t.Errorf("%q: got %q, want %q among them", in, got, want)
		}
	}
	if got := RomajiReadings("konnichiwa"); !slices.Contains(got, "こんにちは") {
		t.Errorf("konnichiwa: %q", got)
	}
	if got := RomajiReadings("konbanwa"); !slices.Contains(got, "こんばんは") {
		t.Errorf("konbanwa: %q", got)
	}
	// English and leftovers are not Japanese readings, so they must not be searched as such.
	for _, in := range []string{"look for", "search", "xyz", "", "%", "食べる"} {
		if got := RomajiReadings(in); len(got) != 0 {
			t.Errorf("%q: got %q, want none", in, got)
		}
	}
}

func FuzzNormalizeSurfaceIsStable(f *testing.F) {
	for _, s := range []string{"「探す」。", "( 探す )", "ﾞ", "İ", "ﷺ"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		once := NormalizeSurface(s)
		if twice := NormalizeSurface(once); twice != once {
			t.Errorf("%q: %q then %q", s, once, twice)
		}
	})
}
