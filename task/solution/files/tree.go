package berth

// Tenants form trees. A tenant covers itself and all tenants below it.

// coveredBy says whether the named tenant covers t.
func (t *tenant) coveredBy(name string) bool {
	for ; t != nil; t = t.parent {
		if t.name == name {
			return true
		}
	}
	return false
}

// childToward returns the tenant directly below above on the way down to t, or
// the root over t if above is nil. It is nil if t is not below above.
func (t *tenant) childToward(above *tenant) *tenant {
	for ; t != nil; t = t.parent {
		if t.parent == above {
			return t
		}
	}
	return nil
}

// branch returns the highest tenant that covers t but not other, or nil if every
// tenant that covers t covers other too.
func branch(t, other *tenant) *tenant {
	var highest *tenant
	for ; t != nil && !other.coveredBy(t.name); t = t.parent {
		highest = t
	}
	return highest
}

// descend finds whose turn it is among the tenants in holders: from the roots
// down it follows the first, by before, of the tenants that cover a holder, and
// stops at the first that is a holder itself. It returns nil if there is none.
func descend[V any](holders map[*tenant]V, before func(a, b *tenant) bool) *tenant {
	var at *tenant
	for {
		var first *tenant
		for t := range holders {
			if child := t.childToward(at); child != nil && (first == nil || before(child, first)) {
				first = child
			}
		}
		if first == nil {
			return nil
		}
		if _, ok := holders[first]; ok {
			return first
		}
		at = first
	}
}
