package evidence

import "sort"

type AssessmentState string

const (
	AssessmentSupported    AssessmentState = "supported"
	AssessmentContradicted AssessmentState = "contradicted"
	AssessmentPartial      AssessmentState = "partial"
	AssessmentUnknown      AssessmentState = "unknown"
)

const (
	PropositionAttemptOutcome   PropositionKind = "attempt_outcome"
	PropositionCheckExecuted    PropositionKind = "check_executed"
	PropositionSuitePassed      PropositionKind = "suite_passed"
	PropositionBehavior         PropositionKind = "behavior_observed"
	PropositionMetric           PropositionKind = "metric_bound"
	PropositionDelivery         PropositionKind = "delivery"
	PropositionStateMatches     PropositionKind = "state_matches"
	PropositionEffect           PropositionKind = "effect_confirmed"
	PropositionEffectAttributed PropositionKind = "effect_attributed"
	PropositionPermission       PropositionKind = "permission_covers"
	PropositionVerifier         PropositionKind = "verifier_relation"
	PropositionConjunction      PropositionKind = "conjunction"
)

const (
	QuantifierOne    Quantifier = "one"
	QuantifierAll    Quantifier = "all"
	QuantifierExists Quantifier = "exists"
	QuantifierNone   Quantifier = "none"
)

type EvidenceRole string

const (
	EvidenceSupports   EvidenceRole = "supports"
	EvidenceOpposes    EvidenceRole = "opposes"
	EvidenceContextual EvidenceRole = "contextual"
	EvidenceExcluded   EvidenceRole = "excluded"
)

type EvidenceFreshness string

const (
	FreshnessCurrent EvidenceFreshness = "current"
	FreshnessStale   EvidenceFreshness = "stale"
	FreshnessUnknown EvidenceFreshness = "unknown"
)

type EvidenceApplicability string

const (
	ApplicabilityExact              EvidenceApplicability = "exact"
	ApplicabilityEquivalentObserved EvidenceApplicability = "equivalent_observed"
	ApplicabilityDifferent          EvidenceApplicability = "different"
	ApplicabilityChangedDuring      EvidenceApplicability = "changed_during"
	ApplicabilityUnknown            EvidenceApplicability = "unknown"
	ApplicabilityNotApplicable      EvidenceApplicability = "not_applicable"
)

type AssessmentReason string

const (
	ReasonNoEvidence       AssessmentReason = "no_admissible_evidence"
	ReasonCoveragePartial  AssessmentReason = "coverage_partial"
	ReasonCoverageMissing  AssessmentReason = "coverage_missing"
	ReasonMembershipOpen   AssessmentReason = "membership_incomplete"
	ReasonStaleEvidence    AssessmentReason = "stale_evidence"
	ReasonSubjectMismatch  AssessmentReason = "subject_mismatch"
	ReasonMethodMismatch   AssessmentReason = "method_mismatch"
	ReasonEvidenceConflict AssessmentReason = "evidence_conflict"
	ReasonRequiredMember   AssessmentReason = "required_member_missing"
	ReasonAmbiguousClaim   AssessmentReason = "ambiguous_claim"
)

type AssessmentEvidence struct {
	Ref           Ref
	Member        Ref
	Role          EvidenceRole
	Applicability EvidenceApplicability
	Freshness     EvidenceFreshness
	ObservedValue string
	ConflictGroup string
}

type AssessmentInput struct {
	Proposition        Proposition
	Members            []Ref
	MembershipComplete bool
	Coverage           CoverageStatus
	Evidence           []AssessmentEvidence
}

type Assessment struct {
	State            AssessmentState
	Conflict         bool
	Supporting       []Ref
	Opposing         []Ref
	Contextual       []Ref
	Excluded         []Ref
	SupportedMembers []Ref
	MissingMembers   []Ref
	Reasons          []AssessmentReason
}

func refLess(a, b Ref) bool {
	if a.Kind != b.Kind {
		return a.Kind < b.Kind
	}
	return compareKey(a.Key, b.Key) < 0
}

func sortRefs(values []Ref) {
	sort.Slice(values, func(i, j int) bool { return refLess(values[i], values[j]) })
}

func uniqueRefs(values []Ref) []Ref {
	sortRefs(values)
	out := values[:0]
	for _, value := range values {
		if len(out) == 0 || out[len(out)-1] != value {
			out = append(out, value)
		}
	}
	return out
}

func addReason(result *Assessment, reason AssessmentReason) {
	for _, existing := range result.Reasons {
		if existing == reason {
			return
		}
	}
	result.Reasons = append(result.Reasons, reason)
}

func usableEvidence(e AssessmentEvidence) bool {
	return e.Role == EvidenceSupports || e.Role == EvidenceOpposes
}

func admissibleEvidence(e AssessmentEvidence) bool {
	return (e.Applicability == ApplicabilityExact || e.Applicability == ApplicabilityEquivalentObserved) && e.Freshness == FreshnessCurrent
}

