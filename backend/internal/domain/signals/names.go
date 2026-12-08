package signals

import "slices"

// Kinds are all the signal kinds, the buy ones first.
func Kinds() []string { return slices.Concat(BuyKinds, HoldKinds) }

// NameOf is the kind's name, or the kind itself.
func NameOf(kind string) string {
	if name, ok := Text[kind]; ok {
		return name
	}
	return kind
}
