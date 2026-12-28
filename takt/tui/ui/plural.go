package ui

import "fmt"

// Plural states a count in proper number: one when n is 1, otherwise manyFmt
// filled with n.
func Plural(n int, one, manyFmt string) string {
	if n == 1 {
		return one
	}
	return fmt.Sprintf(manyFmt, n)
}
