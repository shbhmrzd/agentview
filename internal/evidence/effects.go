package evidence

type EffectAssessment struct {
	Caller    Execution
	Confirmed bool
	// Attributed binds the authenticated service principal to the operation.
	// Identifying an agent behind that principal needs a separate caller link.
	Attributed bool
	Receipt    Ref
}

// AssessEffect inspects one independent service transition in a validated
// task view. The caller's timeout or denial remains visible on its own route.
func AssessEffect(a ActionBody, caller Execution, receipt Record) EffectAssessment {
	out := EffectAssessment{Caller: caller}
	e, ok := receipt.Body.(EffectBody)
	if !ok || receipt.Basis != BasisServiceRecord || e.Result != EffectChanged || a.Target == nil ||
		e.Resource != *a.Target || a.Effect == "" || a.Effect == "unknown" || e.Effect != a.Effect || a.Account == "" || a.Account != e.Account {
		return out
	}
	out.Receipt = Ref{KindEffect, receipt.Envelope.Key}
	out.Confirmed = true
	out.Attributed = a.Operation != nil && e.Operation != nil && *a.Operation == *e.Operation && a.Principal != nil && e.Principal != nil && *a.Principal == *e.Principal
	return out
}
