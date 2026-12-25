package server

import (
	"errors"
	"testing"
)

func TestNumbersAreGivenOnce(t *testing.T) {
	free := func(int) (bool, error) { return false, nil }
	for _, c := range []struct {
		of   userNumbers
		last string
		want int // 0: refused
	}{
		{stackNumbers, "", 70000}, {stackNumbers, "70000\n", 70001}, {stackNumbers, "80000", 80001}, {stackNumbers, "99999", 0},
		{siteNumbers, "", 20000}, {siteNumbers, "20000\n", 20001}, {siteNumbers, "59999", 0},
		{siteNumbers, "x", 0}, {siteNumbers, "1000", 0}, {siteNumbers, "-1", 0}, {siteNumbers, "20000 20001", 0},
	} {
		if got, err := c.of.next(c.last, 0, free); got != c.want || (err == nil) != (c.want > 0) {
			t.Errorf("%s after %q: %d %v", c.of.kind, c.last, got, err)
		}
	}
	if got, _ := siteNumbers.next("20000", 0, func(id int) (bool, error) { return id < 20005, nil }); got != 20005 {
		t.Errorf("a number in use was given out: %d", got)
	}
	if got, err := siteNumbers.next("", 0, func(int) (bool, error) { return false, errors.New("no answer") }); err == nil {
		t.Errorf("%d was given out without knowing whether it is free", got)
	}
}

func TestCounterBehindTheUsers(t *testing.T) {
	free := func(int) (bool, error) { return false, nil }
	for _, c := range []struct {
		last  string
		known int
		want  int // 0: refused
	}{
		{"", 20000, 0}, {"\n", 20007, 0}, {"20006", 20007, 0}, {"20007", 20007, 20008}, {"20009", 20007, 20010}, {"", 0, 20000},
	} {
		if got, err := siteNumbers.next(c.last, c.known, free); got != c.want || (err == nil) != (c.want > 0) {
			t.Errorf("%q with %d in use: %d %v", c.last, c.known, got, err)
		}
	}
}

func TestHighestNumberIsOfTheSameKind(t *testing.T) {
	all := []tenant{{name: "s_old", uid: 1005}, {name: "s_a", uid: 20003}, {name: "c_old", stack: true, uid: 20009}, {name: "c_a", stack: true, uid: 70001}}
	if sites, stacks := siteNumbers.highestOf(all), stackNumbers.highestOf(all); sites != 20003 || stacks != 70001 {
		t.Errorf("sites %d, stacks %d", sites, stacks)
	}
}
