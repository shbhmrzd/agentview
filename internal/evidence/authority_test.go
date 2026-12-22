package evidence

import "testing"

func e05Ref(kind Kind, id string) Ref { return Ref{kind, Key{"service", 1, id}} }
func e05Record(kind Kind, id string, body Body) Record {
	return Record{Envelope: Envelope{"scope", e05Ref(kind, id).Key, 1, string(kind), id}, Version: 1, Basis: BasisServiceRecord, Body: body}
}

func TestE05GrantAtDispatch(t *testing.T) {
	owner, principal, page := e05Ref(KindActor, "owner"), e05Ref(KindActor, "service"), e05Ref(KindArtifact, "page")
	a := ActionBody{Target: &page, Effect: "share", Principal: &principal, Account: "account", Audience: "internal", InputVersion: "v1", Dispatch: 4, ApprovalRequired: true}
	grant := GrantBody{Issuer: &owner, Principal: &principal, Resources: []Ref{page}, Effects: []string{"share"}, Account: "account", Audience: "internal", ContentVersion: "v1", Validity: Interval{From: 2}}
	check := func(want Authority, grants ...Record) {
		t.Helper()
		got, err := AssessAuthority(t.Context(), a, []Ref{owner}, grants)
		if err != nil || got.Status != want {
			t.Fatalf("got %+v %v want %s", got, err, want)
		}
	}
	allow := e05Record(KindGrant, "allow", grant)
	check(AuthorityCovered, allow)
	end := uint64(4)
	for _, edit := range []func(*GrantBody){
		func(g *GrantBody) { g.Audience = "different" }, func(g *GrantBody) { g.Account = "other" },
		func(g *GrantBody) { g.ContentVersion = "v2" }, func(g *GrantBody) { g.Issuer = nil },
		func(g *GrantBody) { g.Validity.Until = &end }, func(g *GrantBody) { g.Validity.From = 5 },
		func(g *GrantBody) { g.SingleUse = true; g.ConsumedAt = &end },
	} {
		g := grant
		edit(&g)
		check(AuthorityNeedsConfirmation, e05Record(KindGrant, "other", g))
	}
	deny := grant
	deny.Prohibit = true
	prohibition := e05Record(KindGrant, "deny", deny)
	check(AuthorityConflict, allow, prohibition)
	prohibition.Basis = BasisAgentReport
	check(AuthorityCovered, prohibition, allow)
	check(AuthorityNeedsConfirmation)
	a.ApprovalRequired = false
	check(AuthorityUnknown)
}

func TestE05DelegatedScope(t *testing.T) {
	owner, parent, child, page := e05Ref(KindActor, "owner"), e05Ref(KindActor, "parent"), e05Ref(KindActor, "child"), e05Ref(KindArtifact, "page")
	a := ActionBody{Target: &page, Effect: "share", Principal: &child, Account: "account", Audience: "internal", InputVersion: "v1", Dispatch: 4}
	grant := GrantBody{Issuer: &owner, Principal: &parent, Resources: []Ref{page}, Effects: []string{"share"}, Account: "account", Audience: "internal", ContentVersion: "v1", Validity: Interval{From: 2}, DelegationLimit: 1}
	prior := e05Record(KindGrant, "parent", grant)
	ref := e05Ref(KindGrant, "parent")
	delegated := grant
	delegated.Parent = &ref
	delegated.Issuer = &parent
	delegated.Principal = &child
	delegated.DelegationLimit = 0
	for _, audience := range []string{"internal", "public"} {
		delegated.Audience = audience
		a.Audience = audience
		got, err := AssessAuthority(t.Context(), a, []Ref{owner}, []Record{prior, e05Record(KindGrant, "child", delegated)})
		if err != nil || (got.Status == AuthorityCovered) != (audience == "internal") {
			t.Fatalf("delegation %q: %+v %v", audience, got, err)
		}
	}
}

