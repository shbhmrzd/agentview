package evidence

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
)

var ErrInvalidInput = errors.New("invalid evidence input")

const (
	maxRelations = 100_000
	maxSources   = 256
	maxAtoms     = 1024
)

func limitOrDefault(n, ceiling int) int {
	if n == 0 {
		return ceiling
	}
	return n
}

// ValidateInput freezes record bodies and links together. The input and its
// nested values must be treated as immutable for the duration of the review.
func ValidateInput(ctx context.Context, in ReviewInput) (ValidatedInput, error) {
	if err := ctx.Err(); err != nil {
		return ValidatedInput{}, err
	}
	b, d, l := in.Boundary, in.Decision, in.Limits
	l.MaxRecords = limitOrDefault(l.MaxRecords, maxRecords)
	l.MaxRelations = limitOrDefault(l.MaxRelations, maxRelations)
	l.MaxSources = limitOrDefault(l.MaxSources, maxSources)
	l.MaxAtoms = limitOrDefault(l.MaxAtoms, maxAtoms)
	if l.MaxRecords < 1 || l.MaxRecords > maxRecords || l.MaxRelations < 1 || l.MaxRelations > maxRelations ||
		l.MaxSources < 1 || l.MaxSources > maxSources || l.MaxAtoms < 1 || l.MaxAtoms > maxAtoms ||
		b.MaxRecords < 1 || b.MaxRecords > l.MaxRecords || strings.TrimSpace(string(b.Scope)) == "" || b.KnownThrough == 0 {
		return ValidatedInput{}, ErrInvalidInput
	}
	if len(d.Requested) > l.MaxAtoms {
		return ValidatedInput{}, errLimit
	}
	if d.EvaluationVersion != 1 || d.At == 0 || in.Rules.Version != 1 || !validPurpose(d.Purpose) || validateRef(d.Task, KindTask) != nil ||
		(d.Subject != (Ref{}) && validateRef(d.Subject, d.Subject.Kind) != nil) {
		return ValidatedInput{}, ErrInvalidInput
	}
	atoms := map[Key]bool{}
	for _, p := range d.Requested {
		if !p.Key.valid() || atoms[p.Key] || !validProposition(p) {
			return ValidatedInput{}, ErrInvalidInput
		}
		atoms[p.Key] = true
	}
	for _, rule := range in.Rules.Rules {
		if rule.Version != 1 || strings.TrimSpace(rule.ID) == "" || !knownProposition(rule.Proposition) || (rule.Method != (Ref{}) && validateRef(rule.Method, KindVerifier) != nil) {
			return ValidatedInput{}, ErrInvalidInput
		}
	}
	// The two budgets count acquisitions, even when a replay is later dropped.
	// Both kinds of evidence occupy one identity namespace.
	var envs []Envelope
	sources := map[string]bool{}
	admit := func(e Envelope, remaining *int) (bool, error) {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		if strings.TrimSpace(string(e.Scope)) == "" || e.ObservedSeq == 0 {
			return false, errEnvelope
		}
		if e.Scope != b.Scope || e.ObservedSeq > b.KnownThrough {
			return false, nil
		}
		sources[e.Key.Source] = true
		if *remaining <= 0 || len(sources) > l.MaxSources {
			return false, errLimit
		}
		*remaining--
		envs = append(envs, e)
		return true, nil
	}
	records := map[Key]Record{}
	relations := map[Key]Relation{}
	collisions := map[Key]bool{}
	remaining := b.MaxRecords
	for _, r := range in.Records {
		e := r.Envelope
		ok, err := admit(e, &remaining)
		if err != nil {
			return ValidatedInput{}, err
		}
		if !ok {
			continue
		}
		prev, exists := records[e.Key]
		if exists {
			a, c := prev, r
			a.Envelope.ObservedSeq = 0
			c.Envelope.ObservedSeq = 0
			if !reflect.DeepEqual(a, c) {
				collisions[e.Key] = true
			}
		}
		if !exists || e.ObservedSeq < prev.Envelope.ObservedSeq {
			records[e.Key] = r
		}
	}
	remaining = l.MaxRelations
	for _, r := range in.Relations {
		e := r.Envelope
		ok, err := admit(e, &remaining)
		if err != nil {
			return ValidatedInput{}, err
		}
		if !ok {
			continue
		}
		if _, exists := records[e.Key]; exists {
			collisions[e.Key] = true
		}
		prev, exists := relations[e.Key]
		if exists {
			a, c := prev, r
			a.Envelope.ObservedSeq = 0
			c.Envelope.ObservedSeq = 0
			if !reflect.DeepEqual(a, c) {
				collisions[e.Key] = true
			}
		}
		if !exists || e.ObservedSeq < prev.Envelope.ObservedSeq {
			relations[e.Key] = r
		}
	}
	combined := b
	combined.MaxRecords += l.MaxRelations
	snap, err := selectSnapshot(ctx, combined, envs, maxRecords+maxRelations)
	if err != nil {
		return ValidatedInput{}, err
	}
	out := ValidatedInput{Snapshot: Snapshot{Boundary: b, Gaps: snap.Gaps}}
	for _, e := range snap.Records {
		if err := ctx.Err(); err != nil {
			return ValidatedInput{}, err
		}
		if collisions[e.Key] {
			out.Snapshot.Gaps = append(out.Snapshot.Gaps, Gap{e.Key, "identity_conflict"})
			continue
		}
		if r, ok := records[e.Key]; ok {
			if err := validateRecord(r); err != nil {
				return ValidatedInput{}, err
			}
			out.Records = append(out.Records, r)
		} else {
			r := relations[e.Key]
			if !validRelation(r) {
				return ValidatedInput{}, ErrInvalidInput
			}
			out.Relations = append(out.Relations, r)
		}
		out.Snapshot.Records = append(out.Snapshot.Records, e)
	}
	slices.SortFunc(out.Snapshot.Gaps, func(a, b Gap) int { return compareKey(a.Key, b.Key) })
	return out, nil
}

