//go:build integration

package app

import "testing"

func TestMistakesOnPostgres(t *testing.T) { mistakeSuite(t, openPostgres) }
