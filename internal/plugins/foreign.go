package plugins

// ForeignError is an error with the words of another program in it, which may repeat what that program was
// given: Said, between coswitch's own words.
type ForeignError struct{ Before, Said, After string }

func (e *ForeignError) Error() string { return e.Before + e.Said + e.After }
