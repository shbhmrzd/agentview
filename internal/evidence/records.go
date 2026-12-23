package evidence

// Record is a typed assertion attached to an acquisition envelope. Bodies are values;
// payload strings are synthetic or already consented, redacted metadata.
type Record struct {
	Envelope    Envelope
	Version     uint16
	Basis       Basis
	Origin      string
	Lineage     []Ref
	Sensitivity Sensitivity
	Supersedes  *Ref
	Body        Body
}

type Kind string

const (
	KindTask        Kind = "task"
	KindRequirement Kind = "requirement"
	KindGrant       Kind = "grant"
	KindActor       Kind = "actor"
	KindDelegation  Kind = "delegation"
	KindAction      Kind = "action"
	KindAttempt     Kind = "attempt"
	KindArtifact    Kind = "artifact"
	KindEffect      Kind = "effect"
	KindClaim       Kind = "claim"
	KindVerifier    Kind = "verifier"
	KindObservation Kind = "observation"
	KindCoverage    Kind = "coverage"
	KindDisposition Kind = "disposition"
)

type Body interface{ evidenceBody() }

type Ref struct {
	Kind Kind
	Key  Key
}
type Basis string

const (
	BasisDeclaration   Basis = "declaration"
	BasisAgentReport   Basis = "agent_report"
	BasisNativeTool    Basis = "native_tool"
	BasisSnapshot      Basis = "snapshot"
	BasisRunnerReport  Basis = "runner_report"
	BasisServiceRecord Basis = "service_record"
	BasisHumanDecision Basis = "human_decision"
	BasisDerived       Basis = "derived"
)

type Sensitivity string

const (
	SensitivityShareable     Sensitivity = "shareable_enum"
	SensitivityLocalMetadata Sensitivity = "local_metadata"
	SensitivityContent       Sensitivity = "content"
)

type Interval struct {
	From  uint64
	Until *uint64
}
type RequirementClass string

const (
	RequirementMandatory RequirementClass = "mandatory"
	RequirementTarget    RequirementClass = "target"
	RequirementAdvisory  RequirementClass = "advisory"
)

type Purpose string

const (
	PurposeHandoff    Purpose = "handoff"
	PurposeReview     Purpose = "review"
	PurposeRelease    Purpose = "release"
	PurposeIncident   Purpose = "incident"
	PurposeComparison Purpose = "comparison"
)

type Decision struct {
	Task              Ref
	Purpose           Purpose
	Subject           Ref
	Requested         []Proposition
	At                uint64
	EvaluationVersion uint16
	Retrospective     bool
}
type Proposition struct {
	WindowStart           uint64
	Sources               []Ref
	Members               []Ref
	InventoryClosed       bool
	Metric                *MetricRequirement
	Environment, Workload string
	PreviousMethod        *Ref

	Key        Key
	Kind       PropositionKind
	Subject    Ref
	At         uint64
	Expected   string
	Method     Ref
	Quantifier Quantifier
}
type PropositionKind string
type Quantifier string

type RelationKind string

const (
	RelationMember       RelationKind = "member"
	RelationRequires     RelationKind = "requires"
	RelationGoverns      RelationKind = "governs"
	RelationAssigned     RelationKind = "assigned"
	RelationLaunched     RelationKind = "launched"
	RelationReturned     RelationKind = "returned"
	RelationAcknowledged RelationKind = "acknowledged"
	RelationApplied      RelationKind = "applied"
	RelationAttempted    RelationKind = "attempted"
	RelationAnswered     RelationKind = "answered"
	RelationChanged      RelationKind = "changed"
	RelationProduced     RelationKind = "produced"
	RelationEvaluated    RelationKind = "evaluated"
	RelationUsed         RelationKind = "used"
	RelationObserved     RelationKind = "observed"
	RelationReported     RelationKind = "reported"
	RelationTests        RelationKind = "tests"
	RelationTargets      RelationKind = "targets"
	RelationSupports     RelationKind = "supports"
	RelationOpposes      RelationKind = "opposes"
	RelationTracks       RelationKind = "tracks"
	RelationRelated      RelationKind = "related"
)

type RelationBasis string
type Relation struct {
	Envelope Envelope
	From, To Ref
	Kind     RelationKind
	Basis    RelationBasis
	Version  uint16
	Sources  []Ref
	Blocker  string
}
type RuleSet struct {
	Issuers []Ref

	Version uint16
	Rules   []Rule
}
type Rule struct {
	ID          string
	Version     uint16
	Proposition PropositionKind
	Method      Ref
}
type ReviewInput struct {
	Boundary  Boundary
	Decision  Decision
	Records   []Record
	Relations []Relation
	Rules     RuleSet
	Limits    Limits
}
type Limits struct{ MaxRecords, MaxRelations, MaxSources, MaxAtoms int }
type ValidatedInput struct {
	Snapshot  Snapshot
	Records   []Record
	Relations []Relation
}

func (v ValidatedInput) RecordsOf(kind Kind) []Record {
	out := make([]Record, 0)
	for _, r := range v.Records {
		if Kind(r.Envelope.Kind) == kind {
			out = append(out, r)
		}
	}
	return out
}
func (v ValidatedInput) RelationsOf(kind RelationKind) []Relation {
	out := make([]Relation, 0)
	for _, r := range v.Relations {
		if r.Kind == kind {
			out = append(out, r)
		}
	}
	return out
}

