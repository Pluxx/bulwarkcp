package recipes

import (
	"fmt"
	"slices"
	"strconv"

	"bulwarkcp/internal/agent/validate"
)

// Check says what is wrong with a value from the form.
func (f Field) Check(value string) error {
	if value == "" {
		if f.Required {
			return fmt.Errorf("%s is missing", f.Label)
		}
		return nil
	}
	if len(value) > 1000 || validate.EnvValue(value) != nil {
		return fmt.Errorf("%s is too long or contains control characters", f.Label)
	}
	switch f.Type {
	case "int":
		n, err := strconv.Atoi(value)
		if err != nil || strconv.Itoa(n) != value || f.Min != nil && n < *f.Min || f.Max != nil && n > *f.Max {
			return fmt.Errorf("%s must be a number%s", f.Label, f.limits())
		}
	case "bool":
		if value != "true" && value != "false" {
			return fmt.Errorf("%s must be true or false", f.Label)
		}
	case "select":
		if !slices.Contains(f.Options, value) {
			return fmt.Errorf("%s: %q is not one of the options", f.Label, value)
		}
	case "password":
		if len(value) < 8 && (!f.Optional || value != "") {
			return fmt.Errorf("%s needs at least 8 characters", f.Label)
		}
	default:
		if n := len([]rune(value)); f.Min != nil && n < *f.Min || f.Max != nil && n > *f.Max {
			return fmt.Errorf("%s: wrong length%s", f.Label, f.limits())
		}
	}
	if f.pattern != nil && !f.pattern.MatchString(value) {
		if f.Type == "bool" { // pattern "true": terms that must be accepted
			return fmt.Errorf("%s: this must be accepted", f.Label)
		}
		return fmt.Errorf("%s has a wrong format", f.Label)
	}
	return nil
}

func (f Field) limits() string {
	switch {
	case f.Min != nil && f.Max != nil:
		return fmt.Sprintf(", between %d and %d", *f.Min, *f.Max)
	case f.Min != nil:
		return fmt.Sprintf(", at least %d", *f.Min)
	case f.Max != nil:
		return fmt.Sprintf(", at most %d", *f.Max)
	}
	return ""
}