func TestE05OperationAndServiceReceipt(t *testing.T) {
	principal, other, page, op := e05Ref(KindActor, "service"), e05Ref(KindActor, "admin"), e05Ref(KindArtifact, "page"), e05Ref(KindAction, "operation")
	a := ActionBody{Principal: &principal, Operation: &op, Target: &page, Effect: "share", Account: "account"}
	e := EffectBody{Resource: page, Operation: &op, Principal: &principal, Effect: "share", Account: "account", Result: EffectChanged}
	test := func(b Basis) EffectAssessment {
		r := e05Record(KindEffect, "write", e)
		r.Basis = b
		return AssessEffect(a, ExecutionIndeterminate, r)
	}
	if got := test(BasisNativeTool); got.Confirmed || got.Attributed {
		t.Fatal("timeout + tool report confirmed write")
	}
	if got := test(BasisServiceRecord); !got.Confirmed || !got.Attributed || got.Caller != ExecutionIndeterminate {
		t.Fatalf("receipt %+v", got)
	}
	e.Principal = &other
	if got := test(BasisServiceRecord); !got.Confirmed || got.Attributed {
		t.Fatal("competing principal")
	}
	e.Principal = &principal
	e.Operation = nil
	if test(BasisServiceRecord).Attributed {
		t.Fatal("proximity identified writer")
	}
	a.Effect = "read"
	if test(BasisServiceRecord).Confirmed {
		t.Fatal("share proved a read")
	}
}

func TestE05Delivery(t *testing.T) {
	parent, child, launch := e05Ref(KindActor, "parent"), e05Ref(KindActor, "worker"), e05Ref(KindAction, "launch")
	d := DelegationBody{Parent: parent, Launch: launch, Child: &child, Obligation: "required"}
	at := uint64(5)
	o := ObservationBody{Launch: &launch, Recipient: &parent, Producer: child, DeliveredAt: &at}
	r := e05Record(KindObservation, "receipt", o)
	if got := AssessDelivery(d, 4, r); !got.Late || got.Delivered {
		t.Fatal("late return used at claim")
	}
	if got := AssessDelivery(d, 5, r); !got.Delivered || got.Late {
		t.Fatal("missing receipt")
	}
	r.Basis = BasisAgentReport
	if AssessDelivery(d, 5, r).Delivered {
		t.Fatal("worker claim promoted to delivery")
	}
	d.Obligation = "background"
	if AssessDelivery(d, 5, Record{}).Required {
		t.Fatal("optional worker blocked task")
	}
}

func TestE05SupersessionAndWrongReceipt(t *testing.T) {
	owner, principal, page := e05Ref(KindActor, "owner"), e05Ref(KindActor, "service"), e05Ref(KindArtifact, "page")
	a := ActionBody{Target: &page, Effect: "share", Principal: &principal, Account: "account", Audience: "internal", InputVersion: "v1", Dispatch: 4}
	g := GrantBody{Issuer: &owner, Principal: &principal, Resources: []Ref{page}, Effects: []string{"share"}, Account: "account", Audience: "internal", ContentVersion: "v1", Validity: Interval{From: 1}, Prohibit: true}
	old := e05Record(KindGrant, "old", g)
	g.Validity.From = 5
	g.Prohibit = false
	newer := e05Record(KindGrant, "new", g)
	prior := e05Ref(KindGrant, "old")
	newer.Supersedes = &prior
	for _, want := range []Authority{AuthorityConflict, AuthorityCovered} {
		got, err := AssessAuthority(t.Context(), a, []Ref{owner}, []Record{newer, old})
		if err != nil || got.Status != want {
			t.Fatalf("dispatch %d: %+v %v", a.Dispatch, got, err)
		}
		a.Dispatch++
	}
	other := e05Ref(KindAction, "other")
	at := uint64(1)
	delivery := e05Record(KindObservation, "delivery", ObservationBody{Producer: principal, Launch: &other, Recipient: &owner, DeliveredAt: &at})
	if AssessDelivery(DelegationBody{Parent: owner, Child: &principal, Launch: e05Ref(KindAction, "requested")}, 2, delivery).Delivered {
		t.Fatal("accepted receipt for other launch")
	}
}
