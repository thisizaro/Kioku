//go:build integration

package app

import "testing"

func TestM3Fix_EndOnAutoClosedLessonDropsMistakesAndNotesOnPostgres(t *testing.T) {
	defectAutoClosedIsNotARetry(t, openPostgres)
}

func TestM3Fix_RetryAfterPlanReplacementCompletesNewWeek1OnPostgres(t *testing.T) {
	defectRetryAfterPlanReplacement(t, openPostgres(t))
}

func TestM3Fix_StartDateYearZeroIsNotAFieldErrorOnPostgres(t *testing.T) {
	defectStartDateYearZero(t, openPostgres(t))
}
