package ui

// HoldsSecret is the form's judgement of a variable, for what reads them from elsewhere: one rule for both.
func HoldsSecret(name, value string) bool { return holdsSecret(name, value) }
