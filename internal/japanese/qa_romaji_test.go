package japanese

import (
	"slices"
	"testing"
)

// The library reads "-" as ー, but RomajiReadings deletes hyphens first, so loanwords stored
// with ー (コーヒー -> こーひー) can never be found by their usual romaji.
func TestRomajiHyphenLongVowel(t *testing.T) {
	for in, want := range map[string]string{
		"ko-hi-": "こーひー", "ra-men": "らーめん", "konpyu-ta-": "こんぴゅーたー", "Ko-hi-": "こーひー",
	} {
		if got := RomajiReadings(in); !slices.Contains(got, want) {
			t.Errorf("%q: got %q, want %q among them", in, got, want)
		}
	}
}

// Traditional Hepburn writes ん as m before b, p and m: tempura, sempai, shimbun.
func TestRomajiHepburnM(t *testing.T) {
	for in, want := range map[string]string{
		"tempura": "てんぷら", "sempai": "せんぱい", "shimbun": "しんぶん", "kampai": "かんぱい",
	} {
		if got := RomajiReadings(in); !slices.Contains(got, want) {
			t.Errorf("%q: got %q, want %q among them", in, got, want)
		}
	}
}

// Learners type phrases with spaces, IME full-width letters and decomposed macrons (macOS).
func TestRomajiNotNormalised(t *testing.T) {
	for in, want := range map[string]string{
		"konnichi wa":        "こんにちは",
		"arigatou gozaimasu": "ありがとうございます",
		"ｔａｂｅｒｕ":             "たべる",
		"tōkyō":            "とうきょう",
	} {
		if got := RomajiReadings(in); !slices.Contains(got, want) {
			t.Errorf("%q: got %q, want %q among them", in, got, want)
		}
	}
}
