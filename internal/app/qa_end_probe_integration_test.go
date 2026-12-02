//go:build integration

package app

import "testing"

func TestProbe_EndOnPostgres(t *testing.T) {
	endProbeSuite(t, openPostgres)
}