func knownProposition(k PropositionKind) bool {
	switch k {
	case "attempt_outcome", "check_executed", "suite_passed", "behavior_observed", "metric_bound", "delivery", "state_matches", "effect_confirmed", "effect_attributed", "permission_covers", "verifier_relation", "configuration_difference":
		return true
	}
	return false
}
func validProposition(p Proposition) bool {
	if !knownProposition(p.Kind) || p.At == 0 || validateRef(p.Subject, p.Subject.Kind) != nil ||
		(p.Method != (Ref{}) && validateRef(p.Method, KindVerifier) != nil) {
		return false
	}
	switch p.Quantifier {
	case "one", "all", "none", "exists":
		return true
	}
	return false
}

func validRelation(r Relation) bool {
	if r.Envelope.Kind != "relation" || r.Version != 1 || !validBasis(Basis(r.Basis)) ||
		!validRelationKind(r.Kind) || r.Kind == RelationSupports || r.Kind == RelationOpposes ||
		validateRef(r.From, r.From.Kind) != nil || validateRef(r.To, r.To.Kind) != nil {
		return false
	}
	for _, s := range r.Sources {
		if validateRef(s, s.Kind) != nil {
			return false
		}
	}
	return true
}
func validPurpose(p Purpose) bool {
	switch p {
	case PurposeHandoff, PurposeReview, PurposeRelease, PurposeIncident, PurposeComparison:
		return true
	}
	return false
}
func validRelationKind(k RelationKind) bool {
	switch k {
	case RelationMember, RelationRequires, RelationGoverns, RelationAssigned, RelationLaunched, RelationReturned, RelationAcknowledged, RelationApplied, RelationAttempted, RelationAnswered, RelationChanged, RelationProduced, RelationEvaluated, RelationUsed, RelationObserved, RelationReported, RelationTests, RelationTargets, RelationSupports, RelationOpposes, RelationTracks, RelationRelated:
		return true
	}
	return false
}
func validateRef(r Ref, want Kind) error {
	if r.Kind == "" || r.Kind != want || !r.Key.valid() {
		return ErrInvalidInput
	}
	return nil
}
func validateRecord(r Record) error {
	if r.Version != 1 || !validBasis(r.Basis) || r.Origin == "" || !validSensitivity(r.Sensitivity) || r.Body == nil || r.Envelope.Kind == "finding" {
		return ErrInvalidInput
	}
	kind, ok := bodyKind(r.Body)
	if !ok || string(kind) != r.Envelope.Kind {
		return ErrInvalidInput
	}
	for _, ref := range r.Lineage {
		if validateAnyRef(ref) != nil {
			return ErrInvalidInput
		}
	}
	if r.Supersedes != nil && validateAnyRef(*r.Supersedes) != nil {
		return ErrInvalidInput
	}
	switch b := r.Body.(type) {
	case TaskBody:
		if !validOptionalRef(b.Owner) || !validOptionalRef(b.Objective) {
			return ErrInvalidInput
		}
		for _, ref := range b.MemberRefs {
			if validateAnyRef(ref) != nil {
				return ErrInvalidInput
			}
		}
	case RequirementBody:
		if validateRef(b.Task, KindTask) != nil || validateAnyRef(b.Owner) != nil || !validRequirementClass(b.Class) || !validInterval(b.Validity) || !validProposition(b.Proposition) {
			return ErrInvalidInput
		}
		if b.Method.Kind != "" && validateRef(b.Method, KindVerifier) != nil {
			return ErrInvalidInput
		}
	case GrantBody:
		if !validOptionalRef(b.Issuer) || !validOptionalRef(b.Principal) || !validInterval(b.Validity) || !validOptionalRef(b.Parent) {
			return ErrInvalidInput
		}
		if b.ConsumedAt != nil && *b.ConsumedAt == 0 {
			return ErrInvalidInput
		}
		for _, ref := range b.Resources {
			if validateAnyRef(ref) != nil {
				return ErrInvalidInput
			}
		}
	case ActorBody:
		if validateAnyRef(b.Identity) != nil || strings.TrimSpace(b.Role) == "" || !validOptionalRef(b.Session) || !validOptionalRef(b.Service) {
			return ErrInvalidInput
		}
	case DelegationBody:
		if validateAnyRef(b.Parent) != nil || validateAnyRef(b.Launch) != nil || validateRef(b.Task, KindTask) != nil || !validOptionalRef(b.Child) || !oneOf(b.Obligation, "required", "background", "unknown") || !oneOf(b.Dependency, "required", "background", "unknown") {
			return ErrInvalidInput
		}
	case ActionBody:
		if strings.TrimSpace(b.Effect) == "" || !validOptionalRef(b.Initiator) || !validOptionalRef(b.Principal) || !validOptionalRef(b.Operation) || !validOptionalRef(b.Task) || !validOptionalRef(b.Target) {
			return ErrInvalidInput
		}
	case AttemptBody:
		if validateRef(b.Action, KindAction) != nil || !validExecution(b.State) {
			return ErrInvalidInput
		}
		if b.Ended != nil && (b.Started == nil || *b.Ended < *b.Started) {
			return ErrInvalidInput
		}
		for _, ref := range b.Results {
			if validateRef(ref, KindObservation) != nil {
				return ErrInvalidInput
			}
		}
	case ArtifactBody:
		if strings.TrimSpace(b.ArtifactKind) == "" || validateAnyRef(b.Resource) != nil || strings.TrimSpace(b.Version) == "" || !validOptionalRef(b.State) {
			return ErrInvalidInput
		}
		for _, ref := range b.Inputs {
			if validateAnyRef(ref) != nil {
				return ErrInvalidInput
			}
		}
	case EffectBody:
		if validateAnyRef(b.Resource) != nil || !validOptionalRef(b.Before) || !validOptionalRef(b.After) || !validOptionalRef(b.Operation) || !validOptionalRef(b.Principal) || !validOptionalRef(b.Task) || !oneOf(string(b.Result), "", "unknown", "changed", "unchanged", "denied") {
			return ErrInvalidInput
		}
	case ClaimBody:
		if validateAnyRef(b.Speaker) != nil || validateAnyRef(b.Statement) != nil || b.At == 0 || !validProposition(b.Proposition) || !validOptionalRef(b.Target) {
			return ErrInvalidInput
		}
	case VerifierBody:
		if strings.TrimSpace(b.Family) == "" || strings.TrimSpace(b.Version) == "" || !validOptionalRef(b.Runner) {
			return ErrInvalidInput
		}
		for _, ref := range b.Inputs {
			if validateAnyRef(ref) != nil {
				return ErrInvalidInput
			}
		}
	case ObservationBody:
		if b.Outcome == "" && b.Measure.Value == nil {
			return ErrInvalidInput
		}
		if b.Measure.Value != nil && strings.TrimSpace(b.Measure.Unit) == "" {
			return ErrInvalidInput
		}
		if !validOptionalRef(b.Attempt) || !validOptionalRef(b.State) || !validOptionalRef(b.Launch) || !validOptionalRef(b.Recipient) || !validOptionalRef(b.Measure.Sample) || !validOptionalRef(b.Measure.Procedure) || validateAnyRef(b.Producer) != nil {
			return ErrInvalidInput
		}
		if b.DeliveredAt != nil && *b.DeliveredAt == 0 {
			return ErrInvalidInput
		}
	case CoverageBody:
		if validateAnyRef(b.Producer) != nil || strings.TrimSpace(b.Domain) == "" || !validInterval(b.Window) || !oneOf(string(b.Status), "complete", "partial", "unavailable", "unsupported") || !validOptionalRef(b.Subject) || !validOptionalRef(b.Supersedes) {
			return ErrInvalidInput
		}
	case DispositionBody:
		if validateAnyRef(b.Reviewer) != nil || b.Finding.Kind != "finding" || !b.Finding.Key.valid() || strings.TrimSpace(b.Action) == "" || b.At == 0 || !validOptionalRef(b.Reason) || !validOptionalRef(b.Tracking) {
			return ErrInvalidInput
		}
		if b.Expires != nil && *b.Expires <= b.At {
			return ErrInvalidInput
		}
	default:
		return ErrInvalidInput
	}
	return nil
}
func validateAnyRef(r Ref) error {
	if r.Kind == "" || !r.Key.valid() {
		return ErrInvalidInput
	}
	return nil
}
func validOptionalRef(r *Ref) bool  { return r == nil || validateAnyRef(*r) == nil }
func validInterval(i Interval) bool { return i.From > 0 && (i.Until == nil || *i.Until > i.From) }
func validRequirementClass(c RequirementClass) bool {
	return c == RequirementMandatory || c == RequirementTarget || c == RequirementAdvisory
}
func oneOf(v string, values ...string) bool {
	for _, x := range values {
		if v == x {
			return true
		}
	}
	return false
}

