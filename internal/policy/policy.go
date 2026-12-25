// Package policy decides what an AI agent may do. Whatever a policy doesn't allow is denied.
package policy

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"path"
	"slices"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

type Tier string

const (
	Observe     Tier = "observe"
	Reversible  Tier = "reversible"
	Change      Tier = "change"
	Destructive Tier = "destructive"
)

type Verdict int

const (
	Deny Verdict = iota
	Ask          // a person decides
	Run
)

// approvalMinutes is how long a proposal waits for a person, unless the policy says otherwise.
const approvalMinutes = 60

// Rule says which tools of a tier may be used, and whether each use needs a person.
type Rule struct {
	Tools    []string // names, or patterns such as get_*
	Approval string   // required, none, or empty for the default of the tier
}

// UnmarshalYAML accepts "*", a list of tools, or a mapping with tools and approval.
func (r *Rule) UnmarshalYAML(n *yaml.Node) error {
	switch n.Kind {
	case yaml.ScalarNode:
		if n.Value != "*" {
			return errors.New(`use "*", a list of tools, or tools and approval`)
		}
		r.Tools = []string{"*"}
		return nil
	case yaml.SequenceNode:
		return n.Decode(&r.Tools)
	case yaml.MappingNode:
		return r.fromMapping(n)
	}
	return errors.New(`use "*", a list of tools, or tools and approval`)
}

func (r *Rule) fromMapping(n *yaml.Node) error {
	for i := 0; i+1 < len(n.Content); i += 2 {
		key, value := n.Content[i].Value, n.Content[i+1]
		switch key {
		case "tools":
			var tools Rule
			if value.Kind == yaml.MappingNode {
				return errors.New(`tools: use "*" or a list`)
			}
			if err := tools.UnmarshalYAML(value); err != nil {
				return err
			}
			r.Tools = tools.Tools
		case "approval":
			if value.Value != "required" && value.Value != "none" {
				return errors.New("approval: use required or none")
			}
			r.Approval = value.Value
		default:
			return fmt.Errorf("unknown entry %q", key)
		}
	}
	return nil
}

type Budget struct {
	CallsPerMinute int64 `yaml:"calls_per_minute"`
	CallsPerDay    int64 `yaml:"calls_per_day"`
	ChangesPerHour int64 `yaml:"changes_per_hour"` // proposals count too
}

// Policy is what an owner writes for one agent.
type Policy struct {
	Sites        []string      `yaml:"sites"`
	Allow        map[Tier]Rule `yaml:"allow"`
	Deny         []string      `yaml:"deny"`
	Budget       Budget        `yaml:"budget"`
	TokenMinutes int           `yaml:"token_minutes"`
	// ApprovalMinutes is how long a proposal waits. What it is based on is checked again at the approval.
	ApprovalMinutes int       `yaml:"approval_minutes"`
	Files           bool      `yaml:"files"` // may read files of its sites, except those that usually hold secrets
	Expires         time.Time `yaml:"expires"`
}

// Assistant is the fixed policy of the panel's own assistant: it looks around freely and asks for everything else.
var Assistant = Policy{Sites: []string{"*"}, ApprovalMinutes: approvalMinutes, Allow: map[Tier]Rule{
	Observe: {Tools: []string{"*"}}, Reversible: {Tools: []string{"*"}, Approval: "required"},
	Change: {Tools: []string{"*"}, Approval: "required"}, Destructive: {Tools: []string{"*"}, Approval: "required"},
}}

// Parse reads and checks a policy. Changes need approval unless the policy says otherwise; destructive tools always do.
func Parse(text string) (Policy, error) {
	p := Policy{Budget: Budget{CallsPerMinute: 30, CallsPerDay: 2000, ChangesPerHour: 10}, TokenMinutes: 60, ApprovalMinutes: approvalMinutes}
	d := yaml.NewDecoder(strings.NewReader(text))
	d.KnownFields(true)
	if err := d.Decode(&p); err != nil && !errors.Is(err, io.EOF) {
		return Policy{}, err
	}
	return p, p.check()
}

