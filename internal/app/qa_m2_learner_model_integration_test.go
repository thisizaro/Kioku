//go:build integration

package app

import "testing"

func TestQAM2LearnerModelOnPostgres(t *testing.T) { qaM2Suite(t, openPostgres) }
