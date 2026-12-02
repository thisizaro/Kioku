//go:build integration

package app

import "testing"

func TestQAM3PlanProgressOnPostgres(t *testing.T) { qaM3Suite(t, openPostgres) }
