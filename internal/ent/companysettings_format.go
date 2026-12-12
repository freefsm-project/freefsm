package ent

import "fmt"

// Format uses Ent's sensitive-field-aware representation for both values and
// pointers. Otherwise fmt can bypass the generated pointer String method.
func (settings CompanySettings) Format(state fmt.State, verb rune) {
	fmt.Fprintf(state, fmt.FormatString(state, verb), settings.String())
}
