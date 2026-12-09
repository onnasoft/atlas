package assistant

import "testing"

func TestPolicyStandardFlagsSensitiveTermsOnly(t *testing.T) {
	p, err := NewPolicy(ReviewStandard, nil)
	if err != nil {
		t.Fatal(err)
	}
	if p.ExpertOnly() {
		t.Error("standard mode must not be expert only")
	}
	if ok, _ := p.IsSensitive("How do caches work?"); ok {
		t.Error("an ordinary text must not be sensitive")
	}
	if ok, term := p.IsSensitive("Monthly PRICE plans"); !ok || term != "price" {
		t.Errorf("sensitive = %v, term %q; want the price term", ok, term)
	}
}

func TestPolicyExtraTermsAreAddedAndEscaped(t *testing.T) {
	p, err := NewPolicy(ReviewStandard, []string{"ward 3", "c++"})
	if err != nil {
		t.Fatal(err)
	}
	if ok, _ := p.IsSensitive("notes on ward 3"); !ok {
		t.Error("an extra term must be sensitive")
	}
	if ok, _ := p.IsSensitive("c++ basics"); !ok {
		t.Error("an extra term with regex characters must match literally")
	}
}

func TestPolicyExpertFlagsEverythingAndSuggestsNothing(t *testing.T) {
	p, err := NewPolicy(ReviewExpert, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !p.ExpertOnly() {
		t.Error("expert mode must be expert only")
	}
	if ok, _ := p.IsSensitive("How do caches work?"); !ok {
		t.Error("expert mode must send every text to a person")
	}
	if ok, _ := p.IsSensitive("   "); ok {
		t.Error("an empty text needs no review")
	}
}

func TestPolicyRejectsUnknownMode(t *testing.T) {
	if _, err := NewPolicy("auto", nil); err == nil {
		t.Error("an unknown review mode must be an error")
	}
}

func TestPolicyMatchesAccentedAndSymbolTerms(t *testing.T) {
	p, err := NewPolicy(ReviewStandard, nil)
	if err != nil {
		t.Fatal(err)
	}
	if ok, _ := p.IsSensitive("La pensión del afiliado"); !ok {
		t.Error("an accented term at the end of a word must match")
	}
	if ok, _ := p.IsSensitive("pensiones"); ok {
		t.Error("a longer word must not match a term that is only its prefix")
	}
}
