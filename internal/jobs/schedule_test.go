package jobs

import (
	"strings"
	"testing"
)

func TestAPanicEndsOnlyItsTask(t *testing.T) {
	if err := guarded(func() error { panic("x") }); err == nil || !strings.Contains(err.Error(), "internal error") {
		t.Errorf("%v", err)
	}
}
