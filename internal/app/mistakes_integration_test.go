//go:build integration

package app

import "testing"

func TestMistakesOnPostgres(t *testing.T) { mistakeSuite(t, openPostgres) }

func TestProfileOnPostgres(t *testing.T) { profileSuite(t, openPostgres) }
