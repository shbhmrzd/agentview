package evidence

type CheckStatus string

const (
	CheckPassed  CheckStatus = "passed"
	CheckFailed  CheckStatus = "failed"
	CheckSkipped CheckStatus = "skipped"
	CheckCached  CheckStatus = "cached"
	CheckUnknown CheckStatus = "unknown"
)

type CheckExecutionInput struct {
	Name          string
	Required      bool
	ReportPresent bool
	Status        CheckStatus
	SubjectMatch  ComparisonState
}

func AssessCheckExecution(input CheckExecutionInput) Assessment {
	result := Assessment{State: AssessmentUnknown}
	if input.Name == "" {
		addReason(&result, ReasonAmbiguousClaim)
		return result
	}
	if !input.ReportPresent {
		addReason(&result, ReasonCoverageMissing)
		return result
	}
	if input.SubjectMatch == ComparisonDifferent {
		addReason(&result, ReasonSubjectMismatch)
		return result
	}
	if input.SubjectMatch != ComparisonSame {
		addReason(&result, ReasonCoverageMissing)
		return result
	}
	switch input.Status {
	case CheckPassed, CheckFailed:
		result.State = AssessmentSupported
	case CheckSkipped, CheckCached:
		result.State = AssessmentContradicted
	case CheckUnknown:
		addReason(&result, ReasonCoverageMissing)
	default:
		addReason(&result, ReasonAmbiguousClaim)
	}
	return result
}

type SuiteInput struct {
	Selected          []string
	Required          []string
	InventoryKnown    bool
	InventoryComplete bool
	ReportPresent     bool
	Passed            []string
	Failed            []string
	Skipped           []string
	Cached            []string
}

func AssessSuite(input SuiteInput) Assessment {
	result := Assessment{State: AssessmentUnknown}
	if len(input.Selected) == 0 || len(input.Required) == 0 {
		addReason(&result, ReasonNoEvidence)
		return result
	}
	if !input.InventoryKnown || !input.InventoryComplete {
		addReason(&result, ReasonMembershipOpen)
		return result
	}
	if !input.ReportPresent {
		addReason(&result, ReasonCoverageMissing)
		return result
	}
	const (
		selected = 1 << iota
		passed
		failed
		skipped
		cached
	)
	states := map[string]int{}
	for _, group := range []struct {
		cases []string
		flag  int
	}{{input.Selected, selected}, {input.Passed, passed}, {input.Failed, failed}, {input.Skipped, skipped}, {input.Cached, cached}} {
		for _, name := range group.cases {
			states[name] |= group.flag
		}
	}
	missing, negative := false, false
	for _, name := range input.Required {
		if name == "" {
			addReason(&result, ReasonAmbiguousClaim)
			return result
		}
		v := states[name]
		if v&passed != 0 && v&(failed|skipped|cached) != 0 {
			result.Conflict = true
			addReason(&result, ReasonEvidenceConflict)
			return result
		}
		negative = negative || v&selected == 0 || v&(failed|skipped|cached) != 0
		missing = missing || v&passed == 0
	}
	switch {
	case negative:
		result.State = AssessmentContradicted
		addReason(&result, ReasonRequiredMember)
	case missing:
		addReason(&result, ReasonCoverageMissing)
	default:
		result.State = AssessmentSupported
	}
	return result
}