func AssessProposition(input AssessmentInput) Assessment {
	result := Assessment{State: AssessmentUnknown}
	memberState := make(map[Ref]AssessmentState, len(input.Members))
	for _, member := range input.Members {
		memberState[member] = AssessmentUnknown
	}
	type conflictKey struct {
		group  string
		member Ref
	}
	conflicting := make(map[conflictKey]map[EvidenceRole]bool)
	usable := 0
	for _, evidence := range input.Evidence {
		if evidence.Role == EvidenceContextual {
			result.Contextual = append(result.Contextual, evidence.Ref)
			continue
		}
		_, member := memberState[evidence.Member]
		outside := !member
		if input.Proposition.Quantifier == QuantifierOne {
			outside = input.Proposition.Subject != (Ref{}) && input.Proposition.Subject != evidence.Member
		}
		if outside || evidence.Role == EvidenceExcluded || !usableEvidence(evidence) {
			result.Excluded = append(result.Excluded, evidence.Ref)
			continue
		}
		if evidence.Freshness == FreshnessStale {
			result.Excluded = append(result.Excluded, evidence.Ref)
			addReason(&result, ReasonStaleEvidence)
			continue
		}
		if evidence.Applicability == ApplicabilityDifferent {
			result.Excluded = append(result.Excluded, evidence.Ref)
			addReason(&result, ReasonSubjectMismatch)
			continue
		}
		if evidence.Applicability == ApplicabilityChangedDuring {
			result.Excluded = append(result.Excluded, evidence.Ref)
			addReason(&result, ReasonSubjectMismatch)
			continue
		}
		if !admissibleEvidence(evidence) {
			result.Excluded = append(result.Excluded, evidence.Ref)
			if evidence.Applicability == ApplicabilityUnknown || evidence.Freshness == FreshnessUnknown {
				addReason(&result, ReasonCoverageMissing)
			}
			continue
		}
		usable++
		if evidence.Role == EvidenceSupports {
			result.Supporting = append(result.Supporting, evidence.Ref)
		} else {
			result.Opposing = append(result.Opposing, evidence.Ref)
		}
		if evidence.Member != (Ref{}) {
			if _, ok := memberState[evidence.Member]; ok {
				if evidence.Role == EvidenceSupports {
					memberState[evidence.Member] = AssessmentSupported
				} else {
					memberState[evidence.Member] = AssessmentContradicted
				}
			}
		}
		group := evidence.ConflictGroup
		if group == "" {
			group = "member"
			if input.Proposition.Quantifier == QuantifierOne {
				group = "proposition"
			}
		}
		key := conflictKey{group: group, member: evidence.Member}
		if conflicting[key] == nil {
			conflicting[key] = make(map[EvidenceRole]bool)
		}
		conflicting[key][evidence.Role] = true
	}
	for key, roles := range conflicting {
		if roles[EvidenceSupports] && roles[EvidenceOpposes] {
			result.Conflict = true
			if _, ok := memberState[key.member]; ok {
				memberState[key.member] = AssessmentUnknown
			}
			addReason(&result, ReasonEvidenceConflict)
		}
	}
	for _, member := range input.Members {
		if memberState[member] == AssessmentSupported {
			result.SupportedMembers = append(result.SupportedMembers, member)
		} else if memberState[member] == AssessmentUnknown {
			result.MissingMembers = append(result.MissingMembers, member)
		}
	}
	result.Supporting = uniqueRefs(result.Supporting)
	result.Opposing = uniqueRefs(result.Opposing)
	result.Contextual = uniqueRefs(result.Contextual)
	result.Excluded = uniqueRefs(result.Excluded)
	result.SupportedMembers = uniqueRefs(result.SupportedMembers)
	result.MissingMembers = uniqueRefs(result.MissingMembers)

	if result.Conflict {
		result.State = AssessmentUnknown
		sort.Slice(result.Reasons, func(i, j int) bool { return result.Reasons[i] < result.Reasons[j] })
		return result
	}
	if usable == 0 {
		addReason(&result, ReasonNoEvidence)
	}
	coverageComplete := input.Coverage == CoverageComplete
	if input.Coverage == CoveragePartial {
		addReason(&result, ReasonCoveragePartial)
	} else if input.Coverage == CoverageUnavailable || input.Coverage == CoverageUnsupported {
		addReason(&result, ReasonCoverageMissing)
	}
	if !input.MembershipComplete && input.Proposition.Quantifier != QuantifierOne {
		addReason(&result, ReasonMembershipOpen)
	}

	supportCount, opposeCount := len(result.Supporting), len(result.Opposing)
	switch input.Proposition.Quantifier {
	case QuantifierOne:
		switch {
		case opposeCount > 0:
			result.State = AssessmentContradicted
		case supportCount > 0:
			result.State = AssessmentSupported
		}
	case QuantifierAll:
		switch {
		case opposeCount > 0:
			result.State = AssessmentContradicted
		case len(input.Members) == 0:
			result.State = AssessmentUnknown
		case input.MembershipComplete && coverageComplete && len(result.SupportedMembers) == len(uniqueRefs(append([]Ref(nil), input.Members...))):
			result.State = AssessmentSupported
		case len(result.SupportedMembers) > 0:
			result.State = AssessmentPartial
		}
	case QuantifierExists:
		switch {
		case supportCount > 0:
			result.State = AssessmentSupported
		case input.MembershipComplete && coverageComplete && (len(input.Members) == 0 || allMembersState(memberState, input.Members, AssessmentContradicted)):
			result.State = AssessmentContradicted
		}
	case QuantifierNone:
		switch {
		case supportCount > 0:
			result.State = AssessmentContradicted
		case input.MembershipComplete && coverageComplete && (len(input.Members) == 0 || allMembersState(memberState, input.Members, AssessmentContradicted)):
			result.State = AssessmentSupported
		}
	default:
		addReason(&result, ReasonAmbiguousClaim)
	}
	if result.State == AssessmentUnknown && len(result.Reasons) == 0 {
		addReason(&result, ReasonNoEvidence)
	}
	sort.Slice(result.Reasons, func(i, j int) bool { return result.Reasons[i] < result.Reasons[j] })
	return result
}

func allMembersState(states map[Ref]AssessmentState, members []Ref, expected AssessmentState) bool {
	if len(members) == 0 {
		return false
	}
	for _, member := range members {
		if states[member] != expected {
			return false
		}
	}
	return true
}
