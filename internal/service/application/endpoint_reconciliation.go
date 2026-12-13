package application

import "sync"

var endpointReconciliation sync.Mutex

// LockEndpointReconciliation prevents a release from applying a stale ingress
// snapshot while domain ownership and bindings are being changed.
func LockEndpointReconciliation() func() {
	endpointReconciliation.Lock()
	return endpointReconciliation.Unlock
}
