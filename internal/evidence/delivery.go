package evidence

type DeliveryAssessment struct {
	Required, Delivered, Late bool
	Receipt                   Ref
}

// AssessDelivery accepts an assignment-specific receipt at the recipient.
// Delivery does not imply acknowledgment, adoption or remediation.
func AssessDelivery(d DelegationBody, at uint64, receipt Record) DeliveryAssessment {
	out := DeliveryAssessment{Required: d.Obligation == "required"}
	o, ok := receipt.Body.(ObservationBody)
	if !ok || at == 0 || d.Child == nil || receipt.Basis != BasisNativeTool && receipt.Basis != BasisServiceRecord ||
		o.Producer != *d.Child || o.Recipient == nil || *o.Recipient != d.Parent || o.Launch == nil || *o.Launch != d.Launch ||
		o.DeliveredAt == nil || *o.DeliveredAt == 0 {
		return out
	}
	out.Late = *o.DeliveredAt > at
	out.Delivered = !out.Late
	out.Receipt = Ref{KindObservation, receipt.Envelope.Key}
	return out
}
