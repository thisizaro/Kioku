package domain

import (
	"errors"
	"fmt"
	"testing"
)

func TestKiokuErrorSurvivesWrapping(t *testing.T) {
	err := fmt.Errorf("save: %w", &KiokuError{Field: "word", Message: "must be 1 to 40 characters"})
	var k *KiokuError
	if !errors.As(err, &k) || k.Error() != "word: must be 1 to 40 characters" {
		t.Errorf("got %v", err)
	}
	if got := (&KiokuError{Message: "try again"}).Error(); got != "try again" {
		t.Errorf("without field: %q", got)
	}
}
