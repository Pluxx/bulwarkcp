package jobs

import (
	"strconv"
	"strings"
)

// AlertTopic is the kind of an alert with the name of its object, taken from the key. So alerts from before a change lead to the
// right page, too.
type AlertTopic struct{ Kind, Object string }

func TopicOfAlert(key string) AlertTopic {
	kind, object, _ := strings.Cut(key, ":")
	return AlertTopic{Kind: kind, Object: object}
}

// ID is the object as a number, or 0.
func (t AlertTopic) ID() int64 {
	id, err := strconv.ParseInt(t.Object, 10, 64)
	if err != nil || id < 0 {
		return 0
	}
	return id
}