func bodyKind(b Body) (Kind, bool) {
	switch b.(type) {
	case TaskBody:
		return KindTask, true
	case RequirementBody:
		return KindRequirement, true
	case GrantBody:
		return KindGrant, true
	case ActorBody:
		return KindActor, true
	case DelegationBody:
		return KindDelegation, true
	case ActionBody:
		return KindAction, true
	case AttemptBody:
		return KindAttempt, true
	case ArtifactBody:
		return KindArtifact, true
	case EffectBody:
		return KindEffect, true
	case ClaimBody:
		return KindClaim, true
	case VerifierBody:
		return KindVerifier, true
	case ObservationBody:
		return KindObservation, true
	case CoverageBody:
		return KindCoverage, true
	case DispositionBody:
		return KindDisposition, true
	}
	return "", false
}
func validBasis(b Basis) bool {
	switch b {
	case BasisDeclaration, BasisAgentReport, BasisNativeTool, BasisSnapshot, BasisRunnerReport, BasisServiceRecord, BasisHumanDecision, BasisDerived:
		return true
	}
	return false
}
func validSensitivity(s Sensitivity) bool {
	return s == SensitivityShareable || s == SensitivityLocalMetadata || s == SensitivityContent
}
func validExecution(s Execution) bool {
	switch s {
	case ExecutionRequested, ExecutionDenied, ExecutionStarted, ExecutionAcknowledged, ExecutionReportedComplete, ExecutionConfirmed, ExecutionFailed, ExecutionCancelled, ExecutionPartial, ExecutionIndeterminate, ExecutionNotApplicable:
		return true
	}
	return false
}
