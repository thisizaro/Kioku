// Package japanese normalises Japanese words so that variants of one word share one key, and
// turns romaji into hiragana for search.
package japanese

import (
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/gojp/kana"
	"golang.org/x/text/unicode/norm"
)

const (
	openers = "「『\"'(（[［【〈《“‘〝〔«"
	closers = "」』\"')）]］】〉》”’〟〞〕»"
	// Punctuation that ends a phrase but is not part of the word.
	trailing = "。、．，！？!?.,・…~〜"
)

// NormalizeSurface returns the key a written word is stored under: 「探す。」 and 探す give the
// same key. Full-width letters become ASCII and Latin letters lower case. Applying it twice
// gives the same result as applying it once.
func NormalizeSurface(s string) string {
	for {
		next := strings.ToLower(norm.NFKC.String(dropInvisible(s)))
		next = strings.TrimFunc(next, unicode.IsSpace)
		next = strings.TrimLeftFunc(next, func(r rune) bool { return unicode.IsSpace(r) || strings.ContainsRune(openers, r) })
		next = strings.TrimRightFunc(next, func(r rune) bool {
			return unicode.IsSpace(r) || strings.ContainsRune(closers+trailing, r)
		})
		if next == s { // every round that changes something removes runes, so this ends
			return s
		}
		s = next
	}
}

// dropInvisible removes format characters such as a byte order mark or a zero-width space,
// which keyboards and copy and paste add without the learner seeing them.
func dropInvisible(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.Is(unicode.Cf, r) {
			return -1
		}
		return r
	}, s)
}

// NormalizeReading returns a reading in hiragana, so タベル and たべる match, with the same
// trimming as NormalizeSurface. Kanji and the long vowel mark are kept.
func NormalizeReading(r string) string {
	return KatakanaToHiragana(NormalizeSurface(r))
}

// KatakanaToHiragana maps ァ (U+30A1) to ヶ (U+30F6) down by 0x60 and leaves the rest alone.
func KatakanaToHiragana(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= 0x30A1 && r <= 0x30F6 {
			return r - 0x60
		}
		return r
	}, s)
}

var (
	romaji      = regexp.MustCompile(`^[a-zāīūēōô'-]+$`)
	doubledN    = regexp.MustCompile(`nn([aiueoy])`)
	hepburnM    = regexp.MustCompile(`m([bp])`)
	hiraganaOut = regexp.MustCompile(`^[\p{Hiragana}ー]+$`)
	// Each long vowel can be written several ways; ō is とう in 東京 but おお in 大きい.
	// A macron is a plain long vowel in native words and ー in loanwords: chīzu is チーズ.
	longVowels = map[rune][]string{
		'ā': {"aa", "a-"}, 'ī': {"ii", "i-"}, 'ū': {"uu", "u-"},
		'ē': {"ee", "ei", "e-"}, 'ō': {"ou", "oo", "o-"}, 'ô': {"ou", "oo", "o-"},
	}
	hasLetter = regexp.MustCompile(`[a-zāīūēōô]`)
)

// maxReadings bounds the spellings tried for one query.
const maxReadings = 12

// RomajiReadings returns the hiragana readings a romaji word or phrase may stand for: "taberu"
// gives たべる, "konnichi wa" gives こんにちわ and こんにちは, "ko-hi-" gives こーひー. Anything
// that is not romaji, such as an English phrase, gives no reading.
func RomajiReadings(q string) []string {
	q = strings.ToLower(norm.NFKC.String(q))
	q = strings.Join(strings.Fields(q), "")
	if !romaji.MatchString(q) || !hasLetter.MatchString(q) {
		return nil
	}
	// A typed hyphen is ー in a loanword (ra-men) or only a separator (o-sake): try both.
	typed := []string{q}
	if strings.Contains(q, "-") {
		typed = append(typed, strings.ReplaceAll(q, "-", ""))
	}
	var out []string
	for _, spelling := range slices.Concat(spellings(typed[0]), spellings(typed[len(typed)-1])) {
		// The library reads "nn" as ん, so "onna" would lose its な. A third n restores it.
		s := doubledN.ReplaceAllString(spelling, "nnn$1")
		s = strings.ReplaceAll(s, "n'", "nn")   // shin'you: ん then よう
		s = hepburnM.ReplaceAllString(s, "n$1") // shimbun: ん before b and p
		s = strings.ReplaceAll(s, "tch", "cch") // matcha: っちゃ
		h := kana.RomajiToHiragana(s)           // reads "-" as ー
		if !hiraganaOut.MatchString(h) {
			continue // letters left over: English, not romaji
		}
		out = append(out, h)
		// The topic particle は is read "wa", as in konnichiwa.
		if strings.HasSuffix(h, "わ") {
			out = append(out, strings.TrimSuffix(h, "わ")+"は")
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// spellings expands each long vowel mark into its possible plain spellings.
func spellings(q string) []string {
	out := []string{""}
	for _, r := range q {
		forms, long := longVowels[r]
		if !long {
			forms = []string{string(r)}
		}
		var next []string
		for _, prefix := range out {
			for _, f := range forms {
				if len(next) < maxReadings {
					next = append(next, prefix+f)
				}
			}
		}
		out = next
	}
	return out
}
