package japanese

import "testing"

// NormalizeSurface stops after 8 rounds and each round peels one "punctuation, space" layer,
// so 9 or more layers leave a mark behind and a second call changes the key again.
func TestSurfaceRoundCap(t *testing.T) {
	for in, want := range map[string]string{
		"探す ! ! ! ! ! ! ! ! !": "探す",
		"探す 。 。 。 。 。 。 。 。 。": "探す",
		"( ( ( ( ( ( ( ( ( 探す": "探す",
		"! ! ! ! ! ! ! ! !":    "",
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
