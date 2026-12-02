//go:build integration

package app

import "testing"

func TestMistakesOnPostgres(t *testing.T) { mistakeSuite(t, openPostgres) }

func TestProfileOnPostgres(t *testing.T) { profileSuite(t, openPostgres) }

func TestPlanOnPostgres(t *testing.T) { planSuite(t, openPostgres) }

func TestProgressOnPostgres(t *testing.T) { progressSuite(t, openPostgres) }

func TestDashboardOnPostgres(t *testing.T) { dashboardSuite(t, openPostgres) }

func TestReportOnPostgres(t *testing.T) { reportSuite(t, openPostgres) }
