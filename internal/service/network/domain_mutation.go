package network

import "sync"

var managedDomainMutations sync.Map

// TryLockManagedDomain serializes changes to a domain and its bindings in this process.
func TryLockManagedDomain(id uint) (func(), bool) {
	if _, exists := managedDomainMutations.LoadOrStore(id, true); exists {
		return nil, false
	}
	return func() { managedDomainMutations.Delete(id) }, true
}
