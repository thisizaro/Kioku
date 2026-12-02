package japanese

import "testing"

// AC-3.2: a quoted word is the same word. Claude and phone keyboards produce curly quotes.
func TestSurfaceQuotes(t *testing.T) {
	for _, in := range []string{"“探す”", "‘探す’", "〝探す〟", "〔探す〕", "«探す»", "\xef\xbb\xbf探す", "探す\u200b"} {
		if got := NormalizeSurface(in); got != "探す" {
			t.Errorf("%q: got %q, want 探す", in, got)
		}
	}
}