// WithoutSite returns the text of a policy without a site. Comments stay.
func WithoutSite(text, site string) (string, error) {
	p, err := Parse(text)
	if err != nil {
		return "", err
	}
	if !slices.Contains(p.Sites, site) {
		return text, nil
	}
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(text), &doc); err != nil {
		return "", err
	}
	fields := doc.Content[0].Content
	for i := 0; i+1 < len(fields); i += 2 {
		if fields[i].Value == "sites" {
			fields[i+1].Content = slices.DeleteFunc(fields[i+1].Content, func(n *yaml.Node) bool { return n.Value == site })
		}
	}
	out, err := yaml.Marshal(&doc)
	if err != nil {
		return "", err
	}
	if p, err = Parse(string(out)); err != nil {
		return "", err
	}
	if slices.Contains(p.Sites, site) { // written in an unusual way, such as through an anchor
		return "", fmt.Errorf("the site %q could not be removed", site)
	}
	return string(out), nil
}

func (p Policy) check() error {
	for tier := range p.Allow {
		if !slices.Contains([]Tier{Observe, Reversible, Change, Destructive}, tier) {
			return fmt.Errorf("allow: %q is not a tier", tier)
		}
	}
	if p.Allow[Observe].Approval == "required" {
		return errors.New("observe: tools that only look never ask for approval; list the ones to allow, or leave observe out")
	}
	if p.Allow[Destructive].Approval == "none" {
		return errors.New("destructive tools always need approval")
	}
	for _, limit := range []struct {
		name       string
		value, max int64
	}{{"calls_per_minute", p.Budget.CallsPerMinute, 600}, {"calls_per_day", p.Budget.CallsPerDay, 100000}, {"changes_per_hour", p.Budget.ChangesPerHour, 200}} {
		if limit.value < 0 || limit.value > limit.max {
			return fmt.Errorf("%s: use 0 to %d", limit.name, limit.max)
		}
	}
	if p.TokenMinutes < 5 || p.TokenMinutes > 43200 {
		return errors.New("token_minutes: use 5 to 43200")
	}
	if p.ApprovalMinutes < 5 || p.ApprovalMinutes > 1440 {
		return errors.New("approval_minutes: use 5 to 1440")
	}
	patterns := slices.Clone(p.Deny)
	for _, r := range p.Allow {
		patterns = append(patterns, r.Tools...)
	}
	for _, pattern := range patterns {
		if _, err := path.Match(pattern, ""); err != nil || pattern == "" {
			return fmt.Errorf("%q is not a tool or pattern", pattern)
		}
	}
	return nil
}

func matches(patterns []string, tool string) bool {
	return slices.ContainsFunc(patterns, func(p string) bool {
		ok, err := path.Match(p, tool)
		return ok && err == nil
	})
}

// Decide is the only place that lets a tool through.
func (p Policy) Decide(tool string, tier Tier, now time.Time) Verdict {
	rule, ok := p.Allow[tier]
	switch {
	case !ok, p.Expired(now), matches(p.Deny, tool), !matches(rule.Tools, tool):
		return Deny
	case tier == Destructive, rule.Approval == "required", tier == Change && rule.Approval != "none":
		return Ask
	case tier == Observe, tier == Reversible, tier == Change:
		return Run
	}
	return Deny
}

// Approval is how long a proposal waits for a person.
func (p Policy) Approval() time.Duration { return time.Duration(p.ApprovalMinutes) * time.Minute }

func (p Policy) Expired(now time.Time) bool { return !p.Expires.IsZero() && !now.Before(p.Expires) }

func (p Policy) AllSites() bool { return slices.Contains(p.Sites, "*") }

// Proposal is what an approval stands for. Any difference gives another hash.
type Proposal struct {
	AgentID int64 // 0 for the assistant
	UserID  int64
	Tool    string
	Tier    Tier
	Input   []byte
}

func (p Proposal) Hash() []byte {
	var b bytes.Buffer
	for _, part := range [][]byte{binary.BigEndian.AppendUint64(nil, uint64(p.AgentID)), binary.BigEndian.AppendUint64(nil, uint64(p.UserID)), []byte(p.Tool), []byte(p.Tier), p.Input} { //nolint:gosec // only bits
		b.Write(binary.BigEndian.AppendUint64(nil, uint64(len(part))))
		b.Write(part)
	}
	sum := sha256.Sum256(b.Bytes())
	return sum[:]
}
