package config

import "testing"

// The connector URL is PublicBaseURL + "/mcp/u/" + token. A fragment, an empty query or
// a trailing "?" would move the token out of the path, so the printed URL would not work.
func TestQA_PublicBaseURLRejectsFragmentAndBareQuery(t *testing.T) {
	for _, v := range []string{"https://kioku.example#x", "https://kioku.example?", "https://kioku.example/#", "https://kioku.example//"} {
		c, err := Load(func(k string) string { return map[string]string{"PUBLIC_BASE_URL": v}[k] })
		if err == nil {
			t.Errorf("%q accepted as %q; connector URL would be %q", v, c.PublicBaseURL, c.PublicBaseURL+"/mcp/u/TOKEN")
		}
	}
}
