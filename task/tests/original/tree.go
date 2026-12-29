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

// root returns the tenant at the top of the tree of t.
func (t *tenant) root() *tenant {
	for t.parent != nil {
		t = t.parent
	}
	return t
}
