package server

import "context"

// wire builds the enabled services' runtimes and binds their listeners.
// Each service group is added here as it is ported (docs/architecture.md).
func (p *process) wire(ctx context.Context) error {
	_ = ctx
	return nil
}
