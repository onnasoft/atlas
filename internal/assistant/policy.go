package assistant

import (
	"fmt"
	"regexp"
	"strings"
)

// Review modes. In standard mode the assistant suggests grades, except for sensitive content. In expert
// mode it suggests nothing: a person grades every result (for example in a health centre).
const (
	ReviewStandard = "standard"
	ReviewExpert   = "expert"
)

// Policy decides which content a person must review. The zero value is the standard policy with the
// built-in sensitive terms.
type Policy struct {
	expertOnly bool
	pattern    *regexp.Regexp
}

// NewPolicy builds the policy for a review mode. extraTerms are added to the built-in sensitive terms;
// they are matched as whole words, ignoring case.
func NewPolicy(review string, extraTerms []string) (*Policy, error) {
	p := &Policy{}
	switch review {
	case "", ReviewStandard:
	case ReviewExpert:
		p.expertOnly = true
	default:
		return nil, fmt.Errorf("assistant.review must be %q or %q, not %q", ReviewStandard, ReviewExpert, review)
	}
	terms := append([]string{}, sensitiveTerms...)
	for _, t := range extraTerms {
		if t = strings.TrimSpace(t); t != "" {
			terms = append(terms, regexp.QuoteMeta(t))
		}
	}
	// \b only knows ASCII letters, so "pensión" or "c++" would never match it. A term must be bounded
	// by start, end, or a character that is not a letter, a digit or an underscore.
	p.pattern = regexp.MustCompile(`(?i)(?:^|[^\p{L}\p{N}_])(` + strings.Join(terms, "|") + `)(?:$|[^\p{L}\p{N}_])`)
	return p, nil
}

// ExpertOnly reports whether a person must grade every result, with no suggestions.
func (p *Policy) ExpertOnly() bool {
	return p != nil && p.expertOnly
}

// IsSensitive reports whether the text needs expert review, and why. In expert mode every non-empty text
// does.
func (p *Policy) IsSensitive(text string) (bool, string) {
	if p == nil {
		p = defaultPolicy
	}
	if strings.TrimSpace(text) == "" {
		return false, ""
	}
	if p.expertOnly {
		return true, "expert review is required by the configuration"
	}
	m := p.pattern.FindStringSubmatch(text)
	if m == nil {
		return false, ""
	}
	return true, strings.ToLower(m[1])
}

var defaultPolicy = mustPolicy()

func mustPolicy() *Policy {
	p, err := NewPolicy(ReviewStandard, nil)
	if err != nil {
		panic(err)
	}
	return p
}

// Sensitive reports whether the text is sensitive under the standard policy.
func Sensitive(text string) (bool, string) {
	return defaultPolicy.IsSensitive(text)
}