type TaskBody struct {
	Owner      *Ref
	Selector   string
	MemberRefs []Ref
	Objective  *Ref
}
type RequirementBody struct {
	Task        Ref
	Owner       Ref
	Class       RequirementClass
	Proposition Proposition
	Validity    Interval
	Method      Ref
}
type GrantBody struct {
	Issuer                            *Ref
	Principal                         *Ref
	Effects                           []string
	Resources                         []Ref
	Validity                          Interval
	DelegationLimit                   uint32
	Account, Audience, ContentVersion string
	Prohibit, SingleUse               bool
	Parent                            *Ref
	ConsumedAt                        *uint64
}
type ActorBody struct {
	Identity Ref
	Role     string
	Session  *Ref
	Service  *Ref
}
type DelegationBody struct {
	Parent     Ref
	Launch     Ref
	Task       Ref
	Child      *Ref
	Obligation string
	Dependency string
}
type ActionBody struct {
	Initiator            *Ref
	Principal, Operation *Ref
	Task                 *Ref
	Effect               string
	Target               *Ref
	InputVersion         string
	Account, Audience    string
	Dispatch             uint64
	ApprovalRequired     bool
}
type Execution string

const (
	ExecutionRequested        Execution = "requested"
	ExecutionDenied           Execution = "denied"
	ExecutionStarted          Execution = "started"
	ExecutionAcknowledged     Execution = "acknowledged"
	ExecutionReportedComplete Execution = "reported_complete"
	ExecutionConfirmed        Execution = "confirmed"
	ExecutionFailed           Execution = "failed"
	ExecutionCancelled        Execution = "cancelled"
	ExecutionPartial          Execution = "partial"
	ExecutionIndeterminate    Execution = "indeterminate"
	ExecutionNotApplicable    Execution = "not_applicable"
)

type AttemptBody struct {
	Call    *NativeCall
	Action  Ref
	Number  *uint32
	Started *uint64
	Ended   *uint64
	Request string
	Results []Ref
	State   Execution
}
type ArtifactBody struct {
	Subject *Subject

	ArtifactKind string
	Resource     Ref
	Version      string
	Inputs       []Ref
	State        *Ref
}
type EffectResult string

const (
	EffectUnknown   EffectResult = "unknown"
	EffectChanged   EffectResult = "changed"
	EffectUnchanged EffectResult = "unchanged"
	EffectDenied    EffectResult = "denied"
)

type EffectBody struct {
	Point           uint64
	Resource        Ref
	Before          *Ref
	After           *Ref
	Operation       *Ref
	Principal       *Ref
	Task            *Ref
	Result          EffectResult
	Basis           string
	Effect, Account string
}
type ClaimBody struct {
	Speaker     Ref
	Statement   Ref
	At          uint64
	Proposition Proposition
	Target      *Ref
}
type VerifierBody struct {
	Definition *Method

	Family, Implementation, Version, Selector, Predicate string
	Inputs                                               []Ref
	Environment                                          map[string]string
	Runner                                               *Ref
}
type Measure struct {
	Value     *int64
	Unit      string
	Sample    *Ref
	Procedure *Ref
}
type ObservationBody struct {
	Evaluated   *Ref
	Tested      PropositionKind
	Point       uint64
	Method      Ref
	Member      *Ref
	Measurement *MetricMeasurement
	Suite       *SuiteInput

	Call              *NativeCall
	Attempt           *Ref
	State             *Ref
	Launch, Recipient *Ref
	DeliveredAt       *uint64
	Measure           Measure
	Outcome           string
	Producer          Ref
	Basis             string
	Completeness      string
	Exclusions        []string
}
type CoverageStatus string

const (
	CoverageComplete    CoverageStatus = "complete"
	CoveragePartial     CoverageStatus = "partial"
	CoverageUnavailable CoverageStatus = "unavailable"
	CoverageUnsupported CoverageStatus = "unsupported"
)

type CoverageBody struct {
	Producer   Ref
	Domain     string
	Subject    *Ref
	Window     Interval
	Status     CoverageStatus
	Reason     string
	Boundary   string
	Supersedes *Ref
}
type DispositionBody struct {
	Reviewer Ref
	Finding  Ref
	Action   string
	Reason   *Ref
	At       uint64
	Expires  *uint64
	Tracking *Ref
}

func (TaskBody) evidenceBody()        {}
func (RequirementBody) evidenceBody() {}
func (GrantBody) evidenceBody()       {}
func (ActorBody) evidenceBody()       {}
func (DelegationBody) evidenceBody()  {}
func (ActionBody) evidenceBody()      {}
func (AttemptBody) evidenceBody()     {}
func (ArtifactBody) evidenceBody()    {}
func (EffectBody) evidenceBody()      {}
func (ClaimBody) evidenceBody()       {}
func (VerifierBody) evidenceBody()    {}
func (ObservationBody) evidenceBody() {}
func (CoverageBody) evidenceBody()    {}
func (DispositionBody) evidenceBody() {}
