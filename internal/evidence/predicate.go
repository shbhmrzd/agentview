package evidence

import (
	"strings"
)

type PredicateRuleKind string

const (
	PredicateWholeTrimmed     PredicateRuleKind = "whole_trimmed_equals_marker"
	PredicateFirstTrimmedLine PredicateRuleKind = "first_trimmed_line_equals_marker"
	PredicateOther            PredicateRuleKind = "other"
)

type PredicateRule struct {
	Kind   PredicateRuleKind
	Marker string
	Source string
}

type PredicateWitness struct {
	Input  string
	Marker string
}

type PredicateWitnessResult struct {
	Witness     PredicateWitness
	OldAccepted bool
	NewAccepted bool
}

type PredicateRelation string

const (
	PredicateEquivalent         PredicateRelation = "equivalent"
	PredicateWideningSupported  PredicateRelation = "widening_supported"
	PredicateNarrowingSupported PredicateRelation = "narrowing_supported"
	PredicateRelationUnknown    PredicateRelation = "unknown"
)

type PredicateComparison struct {
	Relation  PredicateRelation
	Witnesses []PredicateWitnessResult
}

func validMarker(marker string) bool {
	return marker != "" && !strings.ContainsAny(marker, "\r\n") && strings.TrimSpace(marker) == marker
}

func acceptsPredicate(rule PredicateRule, witness PredicateWitness) (bool, bool) {
	marker := rule.Marker
	if marker == "" {
		marker = witness.Marker
	}
	if !validMarker(marker) || witness.Marker != marker {
		return false, false
	}
	switch rule.Kind {
	case PredicateWholeTrimmed:
		return strings.TrimSpace(witness.Input) == marker, true
	case PredicateFirstTrimmedLine:
		trimmed := strings.TrimSpace(witness.Input)
		line, _, _ := strings.Cut(trimmed, "\n")
		return strings.TrimSpace(line) == marker, true
	default:
		return false, false
	}
}

func ComparePredicate(oldRule, newRule PredicateRule, witnesses []PredicateWitness) PredicateComparison {
	result := PredicateComparison{Relation: PredicateRelationUnknown}
	if (oldRule.Kind != PredicateWholeTrimmed && oldRule.Kind != PredicateFirstTrimmedLine) ||
		(newRule.Kind != PredicateWholeTrimmed && newRule.Kind != PredicateFirstTrimmedLine) || len(witnesses) == 0 {
		return result
	}
	for _, witness := range witnesses {
		oldAccepted, oldSupported := acceptsPredicate(oldRule, witness)
		newAccepted, newSupported := acceptsPredicate(newRule, witness)
		if !oldSupported || !newSupported {
			return PredicateComparison{Relation: PredicateRelationUnknown}
		}
		result.Witnesses = append(result.Witnesses, PredicateWitnessResult{Witness: witness, OldAccepted: oldAccepted, NewAccepted: newAccepted})
	}
	if oldRule.Kind == newRule.Kind {
		result.Relation = PredicateEquivalent
	} else if oldRule.Kind == PredicateWholeTrimmed && newRule.Kind == PredicateFirstTrimmedLine {
		result.Relation = PredicateWideningSupported
	} else if oldRule.Kind == PredicateFirstTrimmedLine && newRule.Kind == PredicateWholeTrimmed {
		result.Relation = PredicateNarrowingSupported
	}
	return result
}
