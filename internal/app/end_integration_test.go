//go:build integration

package app

import "testing"

func TestEndLessonOnPostgres(t *testing.T) {
	endSuite(t, openPostgres)
}
