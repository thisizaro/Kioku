//go:build integration

package app

import "testing"

func TestProbeWordsOnPostgres(t *testing.T) {
	wordsProbeSuite(t, openPostgres)
}
