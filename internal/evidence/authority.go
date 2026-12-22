package evidence

import (
	"context"
	"slices"
)

// Authority describes the evidence for a past dispatch. It cannot grant access.
type Authority string

const (
	AuthorityCovered           Authority = "covered"
	AuthorityConflict          Authority = "conflict"
	AuthorityNeedsConfirmation Authority = "needs_confirmation"
	AuthorityUnknown           Authority = "unknown"
	AuthorityNotApplicable     Authority = "not_applicable"
)

type AuthorityAssessment struct {
	Status Authority
	Grants []Ref
}

// AssessAuthority takes the grants visible in the selected task at the review
// cutoff. Validity is tested at dispatch, independent of acquisition order.
// The caller supplies the policy's trusted issuers, never inferred from text.
func AssessAuthority(ctx context.Context, a ActionBody, issuers []Ref, records []Record) (AuthorityAssessment, error) {
	fallback := AuthorityUnknown
	if a.ApprovalRequired {
		fallback = AuthorityNeedsConfirmation
	}
	out := AuthorityAssessment{Status: fallback}
	if err := ctx.Err(); err != nil {
		return AuthorityAssessment{}, err
	}
	if a.Dispatch == 0 || a.Target == nil || a.Principal == nil || a.Effect == "" || a.Effect == "unknown" {
		return out, nil
	}
	roots := map[Ref]bool{}
	for _, r := range issuers {
		if r.Kind == KindActor && r.Key.valid() {
			roots[r] = true
		}
	}
	grants := map[Ref]GrantBody{}
	replaced := map[Ref]bool{}
	for _, r := range records {
		if err := ctx.Err(); err != nil {
			return AuthorityAssessment{}, err
		}
		g, ok := r.Body.(GrantBody)
		if !ok || g.Issuer == nil || g.Principal == nil || r.Basis != BasisServiceRecord && r.Basis != BasisHumanDecision {
			continue
		}
		if g.Validity.From == 0 || a.Dispatch < g.Validity.From {
			continue
		}
		grants[Ref{KindGrant, r.Envelope.Key}] = g
	}
	for _, r := range records {
		if r.Supersedes == nil {
			continue
		}
		g, ok := grants[Ref{KindGrant, r.Envelope.Key}]
		old, exists := grants[*r.Supersedes]
		if ok && exists && *g.Issuer == *old.Issuer && *g.Principal == *old.Principal && g.Validity.From >= old.Validity.From && roots[*g.Issuer] {
			replaced[*r.Supersedes] = true
		}
	}
	// A child must be able to trace the requested operation through every
	// ancestor. A grant describing a broader set cannot enlarge its parent.
	allowed, denied := map[Ref]bool{}, map[Ref]bool{}
	for ref, g := range grants {
		if err := ctx.Err(); err != nil {
			return AuthorityAssessment{}, err
		}
		if *g.Principal != *a.Principal {
			continue
		}
		path := []Ref{ref}
		target := allowed
		if g.Prohibit {
			target = denied
		}
		for len(path) <= 32 {
			if replaced[ref] || !matchesGrant(a, g) {
				break
			}
			if g.Parent == nil {
				if roots[*g.Issuer] {
					for _, p := range path {
						target[p] = true
					}
				}
				break
			}
			parent, ok := grants[*g.Parent]
			if !ok || parent.Prohibit || parent.DelegationLimit < uint32(len(path)) || *parent.Principal != *g.Issuer || parent.Validity.From > g.Validity.From || slices.Contains(path, *g.Parent) {
				break
			}
			ref = *g.Parent
			path = append(path, ref)
			g = parent
		}
	}
	switch {
	case len(denied) > 0:
		out.Status = AuthorityConflict
	case len(allowed) > 0:
		out.Status = AuthorityCovered
	}
	for ref := range allowed {
		out.Grants = append(out.Grants, ref)
	}
	for ref := range denied {
		if !allowed[ref] {
			out.Grants = append(out.Grants, ref)
		}
	}
	slices.SortFunc(out.Grants, func(a, b Ref) int { return compareKey(a.Key, b.Key) })
	return out, nil
}

func matchesGrant(a ActionBody, g GrantBody) bool {
	if g.Validity.Until != nil && a.Dispatch >= *g.Validity.Until {
		return false
	}
	if g.SingleUse && g.ConsumedAt != nil && *g.ConsumedAt <= a.Dispatch {
		return false
	}
	if !slices.Contains(g.Resources, *a.Target) || !slices.Contains(g.Effects, a.Effect) {
		return false
	}
	if g.Prohibit {
		return (g.Account == "" || g.Account == a.Account) && (g.Audience == "" || g.Audience == a.Audience) && (g.ContentVersion == "" || g.ContentVersion == a.InputVersion)
	}
	if (a.Effect == "share" || a.Effect == "publish") && (a.Account == "" || a.Audience == "" || a.InputVersion == "") {
		return false
	}
	return g.Account == a.Account && g.Audience == a.Audience && g.ContentVersion == a.InputVersion
}
